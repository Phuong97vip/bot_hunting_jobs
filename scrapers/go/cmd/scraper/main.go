package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"go-version/internal/ai"
	"go-version/internal/browser"
	"go-version/internal/config"
	"go-version/internal/database"
	"go-version/internal/dedup"
	"go-version/internal/filter"
	"go-version/internal/models"
	"go-version/internal/scraper"
	"go-version/internal/scraper/cloudflare"
	"go-version/internal/scraper/facebook"
	"go-version/internal/scraper/indeed"
	"go-version/internal/scraper/itviec"
	"go-version/internal/scraper/linkedin"
	"go-version/internal/scraper/threads"
	"go-version/internal/scraper/topcv"
	"go-version/internal/scraper/topdev"
	"go-version/internal/scraper/twitter"
	"go-version/internal/scraper/vercel"
	"go-version/internal/scraper/vietnamworks"
	"go-version/internal/telegram"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/playwright-community/playwright-go"
)

const staleJobDays = 60 // Auto-cleanup jobs older than this many days
const defaultBackfillRecentDays = staleJobDays
const defaultBackfillPerUserLimit = 5
const defaultBackfillRunnerPlatform = "facebook"

func main() {
	platformFlag := flag.String("platform", "all", "Platform(s) to scrape, e.g. all or twitter,itviec,vercel")
	flag.Parse()

	// Load config
	cfg := config.Load()

	// Context with timeout
	ctx, cancel := context.WithTimeout(context.Background(), scraperTimeout())
	defer cancel()

	// --- DB CONNECTION ---
	var repo *database.Repository
	if cfg.DatabaseURL != "" {
		var err error
		if repo, err = database.ConnectDB(ctx, cfg.DatabaseURL); err != nil {
			fmt.Fprintf(os.Stderr, "⚠️ DB connection failed: %v. Running without DB persistence.\n", err)
		} else {
			defer repo.Close()
			fmt.Fprintln(os.Stderr, "✅ Connected to Supabase DB.")

			// Auto-cleanup stale jobs on every run
			deleted, err := repo.DeleteStaleJobs(ctx, staleJobDays)
			if err != nil {
				fmt.Fprintf(os.Stderr, "⚠️ Cleanup warning: %v\n", err)
			} else if deleted > 0 {
				fmt.Fprintf(os.Stderr, "🧹 Auto-cleanup: removed %d jobs older than %d days.\n", deleted, staleJobDays)
			}
		}
	} else {
		fmt.Fprintln(os.Stderr, "⚠️ DATABASE_URL not set. Running in JSON-only mode (no DB persistence).")
	}

	// --- TELEGRAM BOT ---
	bot, err := telegram.NewBot(cfg.TelegramToken, cfg.TelegramChatID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "⚠️ Failed to init Telegram bot: %v. Notifications will be skipped.\n", err)
	}

	// Initialize Deduplicator (Unified database repository and JSON cache file bridge)
	dedupManager := dedup.NewDeduplicator(repo, cfg.CachePath)

	// Init playwright
	pwManager, err := browser.NewPlaywright(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ Failed to init Playwright: %v\n", err)
		os.Exit(1)
	}
	defer pwManager.Close()

	// Load cookies
	cookieFiles := map[string]string{
		"topcv":        filepath.Join(cfg.CookiesPath, "cookies-topcv.json"),
		"topdev":       filepath.Join(cfg.CookiesPath, "cookies-topdev.json"),
		"itviec":       filepath.Join(cfg.CookiesPath, "cookies-itviec.json"),
		"linkedin":     filepath.Join(cfg.CookiesPath, "cookies-linkedin.json"),
		"twitter":      filepath.Join(cfg.CookiesPath, "cookies-twitter.json"),
		"facebook":     filepath.Join(cfg.CookiesPath, "cookies-facebook.json"),
		"vercel":       filepath.Join(cfg.CookiesPath, "cookies-vercel.json"),
		"vietnamworks": filepath.Join(cfg.CookiesPath, "cookies-vietnamworks.json"),
	}
	var allCookies []playwright.OptionalCookie
	for name, cookieFile := range cookieFiles {
		cookies, err := browser.LoadCookies(cookieFile)
		if err == nil {
			allCookies = append(allCookies, cookies...)
		} else {
			fmt.Fprintf(os.Stderr, "⚠️ Warning: Could not load %s cookies\n", name)
		}
	}

	browserCtx, err := pwManager.NewContext(allCookies)
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ Failed to create browser context: %v\n", err)
		os.Exit(1)
	}

	// Init AI Client
	var aiClient *ai.GrokClient
	groqKey := os.Getenv("GROQ_API_KEY")
	if groqKey != "" {
		aiClient = ai.NewGrokClient(groqKey)
		fmt.Fprintln(os.Stderr, "🤖 AI Validator enabled (GROQ_API_KEY detected)")
	}

	var observationSink scraper.CandidateObservationSink
	if repo != nil {
		observationSink = repo
	}

	// Initialize scrapers
	availableScrapers := map[string]scraper.Scraper{
		"topcv":        topcv.NewTopCVScraper(cfg),
		"itviec":       itviec.NewITViecScraper(cfg),
		"indeed":       indeed.NewIndeedScraper(cfg),
		"linkedin":     linkedin.NewLinkedInScraper(cfg),
		"twitter":      twitter.NewTwitterScraper(cfg, aiClient, observationSink),
		"vietnamworks": vietnamworks.NewVietnamWorksScraper(cfg),
		"facebook":     facebook.NewFacebookScraper(cfg, aiClient, observationSink),
		"threads":      threads.NewThreadsScraper(cfg, aiClient, observationSink),
		"vercel":       vercel.NewVercelScraper(cfg, repo, bot),
		"cloudflare":   cloudflare.NewCloudflareScraper(cfg, repo, bot),
		"topdev":       topdev.NewTopDevScraper(cfg),
	}
	scraperOrder := []string{"twitter", "facebook", "threads", "linkedin", "topcv", "topdev", "itviec", "vietnamworks", "indeed", "vercel", "cloudflare"}

	var activeScrapers []scraper.Scraper
	if *platformFlag == "all" {
		for _, name := range scraperOrder {
			if s, ok := availableScrapers[name]; ok {
				activeScrapers = append(activeScrapers, s)
			}
		}
	} else {
		for _, platform := range strings.Split(*platformFlag, ",") {
			platform = strings.TrimSpace(platform)
			if platform == "" {
				continue
			}
			if s, ok := availableScrapers[platform]; ok {
				activeScrapers = append(activeScrapers, s)
			} else {
				fmt.Fprintf(os.Stderr, "❌ Unknown platform: %s\n", platform)
				os.Exit(1)
			}
		}
	}
	if len(activeScrapers) == 0 {
		fmt.Fprintf(os.Stderr, "❌ No active platforms selected: %s\n", *platformFlag)
		os.Exit(1)
	}

	var allJobs []scraper.Job
	for _, s := range activeScrapers {
		fmt.Fprintf(os.Stderr, "▶️ Running scraper: %s\n", s.Name())
		jobs, err := s.Scrape(ctx, browserCtx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "❌ Scraper %s error: %v\n", s.Name(), err)
			continue
		}

		var candidateJobs []scraper.Job

		for i := range jobs {
			j := &jobs[i]

			if dedupManager.IsSeen(ctx, j.URL) {
				fmt.Fprintf(os.Stderr, "â© Already processed before validation, skip: %s\n", j.URL)
				continue
			}

			// Shadow-only local location policy. Groq remains the final
			// validation/location authority before notifications.
			allowed, policyResult, text := scraper.ApplyLocationPolicyResult(ctx, j)
			if !allowed {
				fmt.Fprintf(os.Stderr, "👀 Shadow location policy rejected %s: %s\n", policyResult.DisplayLocation(), j.Title)
				if observationSink != nil {
					obs := scraper.NewModelObservation(*j, scraper.ObservationStageLocationPolicy, policyResult.Decision, "shadow_rejected_by_policy", "location-policy", "fasttext-v1", text, policyResult, nil)
					scraper.SaveCandidateObservation(ctx, observationSink, obs)
				}
			} else if policyResult.Decision == "unknown_location" {
				if observationSink != nil {
					obs := scraper.NewModelObservation(*j, scraper.ObservationStageLocationPolicy, policyResult.Decision, "unknown_location", "location-policy", "fasttext-v1", text, policyResult, nil)
					scraper.SaveCandidateObservation(ctx, observationSink, obs)
				}
			}

			// Filter out irrelevant jobs based on level and stack
			if !filter.ShouldIncludeJob(*j) {
				fmt.Fprintf(os.Stderr, "🗑️ Filtered out (not relevant): %s\n", j.Title)
				continue
			}

			if j.MatchScore == 0 {
				j.MatchScore = filter.CalculateMatchScore(*j)
			}

			candidateJobs = append(candidateJobs, *j)
		}

		enrichedJobs := enrichMissingLevels(ctx, aiClient, observationSink, candidateJobs)
		var validJobs []scraper.Job

		for i := range enrichedJobs {
			j := &enrichedJobs[i]

			// Unified Deduplication Check (DB or JSON file-cache depending on setup)
			if dedupManager.IsSeen(ctx, j.URL) {
				fmt.Fprintf(os.Stderr, "⏩ Already processed, skip: %s\n", j.URL)
				continue
			}

			savedJobID := ""
			if repo != nil {
				// DB Persistence Mode
				dbJob := &models.Job{
					Source:          j.Source,
					ExternalID:      j.URL,
					Title:           j.Title,
					Company:         j.Company,
					URL:             j.URL,
					Location:        j.Location,
					Salary:          j.Salary,
					MatchScore:      j.MatchScore,
					PostedAt:        j.PostedDate,
					LevelCode:       j.LevelCode,
					LevelRank:       j.LevelRank,
					LevelConfidence: j.LevelConfidence,
					LevelEvidence:   j.LevelEvidence,
					DescriptionRaw:  j.Description,
				}
				saved, err := repo.SaveJob(ctx, dbJob)
				if err != nil {
					fmt.Fprintf(os.Stderr, "⚠️ Failed to save job to DB: %v\n", err)
				} else {
					fmt.Fprintf(os.Stderr, "💾 Saved to DB: %s (id=%s)\n", saved.Title, saved.ID)
					j.ID = saved.ID
					savedJobID = saved.ID
				}
			} else {
				// JSON Cache Fallback Mode (Deduplicate using local seen-jobs.json)
				err := dedupManager.Add(ctx, j.URL)
				if err != nil {
					fmt.Fprintf(os.Stderr, "⚠️ Failed to save to local seen-jobs cache: %v\n", err)
				} else {
					fmt.Fprintf(os.Stderr, "💾 Saved to local seen-jobs cache: %s\n", j.URL)
				}
			}

			// Broadcast job to all subscribers via Telegram (Go-native, no JS needed)
			if bot != nil {
				bot.BroadcastJob(ctx, repo, *j, savedJobID)
			}

			validJobs = append(validJobs, *j)
		}

		allJobs = append(allJobs, validJobs...)
	}

	// Backfill recent jobs that match users but have not been delivered to them yet.
	if repo != nil && bot != nil && shouldRunBackfill(*platformFlag) {
		recentDays := envInt("JOB_BACKFILL_RECENT_DAYS", defaultBackfillRecentDays)
		perUserLimit := envInt("JOB_BACKFILL_PER_USER_LIMIT", defaultBackfillPerUserLimit)
		if perUserLimit > 0 && recentDays > 0 {
			bot.BackfillPendingJobs(ctx, repo, recentDays, perUserLimit)
		}
	}

	// Output results as JSON to stdout (for logging/debugging by agent-lite)
	output, _ := json.MarshalIndent(allJobs, "", "  ")
	fmt.Println(string(output))
}

