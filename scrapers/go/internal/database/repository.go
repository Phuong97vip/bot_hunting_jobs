package database

import (
	"context"
	"fmt"
	"go-version/internal/filter"
	"go-version/internal/models"
	"log"
	neturl "net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct {
	db *pgxpool.Pool
}

func ConnectDB(ctx context.Context, connString string) (*Repository, error) {
	config, err := pgxpool.ParseConfig(connString)
	if err != nil {
		return nil, fmt.Errorf("unable to parse database url: %w", err)
	}

	config.MaxConns = 10
	config.MinConns = 2
	config.MaxConnLifetime = time.Hour

	// IMPORTANT: Supabase connection pooler (PgBouncer in Transaction mode)
	// does not support prepared statements easily. We MUST disable the statement cache.
	config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec

	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("unable to connect to database: %w", err)
	}

	// Ping to ensure connection
	if err := pool.Ping(ctx); err != nil {
		return nil, fmt.Errorf("database unreachable: %w", err)
	}

	return &Repository{db: pool}, nil
}

func (r *Repository) Close() {
	if r.db != nil {
		r.db.Close()
	}
}

// ---------------- USER OPERATIONS ----------------

// GetOrCreateUser retrieves a user by their Telegram ID, or creates a placeholder if they don't exist
func (r *Repository) GetOrCreateUser(ctx context.Context, telegramID int64, username string, masterResume []byte) (*models.User, error) {
	var user models.User

	// Try to get user first
	err := r.db.QueryRow(ctx, "SELECT id, telegram_id, username, master_resume_json, created_at, updated_at FROM users WHERE telegram_id = $1", telegramID).
		Scan(&user.ID, &user.TelegramID, &user.Username, &user.MasterResumeJSON, &user.CreatedAt, &user.UpdatedAt)

	if err == pgx.ErrNoRows {
		// User doesn't exist, create them
		query := `
			INSERT INTO users (telegram_id, username, master_resume_json)
			VALUES ($1, $2, $3)
			RETURNING id, telegram_id, username, master_resume_json, created_at, updated_at`
		err = r.db.QueryRow(ctx, query, telegramID, username, string(masterResume)).
			Scan(&user.ID, &user.TelegramID, &user.Username, &user.MasterResumeJSON, &user.CreatedAt, &user.UpdatedAt)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to get or create user: %w", err)
	}

	return &user, nil
}

