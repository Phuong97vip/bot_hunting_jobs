package telegram

import (
	"context"
	"fmt"
	"go-version/internal/database"
	"go-version/internal/models"
	"go-version/internal/scraper"
	"log"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type Bot struct {
	api            *tgbotapi.BotAPI
	fallbackChatID int64 // Used when DB is unavailable
}

func NewBot(token string, fallbackChatID int64) (*Bot, error) {
	api, err := tgbotapi.NewBotAPI(token)
	if err != nil {
		return nil, err
	}
	return &Bot{
		api:            api,
		fallbackChatID: fallbackChatID,
	}, nil
}

type levelPreferenceOption struct {
	Label       string
	Callback    string
	MinRank     int
	MaxRank     *int
	Description string
}

func intPtr(v int) *int {
	return &v
}

var levelPreferenceOptions = []levelPreferenceOption{
	{
		Label:       "All levels",
		Callback:    "pref:0:",
		MinRank:     0,
		MaxRank:     nil,
		Description: "Nhận intern, fresher, junior, mid, senior, lead và manager.",
	},
	{
		Label:       "Intern-Fresher-Junior",
		Callback:    "pref:0:2",
		MinRank:     0,
		MaxRank:     intPtr(2),
		Description: "Chỉ nhận job entry-level từ intern tới junior.",
	},
	{
		Label:       "Mid+",
		Callback:    "pref:3:",
		MinRank:     3,
		MaxRank:     nil,
		Description: "Nhận job từ mid trở lên.",
	},
	{
		Label:       "Senior+",
		Callback:    "pref:4:",
		MinRank:     4,
		MaxRank:     nil,
		Description: "Nhận job từ senior trở lên.",
	},
}

// PollAndRegisterSubscribers fetches pending Telegram updates and registers any new
// users who sent any message (including /start) to the bot, and handles simple
// preference commands/callbacks. After processing, it advances the update offset
// so the same updates are not re-processed on the next run.
func (b *Bot) PollAndRegisterSubscribers(ctx context.Context, repo *database.Repository) {
	if repo == nil {
		log.Println("⚠️ Telegram polling skipped: no DB connection")
		return
	}

	log.Println("🔄 Polling Telegram for subscriber updates/preferences...")

	updates, err := b.api.GetUpdates(tgbotapi.UpdateConfig{
		Offset:  0,
		Limit:   100,
		Timeout: 0,
	})
	if err != nil {
		log.Printf("⚠️ Telegram getUpdates failed: %v", err)
		return
	}

	if len(updates) == 0 {
		log.Println("ℹ️ No new Telegram updates.")
		return
	}

	var maxUpdateID int
	newUsers := 0
	for _, update := range updates {
		if update.UpdateID > maxUpdateID {
			maxUpdateID = update.UpdateID
		}

		if update.CallbackQuery != nil {
			b.handlePreferenceCallback(ctx, repo, update.CallbackQuery)
			continue
		}

		if update.Message != nil {
			if b.handleSubscriberMessage(ctx, repo, update.Message) {
				newUsers++
			}
		}
	}

	log.Printf("✅ Polling done. Processed %d updates, registered %d new users.", len(updates), newUsers)

	// Advance offset so next poll doesn't re-process these updates
	if maxUpdateID > 0 {
		_, _ = b.api.GetUpdates(tgbotapi.UpdateConfig{
			Offset:  maxUpdateID + 1,
			Limit:   1,
			Timeout: 0,
		})
	}
}

func (b *Bot) handleSubscriberMessage(ctx context.Context, repo *database.Repository, message *tgbotapi.Message) bool {
	chatID := message.Chat.ID
	username := usernameFromMessage(message)

	inserted, err := repo.RegisterSubscriber(ctx, chatID, username)
	if err != nil {
		log.Printf("⚠️ Failed to register subscriber %d (%s): %v", chatID, username, err)
		return false
	}
	if inserted {
		log.Printf("👤 Registered new subscriber: %s (chat_id=%d)", username, chatID)
	}

	text := strings.TrimSpace(message.Text)
	switch {
	case inserted:
		b.sendPreferenceMenu(ctx, repo, chatID, welcomeText(username))
	case strings.HasPrefix(text, "/start"):
		b.sendPreferenceMenu(ctx, repo, chatID, welcomeText(username))
	case strings.HasPrefix(text, "/levels"), strings.HasPrefix(text, "/settings"), strings.HasPrefix(text, "/preferences"):
		b.sendPreferenceMenu(ctx, repo, chatID, "Chọn level job bạn muốn nhận:")
	case strings.HasPrefix(text, "/help"):
		b.sendHelp(chatID)
	case text != "":
		b.sendPreferenceMenu(ctx, repo, chatID, "Mình đã nhận tin nhắn. Dùng các nút bên dưới để cấu hình level job muốn nhận:")
	}

	return inserted
}

func (b *Bot) handlePreferenceCallback(ctx context.Context, repo *database.Repository, callback *tgbotapi.CallbackQuery) {
	if callback == nil || callback.From == nil {
		return
	}

	chatID := callback.From.ID
	username := callback.From.UserName
	if username == "" {
		username = callback.From.FirstName
	}
	if _, err := repo.RegisterSubscriber(ctx, chatID, username); err != nil {
		log.Printf("⚠️ Failed to register callback user %d (%s): %v", chatID, username, err)
		b.answerCallback(callback.ID, "Không lưu được user.")
		return
	}

	option, ok := parsePreferenceCallback(callback.Data)
	if !ok {
		b.answerCallback(callback.ID, "Option không hợp lệ.")
		return
	}
	if err := repo.UpsertUserJobPreferenceByTelegramID(ctx, chatID, option.MinRank, option.MaxRank); err != nil {
		log.Printf("⚠️ Failed to save preference for %d: %v", chatID, err)
		b.answerCallback(callback.ID, "Không lưu được preference.")
		return
	}

	b.answerCallback(callback.ID, "Đã lưu preference.")
	msg := tgbotapi.NewMessage(chatID, fmt.Sprintf("Đã lưu: %s\n%s", option.Label, option.Description))
	if _, err := b.api.Send(msg); err != nil {
		log.Printf("⚠️ Failed to send preference confirmation to %d: %v", chatID, err)
	}
}

func parsePreferenceCallback(data string) (levelPreferenceOption, bool) {
	for _, option := range levelPreferenceOptions {
		if data == option.Callback {
			return option, true
		}
	}

	parts := strings.Split(data, ":")
	if len(parts) != 3 || parts[0] != "pref" {
		return levelPreferenceOption{}, false
	}
	minRank, err := strconv.Atoi(parts[1])
	if err != nil {
		return levelPreferenceOption{}, false
	}
	var maxRank *int
	if parts[2] != "" {
		parsedMax, err := strconv.Atoi(parts[2])
		if err != nil {
			return levelPreferenceOption{}, false
		}
		maxRank = &parsedMax
	}
	return levelPreferenceOption{
		Label:       describeLevelRange(minRank, maxRank),
		Callback:    data,
		MinRank:     minRank,
		MaxRank:     maxRank,
		Description: "Preference tuỳ chỉnh.",
	}, true
}

func (b *Bot) sendPreferenceMenu(ctx context.Context, repo *database.Repository, chatID int64, intro string) {
	current := "Hiện tại: All levels (mặc định nếu chưa config)."
	if pref, err := repo.GetUserJobPreferenceByTelegramID(ctx, chatID); err != nil {
		log.Printf("⚠️ Failed to load current preference for %d: %v", chatID, err)
	} else if pref != nil {
		current = "Hiện tại: " + describeLevelRange(pref.MinLevelRank, pref.MaxLevelRank) + "."
	}

	rows := make([][]tgbotapi.InlineKeyboardButton, 0, len(levelPreferenceOptions))
	for _, option := range levelPreferenceOptions {
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(option.Label, option.Callback),
		))
	}

	message := tgbotapi.NewMessage(chatID, strings.TrimSpace(intro+"\n\n"+current+"\n\nBạn có thể đổi lại bất cứ lúc nào bằng /levels."))
	message.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(rows...)
	if _, err := b.api.Send(message); err != nil {
		log.Printf("⚠️ Failed to send preference menu to %d: %v", chatID, err)
	}
}