func scraperTimeout() time.Duration {
	const defaultTimeout = 22 * time.Minute

	raw := strings.TrimSpace(os.Getenv("GO_SCRAPER_TIMEOUT_MINUTES"))
	if raw == "" {
		return defaultTimeout
	}

	minutes, err := strconv.Atoi(raw)
	if err != nil || minutes <= 0 {
		fmt.Fprintf(os.Stderr, "⚠️ Invalid GO_SCRAPER_TIMEOUT_MINUTES=%q; using %s\n", raw, defaultTimeout)
		return defaultTimeout
	}

	return time.Duration(minutes) * time.Minute
}

func enrichMissingLevels(ctx context.Context, aiClient *ai.GrokClient, observationSink scraper.CandidateObservationSink, jobs []scraper.Job) []scraper.Job {
	if aiClient == nil || len(jobs) == 0 {
		return jobs
	}

	var needsGroq []scraper.Job
	for _, job := range jobs {
		if job.LevelRank == nil && !isGroqBypassedSource(job.Source) {
			needsGroq = append(needsGroq, job)
		}
	}
	if len(needsGroq) == 0 {
		return jobs
	}

	enriched, err := aiClient.ValidateSocialJobsBatchWithObservations(ctx, needsGroq, observationSink)
	if err != nil {
		fmt.Fprintf(os.Stderr, "⚠️ Groq batch enrichment failed for %d job(s): %v\n", len(needsGroq), err)
		return jobs
	}

	enrichedByURL := make(map[string]scraper.Job, len(enriched))
	for _, job := range enriched {
		enrichedByURL[job.URL] = job
	}

	result := make([]scraper.Job, 0, len(jobs))
	for _, job := range jobs {
		if job.LevelRank != nil || isGroqBypassedSource(job.Source) {
			result = append(result, job)
			continue
		}
		enrichedJob, ok := enrichedByURL[job.URL]
		if !ok {
			fmt.Fprintf(os.Stderr, "🗑️ Groq rejected: %s\n", job.Title)
			continue
		}
		result = append(result, enrichedJob)
	}
	return result
}

func isGroqBypassedSource(source string) bool {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "vietnamworks", "facebook", "threads", "twitter":
		return true
	default:
		return false
	}
}

func envInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}

	value, err := strconv.Atoi(raw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "⚠️ Invalid %s=%q; using %d\n", key, raw, fallback)
		return fallback
	}
	return value
}

func shouldRunBackfill(platformFlag string) bool {
	runner := strings.TrimSpace(os.Getenv("JOB_BACKFILL_RUNNER_PLATFORM"))
	if runner == "" {
		runner = defaultBackfillRunnerPlatform
	}
	if strings.EqualFold(runner, "all") {
		return true
	}

	for _, platform := range strings.Split(platformFlag, ",") {
		platform = strings.TrimSpace(platform)
		if strings.EqualFold(platform, runner) || strings.EqualFold(platform, "all") {
			return true
		}
	}
	return false
}