// RegisterSubscriber inserts or ignores a Telegram subscriber (no resume needed).
// Called by the polling flow when a new user interacts with the bot.
// Returns true when a new row was inserted.
func (r *Repository) RegisterSubscriber(ctx context.Context, telegramID int64, username string) (bool, error) {
	tag, err := r.db.Exec(ctx, `
		INSERT INTO users (telegram_id, username, master_resume_json)
		VALUES ($1, $2, '{}')
		ON CONFLICT (telegram_id) DO NOTHING`,
		telegramID, username,
	)
	if err != nil {
		return false, fmt.Errorf("failed to register subscriber: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

type UserJobPreference struct {
	MinLevelRank int
	MaxLevelRank *int
}

func (r *Repository) UpsertUserJobPreferenceByTelegramID(ctx context.Context, telegramID int64, minLevelRank int, maxLevelRank *int) error {
	tag, err := r.db.Exec(ctx, `
		INSERT INTO user_job_preferences (user_id, min_level_rank, max_level_rank, level_ranks)
		SELECT
			id,
			$2,
			$3,
			CASE
				WHEN $3::int IS NULL THEN (
					SELECT array_agg(rank::smallint)
					FROM generate_series($2::int, 6) AS rank
				)
				ELSE (
					SELECT array_agg(rank::smallint)
					FROM generate_series($2::int, $3::int) AS rank
				)
			END
		FROM users
		WHERE telegram_id = $1
		ON CONFLICT (user_id)
		DO UPDATE SET
			min_level_rank = EXCLUDED.min_level_rank,
			max_level_rank = EXCLUDED.max_level_rank,
			level_ranks = EXCLUDED.level_ranks`,
		telegramID, minLevelRank, maxLevelRank,
	)
	if err != nil {
		return fmt.Errorf("failed to upsert user job preference: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("telegram user %d not found for preference update", telegramID)
	}
	return nil
}

func (r *Repository) GetUserJobPreferenceByTelegramID(ctx context.Context, telegramID int64) (*UserJobPreference, error) {
	var pref UserJobPreference
	err := r.db.QueryRow(ctx, `
		SELECT p.min_level_rank, p.max_level_rank
		FROM user_job_preferences p
		JOIN users u ON u.id = p.user_id
		WHERE u.telegram_id = $1`,
		telegramID,
	).Scan(&pref.MinLevelRank, &pref.MaxLevelRank)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to fetch user job preference: %w", err)
	}
	return &pref, nil
}

// GetAllSubscriberChatIDs returns all telegram_id values in the users table.
// Used by the broadcast flow to send job alerts to every registered subscriber.
func (r *Repository) GetAllSubscriberChatIDs(ctx context.Context) ([]int64, error) {
	subscribers, err := r.GetAllSubscribers(ctx)
	if err != nil {
		return nil, err
	}

	ids := make([]int64, 0, len(subscribers))
	for _, subscriber := range subscribers {
		ids = append(ids, subscriber.TelegramID)
	}
	return ids, nil
}

func (r *Repository) GetAllSubscribers(ctx context.Context) ([]models.Subscriber, error) {
	rows, err := r.db.Query(ctx, "SELECT id, telegram_id FROM users")
	if err != nil {
		return nil, fmt.Errorf("failed to fetch subscribers: %w", err)
	}
	defer rows.Close()

	var subscribers []models.Subscriber
	for rows.Next() {
		var subscriber models.Subscriber
		if err := rows.Scan(&subscriber.UserID, &subscriber.TelegramID); err == nil {
			subscribers = append(subscribers, subscriber)
		}
	}
	return subscribers, nil
}

// GetSubscriberChatIDsForJobLevel returns subscribers whose configured level
// preference includes the job level. Users without a preference row receive all
// jobs so a missing preference does not silently unsubscribe them.
func (r *Repository) GetSubscriberChatIDsForJobLevel(ctx context.Context, levelRank *int) ([]int64, error) {
	subscribers, err := r.GetSubscribersForJobLevel(ctx, levelRank)
	if err != nil {
		return nil, err
	}

	ids := make([]int64, 0, len(subscribers))
	for _, subscriber := range subscribers {
		ids = append(ids, subscriber.TelegramID)
	}
	return ids, nil
}

func (r *Repository) GetSubscribersForJobLevel(ctx context.Context, levelRank *int) ([]models.Subscriber, error) {
	if levelRank == nil {
		return r.GetAllSubscribers(ctx)
	}

	rows, err := r.db.Query(ctx, `
		SELECT u.id, u.telegram_id
		FROM users u
		LEFT JOIN user_job_preferences p ON p.user_id = u.id
		WHERE p.user_id IS NULL
		   OR EXISTS (
				SELECT 1
				FROM jsonb_array_elements_text(
					CASE
						WHEN jsonb_typeof(to_jsonb(p)->'level_ranks') = 'array' THEN to_jsonb(p)->'level_ranks'
						ELSE '[]'::jsonb
					END
				) AS level(value)
				WHERE level.value::int = $1
		   )
		   OR (
				jsonb_array_length(
					CASE
						WHEN jsonb_typeof(to_jsonb(p)->'level_ranks') = 'array' THEN to_jsonb(p)->'level_ranks'
						ELSE '[]'::jsonb
					END
				) = 0
				AND p.min_level_rank <= $1
				AND (p.max_level_rank IS NULL OR p.max_level_rank >= $1)
		   )`,
		*levelRank,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch subscriber chat IDs by job level: %w", err)
	}
	defer rows.Close()

	var subscribers []models.Subscriber
	for rows.Next() {
		var subscriber models.Subscriber
		if err := rows.Scan(&subscriber.UserID, &subscriber.TelegramID); err == nil {
			subscribers = append(subscribers, subscriber)
		}
	}
	return subscribers, nil
}

func (r *Repository) UpdateUserResume(ctx context.Context, userID string, masterResume []byte) error {
	_, err := r.db.Exec(ctx, "UPDATE users SET master_resume_json = $1 WHERE id = $2", masterResume, userID)
	if err != nil {
		return fmt.Errorf("failed to update user resume: %w", err)
	}
	return nil
}

// ---------------- JOB OPERATIONS ----------------

// SaveJob inserts a new job or updates an existing one (based on source + external_id)
func (r *Repository) SaveJob(ctx context.Context, job *models.Job) (*models.Job, error) {
	normalizeJobURLs(job)
	normalizeJobPostedAt(job)
	normalizeJobLevel(job)
	levelCodeArg := nullableString(job.LevelCode)
	levelEvidenceArg := nullableString(job.LevelEvidence)
	query := `
		INSERT INTO jobs (source, external_id, title, company, url, location, salary, match_score, posted_at, level_code, level_rank, level_confidence, level_evidence, description_raw, description_summary)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		ON CONFLICT (source, external_id)
		DO UPDATE SET
			title           = EXCLUDED.title,
			company         = EXCLUDED.company,
			location        = EXCLUDED.location,
			salary          = EXCLUDED.salary,
			match_score     = EXCLUDED.match_score,
			posted_at       = EXCLUDED.posted_at,
			level_code      = EXCLUDED.level_code,
			level_rank      = EXCLUDED.level_rank,
			level_confidence = EXCLUDED.level_confidence,
			level_evidence  = EXCLUDED.level_evidence,
			description_raw = EXCLUDED.description_raw
		RETURNING id, source, external_id, title, company, url, location, salary, match_score, posted_at, COALESCE(level_code, ''), level_rank, level_confidence, COALESCE(level_evidence, ''), description_raw, description_summary, created_at`

	err := r.db.QueryRow(ctx, query,
		job.Source, job.ExternalID, job.Title, job.Company, job.URL,
		job.Location, job.Salary, job.MatchScore, job.PostedAt,
		levelCodeArg, job.LevelRank, job.LevelConfidence, levelEvidenceArg, job.DescriptionRaw, job.DescriptionSummary,
	).Scan(
		&job.ID, &job.Source, &job.ExternalID, &job.Title, &job.Company, &job.URL,
		&job.Location, &job.Salary, &job.MatchScore, &job.PostedAt, &job.LevelCode, &job.LevelRank, &job.LevelConfidence, &job.LevelEvidence,
		&job.DescriptionRaw, &job.DescriptionSummary, &job.CreatedAt,
	)

	if err != nil {
		return nil, fmt.Errorf("failed to save job: %w", err)
	}

	return job, nil
}

func normalizeJobLevel(job *models.Job) {
	code := normalizeLevelCode(job.LevelCode)
	if code == "" {
		job.LevelCode = ""
		job.LevelRank = nil
		return
	}
	job.LevelCode = code
	rank := levelRankForCode(code)
	job.LevelRank = &rank
}

func normalizeJobPostedAt(job *models.Job) {
	if job == nil {
		return
	}
	job.PostedAt = filter.NormalizeJobDate(job.PostedAt)
}

func normalizeLevelCode(code string) string {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "intern", "internship", "trainee":
		return "intern"
	case "fresher", "entry", "entry_level", "entry-level", "new_grad", "new-grad", "graduate":
		return "fresher"
	case "junior", "jr":
		return "junior"
	case "mid", "middle", "intermediate":
		return "mid"
	case "senior", "sr":
		return "senior"
	case "lead", "tech_lead", "technical_lead", "principal", "staff":
		return "lead"
	case "manager", "engineering_manager":
		return "manager"
	default:
		return ""
	}
}

func levelRankForCode(code string) int {
	switch code {
	case "intern":
		return 0
	case "fresher":
		return 1
	case "junior":
		return 2
	case "mid":
		return 3
	case "senior":
		return 4
	case "lead":
		return 5
	case "manager":
		return 6
	default:
		return 0
	}
}

func nullableString(value string) any {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return value
}

// SaveCandidateObservation stores rejected/uncertain scraper/model candidates for
// future review and training-data generation. Dedupe is enforced by the table's
// unique (source, external_id, content_hash, stage) constraint.
func (r *Repository) SaveCandidateObservation(ctx context.Context, obs *models.JobCandidateObservation) error {
	sanitizeCandidateObservation(obs)
	query := `
		INSERT INTO job_candidate_observations (
			source,
			external_id,
			url,
			content_hash,
			raw_text,
			raw_html,
			raw_payload,
			title_guess,
			company_guess,
			location_guess,
			salary_guess,
			posted_at_guess,
			tech_stack_guess,
			stage,
			decision,
			reason,
			model_name,
			model_version,
			model_input,
			model_output,
			model_confidence,
			normalized,
			human_status,
			human_labels
		)
		VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8,
			$9, $10, $11, $12, $13, $14, $15, $16,
			$17, $18, $19, $20, $21, $22, $23, $24
		)
		ON CONFLICT (source, external_id, content_hash, stage) DO NOTHING`

	_, err := r.db.Exec(ctx, query,
		obs.Source,
		obs.ExternalID,
		obs.URL,
		obs.ContentHash,
		obs.RawText,
		obs.RawHTML,
		string(obs.RawPayload),
		obs.TitleGuess,
		obs.CompanyGuess,
		obs.LocationGuess,
		obs.SalaryGuess,
		obs.PostedAtGuess,
		obs.TechStackGuess,
		obs.Stage,
		obs.Decision,
		obs.Reason,
		obs.ModelName,
		obs.ModelVersion,
		obs.ModelInput,
		string(obs.ModelOutput),
		obs.ModelConfidence,
		string(obs.Normalized),
		obs.HumanStatus,
		string(obs.HumanLabels),
	)
	if err != nil {
		return fmt.Errorf("failed to save candidate observation: %w", err)
	}
	return nil
}

func (r *Repository) IsCandidateObserved(ctx context.Context, source, externalID, stage string) bool {
	source = validUTF8(source)
	externalID = normalizeURL(source, validUTF8(externalID))
	stage = validUTF8(stage)

	var exists bool
	err := r.db.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM job_candidate_observations
			WHERE source = $1
			  AND external_id = $2
			  AND stage = $3
		)`,
		source,
		externalID,
		stage,
	).Scan(&exists)
	if err != nil {
		log.Printf("      ⚠️ Failed to check candidate observation cache: %v", err)
		return false
	}
	return exists
}

func sanitizeCandidateObservation(obs *models.JobCandidateObservation) {
	if obs == nil {
		return
	}
	obs.Source = validUTF8(obs.Source)
	obs.ExternalID = validUTF8(obs.ExternalID)
	obs.URL = validUTF8(obs.URL)
	obs.URL = normalizeURL(obs.Source, obs.URL)
	obs.ExternalID = normalizeURL(obs.Source, obs.ExternalID)
	obs.ContentHash = validUTF8(obs.ContentHash)
	obs.RawText = validUTF8(obs.RawText)
	obs.TitleGuess = validUTF8(obs.TitleGuess)
	obs.CompanyGuess = validUTF8(obs.CompanyGuess)
	obs.LocationGuess = validUTF8(obs.LocationGuess)
	obs.SalaryGuess = validUTF8(obs.SalaryGuess)
	obs.PostedAtGuess = validUTF8(obs.PostedAtGuess)
	obs.PostedAtGuess = filter.NormalizeJobDate(obs.PostedAtGuess)
	obs.Stage = validUTF8(obs.Stage)
	obs.Decision = validUTF8(obs.Decision)
	obs.Reason = validUTF8(obs.Reason)
	obs.ModelName = validUTF8(obs.ModelName)
	obs.ModelVersion = validUTF8(obs.ModelVersion)
	obs.ModelInput = validUTF8(obs.ModelInput)
	obs.HumanStatus = validUTF8(obs.HumanStatus)
	if obs.RawHTML != nil {
		value := validUTF8(*obs.RawHTML)
		obs.RawHTML = &value
	}
	if obs.TechStackGuess == nil {
		obs.TechStackGuess = []string{}
	}
	for i, value := range obs.TechStackGuess {
		obs.TechStackGuess[i] = validUTF8(value)
	}
}

func normalizeJobURLs(job *models.Job) {
	if job == nil {
		return
	}
	job.URL = normalizeURL(job.Source, job.URL)
	job.ExternalID = normalizeURL(job.Source, job.ExternalID)
}

func normalizeURL(source string, rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" || !strings.Contains(strings.ToLower(source+" "+rawURL), "linkedin") {
		return rawURL
	}
	parsed, err := neturl.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return rawURL
	}
	host := strings.ToLower(parsed.Host)
	if host == "linkedin.com" || strings.HasSuffix(host, ".linkedin.com") {
		parsed.Scheme = "https"
		parsed.Host = "www.linkedin.com"
	}
	return parsed.String()
}

func validUTF8(value string) string {
	return strings.ToValidUTF8(value, "�")
}

// GetJobByID retrieves a job by its UUID
func (r *Repository) GetJobByID(ctx context.Context, jobID string) (*models.Job, error) {
	var job models.Job
	query := `
		SELECT id, source, external_id, title, company, url, location, salary, match_score, posted_at, COALESCE(level_code, ''), level_rank, level_confidence, COALESCE(level_evidence, ''), description_raw, description_summary, created_at
		FROM jobs WHERE id = $1`
	err := r.db.QueryRow(ctx, query, jobID).Scan(
		&job.ID, &job.Source, &job.ExternalID, &job.Title, &job.Company, &job.URL,
		&job.Location, &job.Salary, &job.MatchScore, &job.PostedAt, &job.LevelCode, &job.LevelRank, &job.LevelConfidence, &job.LevelEvidence,
		&job.DescriptionRaw, &job.DescriptionSummary, &job.CreatedAt,
	)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, fmt.Errorf("job not found")
		}
		return nil, fmt.Errorf("failed to get job by ID: %w", err)
	}
	return &job, nil
}

// WasJobNotificationDelivered checks per-user delivery state. It fails open so
// missing migration/table issues do not block real job notifications.
func (r *Repository) WasJobNotificationDelivered(ctx context.Context, userID string, jobID string) bool {
	var exists bool
	err := r.db.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM job_notification_deliveries
			WHERE user_id = $1
			  AND job_id = $2
			  AND channel = 'telegram'
			  AND status = 'sent'
		)`,
		userID, jobID,
	).Scan(&exists)
	if err != nil {
		fmt.Printf("⚠️ Delivery check skipped: %v\n", err)
		return false
	}
	return exists
}