func (b *Bot) sendHelp(chatID int64) {
	text := strings.Join([]string{
		"Bot này gửi job Golang đã qua validation.",
		"/levels - cấu hình level job muốn nhận",
		"/settings - mở lại menu preference",
		"Level hiện dùng: intern, fresher, junior, mid, senior, lead, manager.",
	}, "\n")
	msg := tgbotapi.NewMessage(chatID, text)
	if _, err := b.api.Send(msg); err != nil {
		log.Printf("⚠️ Failed to send help to %d: %v", chatID, err)
	}
}

func (b *Bot) answerCallback(callbackID, text string) {
	_, err := b.api.Request(tgbotapi.NewCallback(callbackID, text))
	if err != nil {
		log.Printf("⚠️ Failed to answer callback: %v", err)
	}
}

func usernameFromMessage(message *tgbotapi.Message) string {
	if message == nil || message.From == nil {
		return ""
	}
	if message.From.UserName != "" {
		return message.From.UserName
	}
	if message.From.FirstName != "" {
		return message.From.FirstName
	}
	return fmt.Sprintf("telegram_%d", message.Chat.ID)
}

func welcomeText(username string) string {
	body := strings.Join([]string{
		"Bot này gửi job Golang đã scrape và validate tự động.",
		"Bạn có thể chọn level job muốn nhận để bot chỉ gửi job phù hợp.",
		"",
		"Commands:",
		"/levels - cấu hình level job muốn nhận",
		"/settings - mở lại menu cấu hình",
		"/preferences - đổi preference nhận job",
		"/help - xem hướng dẫn",
	}, "\n")
	if username == "" {
		return "Bạn đã đăng ký nhận job Golang.\n\n" + body
	}
	return fmt.Sprintf("Chào %s, bạn đã đăng ký nhận job Golang.\n\n%s", username, body)
}

func describeLevelRange(minRank int, maxRank *int) string {
	minLabel := levelLabel(minRank)
	if maxRank == nil {
		if minRank == 0 {
			return "All levels"
		}
		return minLabel + "+"
	}
	if minRank == *maxRank {
		return minLabel
	}
	return minLabel + "-" + levelLabel(*maxRank)
}

func levelLabel(rank int) string {
	switch rank {
	case 0:
		return "intern"
	case 1:
		return "fresher"
	case 2:
		return "junior"
	case 3:
		return "mid"
	case 4:
		return "senior"
	case 5:
		return "lead"
	case 6:
		return "manager"
	default:
		return fmt.Sprintf("rank %d", rank)
	}
}

// BroadcastJob sends a job notification to subscribers whose preferences match
// the extracted job level. If no subscriber matches, the job is intentionally
// skipped; fallback owner delivery is only for DB-unavailable runs.
func (b *Bot) BroadcastJob(ctx context.Context, repo *database.Repository, job scraper.Job, jobID string) {
	job = sanitizeJobForTelegram(job)
	var subscribers []models.Subscriber

	if repo != nil {
		targets, err := repo.GetSubscribersForJobLevel(ctx, job.LevelRank)
		if err != nil {
			log.Printf("⚠️ Failed to fetch level-filtered subscriber list, falling back to all subscribers: %v", err)
			targets, err = repo.GetAllSubscribers(ctx)
			if err != nil {
				log.Printf("⚠️ Failed to fetch subscriber list, falling back to owner: %v", err)
			}
		}
		subscribers = targets
		if len(subscribers) == 0 {
			log.Printf("📭 No subscribers match job '%s' level preference; skipping notification.", job.Title)
			return
		}
	}

	// Fallback only when DB is unavailable.
	if len(subscribers) == 0 {
		subscribers = []models.Subscriber{{TelegramID: b.fallbackChatID}}
	}

	log.Printf("📨 Broadcasting job '%s' to %d subscribers...", job.Title, len(subscribers))
	for _, subscriber := range subscribers {
		if repo != nil && subscriber.UserID != "" && jobID != "" && repo.WasJobNotificationDelivered(ctx, subscriber.UserID, jobID) {
			log.Printf("⏩ Job '%s' already delivered to chat %d; skipping.", job.Title, subscriber.TelegramID)
			continue
		}

		msg, err := b.sendJob(subscriber.TelegramID, job, jobID)
		if err != nil {
			log.Printf("⚠️ Failed to send job to chat %d: %v", subscriber.TelegramID, err)
			if repo != nil && subscriber.UserID != "" && jobID != "" {
				if recordErr := repo.RecordJobNotificationFailed(ctx, subscriber.UserID, jobID, err.Error()); recordErr != nil {
					log.Printf("⚠️ Failed to record notification failure: %v", recordErr)
				}
			}
		} else if repo != nil && subscriber.UserID != "" && jobID != "" {
			if err := repo.RecordJobNotificationSent(ctx, subscriber.UserID, jobID, msg.MessageID); err != nil {
				log.Printf("⚠️ Failed to record sent notification: %v", err)
			}
		}
		time.Sleep(200 * time.Millisecond) // avoid Telegram flood limits
	}
}