func (r *Repository) RecordJobNotificationSent(ctx context.Context, userID string, jobID string, messageID int) error {
	tag, err := r.db.Exec(ctx, `
		UPDATE job_notification_deliveries
		SET
			status = 'sent',
			telegram_message_id = $3,
			error_msg = '',
			sent_at = now(),
			updated_at = now()
		WHERE user_id = $1
		  AND job_id = $2
		  AND channel = 'telegram'`,
		userID, jobID, fmt.Sprintf("%d", messageID),
	)
	if err != nil {
		return fmt.Errorf("failed to update sent job notification: %w", err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}

	_, err = r.db.Exec(ctx, `
		INSERT INTO job_notification_deliveries (user_id, job_id, channel, status, telegram_message_id, error_msg, sent_at)
		VALUES ($1, $2, 'telegram', 'sent', $3, '', now())`,
		userID, jobID, fmt.Sprintf("%d", messageID),
	)
	if err != nil {
		return fmt.Errorf("failed to insert sent job notification: %w", err)
	}
	return nil
}

func (r *Repository) RecordJobNotificationFailed(ctx context.Context, userID string, jobID string, errorMsg string) error {
	tag, err := r.db.Exec(ctx, `
		UPDATE job_notification_deliveries
		SET
			status = 'failed',
			error_msg = $3,
			updated_at = now()
		WHERE user_id = $1
		  AND job_id = $2
		  AND channel = 'telegram'`,
		userID, jobID, errorMsg,
	)
	if err != nil {
		return fmt.Errorf("failed to update failed job notification: %w", err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}

	_, err = r.db.Exec(ctx, `
		INSERT INTO job_notification_deliveries (user_id, job_id, channel, status, error_msg)
		VALUES ($1, $2, 'telegram', 'failed', $3)`,
		userID, jobID, errorMsg,
	)
	if err != nil {
		return fmt.Errorf("failed to insert failed job notification: %w", err)
	}
	return nil
}

func (r *Repository) ListPendingJobNotificationTargets(ctx context.Context, recentDays int, perUserLimit int) ([]models.JobNotificationTarget, error) {
	rows, err := r.db.Query(ctx, `
		WITH candidates AS (
			SELECT
				u.id AS user_id,
				u.telegram_id,
				j.id,
				j.source,
				j.external_id,
				j.title,
				j.company,
				j.url,
				j.location,
				j.salary,
				j.match_score,
				j.posted_at,
				COALESCE(j.level_code, '') AS level_code,
				j.level_rank,
				j.level_confidence,
				COALESCE(j.level_evidence, '') AS level_evidence,
				j.description_raw,
				j.description_summary,
				j.created_at,
				row_number() OVER (PARTITION BY u.id ORDER BY j.created_at DESC) AS rn
			FROM users u
			CROSS JOIN jobs j
			LEFT JOIN user_job_preferences p ON p.user_id = u.id
			WHERE j.created_at >= now() - ($1 || ' days')::interval
			  AND NOT EXISTS (
				SELECT 1
				FROM job_notification_deliveries user_delivery
				WHERE user_delivery.user_id = u.id
				  AND user_delivery.channel = 'telegram'
				  AND user_delivery.status = 'sent'
			  )
			  AND (
				j.level_rank IS NULL
				OR p.user_id IS NULL
				OR EXISTS (
					SELECT 1
					FROM jsonb_array_elements_text(
						CASE
							WHEN jsonb_typeof(to_jsonb(p)->'level_ranks') = 'array' THEN to_jsonb(p)->'level_ranks'
							ELSE '[]'::jsonb
						END
					) AS level(value)
					WHERE level.value::int = j.level_rank
				)
				OR (
					jsonb_array_length(
						CASE
							WHEN jsonb_typeof(to_jsonb(p)->'level_ranks') = 'array' THEN to_jsonb(p)->'level_ranks'
							ELSE '[]'::jsonb
						END
					) = 0
					AND p.min_level_rank <= j.level_rank
					AND (p.max_level_rank IS NULL OR p.max_level_rank >= j.level_rank)
				)
			  )
			  AND NOT EXISTS (
				SELECT 1
				FROM job_notification_deliveries d
				WHERE d.user_id = u.id
				  AND d.job_id = j.id
				  AND d.channel = 'telegram'
				  AND d.status = 'sent'
			  )
		)
		SELECT
			user_id,
			telegram_id,
			id,
			source,
			external_id,
			title,
			company,
			url,
			location,
			salary,
			match_score,
			posted_at,
			level_code,
			level_rank,
			level_confidence,
			level_evidence,
			description_raw,
			description_summary,
			created_at
		FROM candidates
		WHERE rn <= $2
		ORDER BY user_id, created_at DESC`,
		recentDays, perUserLimit,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to list pending job notifications: %w", err)
	}
	defer rows.Close()

	var targets []models.JobNotificationTarget
	for rows.Next() {
		var target models.JobNotificationTarget
		if err := rows.Scan(
			&target.UserID,
			&target.TelegramID,
			&target.Job.ID,
			&target.Job.Source,
			&target.Job.ExternalID,
			&target.Job.Title,
			&target.Job.Company,
			&target.Job.URL,
			&target.Job.Location,
			&target.Job.Salary,
			&target.Job.MatchScore,
			&target.Job.PostedAt,
			&target.Job.LevelCode,
			&target.Job.LevelRank,
			&target.Job.LevelConfidence,
			&target.Job.LevelEvidence,
			&target.Job.DescriptionRaw,
			&target.Job.DescriptionSummary,
			&target.Job.CreatedAt,
		); err == nil {
			targets = append(targets, target)
		}
	}
	return targets, nil
}

// ---------------- APPLICATION OPERATIONS ----------------

// InsertApplication creates a new tracked application state (SCANNED by default)
func (r *Repository) UpsertApplication(ctx context.Context, app *models.Application) (*models.Application, error) {
	query := `
		INSERT INTO applications (user_id, job_id, status)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id, job_id) 
		DO UPDATE SET status = EXCLUDED.status
		RETURNING id, user_id, job_id, status, tailored_resume_json, match_score, cover_letter, created_at, updated_at`

	err := r.db.QueryRow(ctx, query, app.UserID, app.JobID, app.Status).
		Scan(&app.ID, &app.UserID, &app.JobID, &app.Status, &app.TailoredResumeJSON, &app.MatchScore, &app.CoverLetter, &app.CreatedAt, &app.UpdatedAt)

	if err != nil {
		return nil, fmt.Errorf("failed to upsert application: %w", err)
	}
	return app, nil
}

// UpdateApplicationStatus changes the application state
func (r *Repository) UpdateApplicationStatus(ctx context.Context, appID string, status models.ApplicationStatus) error {
	_, err := r.db.Exec(ctx, "UPDATE applications SET status = $1 WHERE id = $2", status, appID)
	return err
}

// UpdateApplicationResult saves the AI tailored resume and marks as COMPLETE
func (r *Repository) UpdateApplicationResult(ctx context.Context, appID string, tailoredResume []byte, status models.ApplicationStatus) error {
	_, err := r.db.Exec(ctx, "UPDATE applications SET tailored_resume_json = $1, status = $2 WHERE id = $3",
		string(tailoredResume), status, appID)
	return err
}

// ---------------- DEDUP OPERATIONS ----------------

// IsJobSeen checks if a job URL already exists in the DB (by external_id = URL).
// Replaces the local seen_jobs.json file for 100% DB-backed deduplication.
func (r *Repository) IsJobSeen(ctx context.Context, jobURL string) bool {
	var count int
	err := r.db.QueryRow(ctx,
		"SELECT COUNT(1) FROM jobs WHERE external_id = $1", jobURL,
	).Scan(&count)
	if err != nil {
		return false // on error, treat as unseen so we don't silently skip
	}
	return count > 0
}

// GetSeenURLs returns a set of all job external_ids (URLs) stored in the DB.
// Used to replace the seen-jobs.json cache file for DB-backed deduplication.
func (r *Repository) GetSeenURLs(ctx context.Context) (map[string]struct{}, error) {
	rows, err := r.db.Query(ctx, "SELECT external_id FROM jobs")
	if err != nil {
		return nil, fmt.Errorf("failed to fetch seen URLs: %w", err)
	}
	defer rows.Close()

	seen := make(map[string]struct{})
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			seen[id] = struct{}{}
		}
	}
	return seen, nil
}