// sendJob sends a single job notification to a specific chatID.
func (b *Bot) sendJob(chatID int64, job scraper.Job, jobID string) (*tgbotapi.Message, error) {
	job = sanitizeJobForTelegram(job)

	msgText := fmt.Sprintf("🏢 *%s*\n", b.escapeMarkdown(job.Company))
	msgText += fmt.Sprintf("🔗 [View Job](%s)\n", job.URL)
	if job.Salary != "" {
		msgText += fmt.Sprintf("💰 %s\n", b.escapeMarkdown(job.Salary))
	}

	tech := job.Techstack
	if tech == "" {
		tech = "N/A"
	}
	msgText += fmt.Sprintf("📝 %s\n", b.escapeMarkdown(tech))

	loc := job.Location
	if loc == "" {
		loc = "N/A"
	}
	msgText += fmt.Sprintf("📍 %s\n", b.escapeMarkdown(loc))

	if job.PostedDate != "" {
		msgText += fmt.Sprintf("📅 %s\n", b.escapeMarkdown(job.PostedDate))
	}
	if job.LevelCode != "" {
		msgText += fmt.Sprintf("🎚️ Level: %s\n", b.escapeMarkdown(job.LevelCode))
	}

	if (job.Source == "Facebook" || job.Source == "LinkedIn (Post)") && job.Description != "" {
		desc := truncateRunes(job.Description, 200)
		msgText += fmt.Sprintf("📄 %s\n", b.escapeMarkdown(desc))
	}

	msgText += fmt.Sprintf("🤖 Match Score: %d/10\n", job.MatchScore)
	msgText += fmt.Sprintf("🔖 Source: %s\n", b.escapeMarkdown(job.Source))

	var refineCVBtn tgbotapi.InlineKeyboardButton
	if jobID != "" {
		refineCVBtn = tgbotapi.NewInlineKeyboardButtonData("🛠️ Refine CV", "refine_cv:"+jobID)
	} else {
		refineCVBtn = tgbotapi.NewInlineKeyboardButtonURL("🛠️ View Job", job.URL)
	}
	keyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			refineCVBtn, tgbotapi.NewInlineKeyboardButtonURL("🔗 View Job", job.URL),
		),
	)

	msg := tgbotapi.NewMessage(chatID, msgText)
	msg.ParseMode = "MarkdownV2"
	msg.ReplyMarkup = keyboard

	sent, err := b.api.Send(msg)
	return &sent, err
}