// DeleteStaleJobs removes jobs older than the given number of days.
// Returns the number of rows deleted. Designed to be called as an automated cleanup.
func (r *Repository) DeleteStaleJobs(ctx context.Context, olderThanDays int) (int64, error) {
	result, err := r.db.Exec(ctx,
		`DELETE FROM jobs
		WHERE CASE
			WHEN posted_at ~ '^\d{4}-\d{2}-\d{2}$'
				THEN posted_at::date < (current_date - $1::int)
			ELSE created_at < now() - ($1::int || ' days')::interval
		END`,
		olderThanDays,
	)
	if err != nil {
		return 0, fmt.Errorf("failed to delete stale jobs: %w", err)
	}
	deleted := result.RowsAffected()
	fmt.Printf("🧹 Cleanup: deleted %d stale jobs (older than %d days)\n", deleted, olderThanDays)
	return deleted, nil
}

// UpdateUserMasterResume updates master_resume_json for a specific user by Telegram ID.
func (r *Repository) UpdateUserMasterResume(ctx context.Context, telegramID int64, resumeJSON []byte) error {
	_, err := r.db.Exec(ctx,
		"UPDATE users SET master_resume_json = $1, updated_at = now() WHERE telegram_id = $2",
		string(resumeJSON), telegramID,
	)
	if err != nil {
		return fmt.Errorf("failed to update master resume: %w", err)
	}
	return nil
}

// UpdateAllUsersResume updates master_resume_json for ALL users — used by the update_resume CLI tool.
// Returns the number of rows updated.
func (r *Repository) UpdateAllUsersResume(ctx context.Context, resumeJSON []byte) (int64, error) {
	result, err := r.db.Exec(ctx,
		"UPDATE users SET master_resume_json = $1, updated_at = now()",
		string(resumeJSON),
	)
	if err != nil {
		return 0, fmt.Errorf("failed to update all users' resume: %w", err)
	}
	return result.RowsAffected(), nil
}