func (b *Bot) BackfillPendingJobs(ctx context.Context, repo *database.Repository, recentDays int, perUserLimit int) {
	if repo == nil {
		return
	}

	targets, err := repo.ListPendingJobNotificationTargets(ctx, recentDays, perUserLimit)
	if err != nil {
		log.Printf("⚠️ Backfill skipped: %v", err)
		return
	}
	if len(targets) == 0 {
		log.Printf("📭 Backfill: no undelivered recent jobs.")
		return
	}

	log.Printf("📬 Backfill: sending %d undelivered job notifications...", len(targets))
	for _, target := range targets {
		job := scraper.Job{
			ID:              target.Job.ID,
			Title:           target.Job.Title,
			Company:         target.Job.Company,
			URL:             target.Job.URL,
			Location:        target.Job.Location,
			Salary:          target.Job.Salary,
			Techstack:       "",
			Description:     target.Job.DescriptionRaw,
			Source:          target.Job.Source,
			PostedDate:      target.Job.PostedAt,
			MatchScore:      target.Job.MatchScore,
			LevelCode:       target.Job.LevelCode,
			LevelRank:       target.Job.LevelRank,
			LevelConfidence: target.Job.LevelConfidence,
			LevelEvidence:   target.Job.LevelEvidence,
		}

		msg, err := b.sendJob(target.TelegramID, job, target.Job.ID)
		if err != nil {
			log.Printf("⚠️ Backfill send failed for job %s to chat %d: %v", target.Job.ID, target.TelegramID, err)
			if recordErr := repo.RecordJobNotificationFailed(ctx, target.UserID, target.Job.ID, err.Error()); recordErr != nil {
				log.Printf("⚠️ Failed to record backfill failure: %v", recordErr)
			}
		} else if err := repo.RecordJobNotificationSent(ctx, target.UserID, target.Job.ID, msg.MessageID); err != nil {
			log.Printf("⚠️ Failed to record backfill delivery: %v", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// SendError sends an error message to the owner's chat only.
func (b *Bot) SendError(err error) error {
	msg := tgbotapi.NewMessage(b.fallbackChatID, validTelegramText(fmt.Sprintf("❌ Error: %v", err)))
	_, sendErr := b.api.Send(msg)
	return sendErr
}

// SendStatus sends a status message to the owner's chat only.
func (b *Bot) SendStatus(message string) error {
	msg := tgbotapi.NewMessage(b.fallbackChatID, validTelegramText("ℹ️ "+message))
	_, err := b.api.Send(msg)
	return err
}

func (b *Bot) escapeMarkdown(text string) string {
	text = validTelegramText(text)
	replacer := strings.NewReplacer(
		"_", "\\_", "*", "\\*", "[", "\\[", "]", "\\]", "(", "\\(",
		")", "\\)", "~", "\\~", "`", "\\`", ">", "\\>", "#", "\\#",
		"+", "\\+", "-", "\\-", "=", "\\=", "|", "\\|", "{", "\\{",
		"}", "\\}", ".", "\\.", "!", "\\!",
	)
	return replacer.Replace(text)
}

// SendMarkdownToOwner sends a message with MarkdownV2 formatting to the fallback owner chat ID.
func (b *Bot) SendMarkdownToOwner(message string) error {
	msg := tgbotapi.NewMessage(b.fallbackChatID, validTelegramText(message))
	msg.ParseMode = "MarkdownV2"
	_, err := b.api.Send(msg)
	return err
}

// SendPhotoToOwner sends a photo and caption to the owner chat ID.
func (b *Bot) SendPhotoToOwner(photoPath string, caption string) error {
	photo := tgbotapi.NewPhoto(b.fallbackChatID, tgbotapi.FilePath(photoPath))
	photo.Caption = validTelegramText(caption)
	_, err := b.api.Send(photo)
	return err
}

func sanitizeJobForTelegram(job scraper.Job) scraper.Job {
	job.ID = validTelegramText(job.ID)
	job.Title = validTelegramText(job.Title)
	job.Company = validTelegramText(job.Company)
	job.URL = validTelegramText(job.URL)
	job.Location = validTelegramText(job.Location)
	job.Salary = validTelegramText(job.Salary)
	job.Techstack = validTelegramText(job.Techstack)
	job.Description = validTelegramText(job.Description)
	job.Source = validTelegramText(job.Source)
	job.PostedDate = validTelegramText(job.PostedDate)
	job.LevelCode = validTelegramText(job.LevelCode)
	job.LevelEvidence = validTelegramText(job.LevelEvidence)
	job.LevelSource = validTelegramText(job.LevelSource)
	return job
}

func validTelegramText(value string) string {
	return strings.ToValidUTF8(value, "�")
}

func truncateRunes(value string, maxRunes int) string {
	value = validTelegramText(value)
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= maxRunes {
		return value
	}
	return string(runes[:maxRunes]) + "..."
}
