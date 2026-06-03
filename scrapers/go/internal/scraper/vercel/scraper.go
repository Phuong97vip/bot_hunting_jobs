package vercel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"go-version/internal/config"
	"go-version/internal/database"
	"go-version/internal/models"
	"go-version/internal/scraper"
	"go-version/internal/telegram"

	"github.com/playwright-community/playwright-go"
)

type VercelScraper struct {
	cfg  *config.Config
	repo *database.Repository
	bot  *telegram.Bot
}

func NewVercelScraper(cfg *config.Config, repo *database.Repository, bot *telegram.Bot) *VercelScraper {
	return &VercelScraper{
		cfg:  cfg,
		repo: repo,
		bot:  bot,
	}
}

func (s *VercelScraper) Name() string {
	return "Vercel Analytics"
}

func (s *VercelScraper) Scrape(ctx context.Context, browserCtx playwright.BrowserContext) ([]scraper.Job, error) {
	logInfo("📈 Checking Vercel Analytics...")

	page, err := browserCtx.NewPage()
	if err != nil {
		return nil, fmt.Errorf("failed to create page: %w", err)
	}
	defer page.Close()

	targetUrl := s.cfg.VercelURL
	logInfo("  🚀 Visiting Analytics: %s", targetUrl)
	logInfo("  ⚙️ Vercel config: target=%s window=%s observationBucketHours=%d repo=%t bot=%t",
		s.cfg.VercelTargetKey, s.cfg.AnalyticsWindow, s.cfg.ObservationBucketHours, s.repo != nil, s.bot != nil)

	if _, err := page.Goto(targetUrl, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateDomcontentloaded,
		Timeout:   playwright.Float(30000),
	}); err != nil {
		s.handleError(ctx, page, "vercel_timeout", err)
		return nil, nil
	}

	page.WaitForLoadState(playwright.PageWaitForLoadStateOptions{
		State: playwright.LoadStateDomcontentloaded,
	})
	time.Sleep(4 * time.Second)
	page.WaitForSelector("text=Visitors", playwright.PageWaitForSelectorOptions{
		Timeout: playwright.Float(10000),
	})

	// Check login state
	bodyText, _ := page.InnerText("body")
	logInfo("  📄 Vercel page body extracted: %d chars", len(bodyText))
	if strings.Contains(bodyText, "Log in to Vercel") {
		logInfo("  ⚠️ Vercel login required. Cookies might be expired.")
		s.handleError(ctx, page, "vercel_auth", fmt.Errorf("login required"))
		return nil, nil
	}

	logInfo("  ✅ Access Vercel Dashboard/Analytics")

	// Parse metrics
	cleanBody := regexp.MustCompile(`\n+`).ReplaceAllString(bodyText, "\n")
	visitors := extractRegex(cleanBody, `Visitors\s*\n\s*([\d,.]+)`)
	pageViews := extractRegex(cleanBody, `Page Views\s*\n\s*([\d,.]+)`)
	bounceRate := extractRegex(cleanBody, `Bounce Rate\s*\n\s*([\d,.]+%?)`)

	if visitors == "N/A" {
		logInfo("  ⚠️ Visitors data is N/A (Load error?). Parsed metrics: visitors=%s pageViews=%s bounce=%s",
			visitors, pageViews, bounceRate)
		return nil, nil
	}

	topPages := extractTopItem(cleanBody, "Pages", "Referrers")
	referrers := extractTopItem(cleanBody, "Referrers", "Countries")
	countries := extractTopItem(cleanBody, "Countries", "Devices")
	devices := extractTopItem(cleanBody, "Devices", "Operating Systems")
	osData := extractTopItem(cleanBody, "Operating Systems", "End")

	currentStats := models.VercelStats{
		TargetKey:    s.cfg.VercelTargetKey,
		MetricWindow: s.cfg.AnalyticsWindow,
		Visitors:     visitors,
		PageViews:    pageViews,
		BounceRate:   bounceRate,
		TopPages:     topPages,
		Referrers:    referrers,
		Countries:    countries,
		Devices:      devices,
		OS:           osData,
	}
	observation := observationKey(time.Now(), s.cfg.ObservationBucketHours)
	currentStats.DataHash = hashVercelStats(currentStats, observation)

	statsJson, _ := json.MarshalIndent(currentStats, "", "  ")
	logInfo("  📊 Current Vercel Stats:\n%s", string(statsJson))
	logInfo("  🔑 Current Vercel hash=%s observation=%s", shortHash(currentStats.DataHash), observation)

	// DB Logic
	if s.repo != nil {
		cachedStats, err := s.repo.GetLatestVercelSnapshotFor(ctx, s.cfg.VercelTargetKey, s.cfg.AnalyticsWindow)
		isDifferent := true
		if err != nil {
			logInfo("  ℹ️ No comparable Vercel cache loaded for target=%s window=%s: %v",
				s.cfg.VercelTargetKey, s.cfg.AnalyticsWindow, err)
		} else if cachedStats != nil {
			logInfo("  🗃️ Cached Vercel Stats: hash=%s visitors=%s views=%s bounce=%s topPages=%s countries=%s devices=%s os=%s",
				shortHash(cachedStats.DataHash), cachedStats.Visitors, cachedStats.PageViews, cachedStats.BounceRate,
				cachedStats.TopPages, cachedStats.Countries, cachedStats.Devices, cachedStats.OS)
			logVercelDiff(cachedStats, &currentStats)
			if cachedStats.DataHash == currentStats.DataHash {
				isDifferent = false
			}
		}

		if isDifferent {
			logInfo("  🔔 Vercel stats changed or cache missing. Sending notification.")
			if s.bot != nil {
				msg := fmt.Sprintf(`📈 *Vercel Analytics Report* \(%s\)
👥 *Traffic*:
• Visitors: %s
• Views: %s
• Bounce: %s

📄 *Top Pages*:
%s

🌍 *Locations*:
%s

📱 *Tech*:
• Devices: %s
• OS: %s
• Referrers: %s`,
					escapeMarkdownV2(s.cfg.AnalyticsWindow),
					escapeMarkdownV2(visitors), escapeMarkdownV2(pageViews), escapeMarkdownV2(bounceRate),
					formatMarkdownList(topPages), formatMarkdownList(countries),
					escapeMarkdownV2(devices), escapeMarkdownV2(osData), escapeMarkdownV2(referrers))
				if err := s.bot.SendMarkdownToOwner(msg); err != nil {
					logInfo("  ⚠️ Failed to send Vercel analytics Telegram notification: %v", err)
				} else {
					logInfo("  ✅ Vercel analytics Telegram notification sent.")
				}
			} else {
				logInfo("  ⚠️ Vercel notification skipped: Telegram bot is nil.")
			}
			if err := s.repo.SaveVercelSnapshot(ctx, currentStats); err != nil {
				logInfo("  ⚠️ Failed to save Vercel snapshot: %v", err)
			} else {
				logInfo("  💾 Saved Vercel snapshot with hash=%s", shortHash(currentStats.DataHash))
			}
		} else {
			logInfo("  💤 Vercel stats identical to cache. Skipping notification.")
		}
	} else {
		logInfo("  ⚠️ Vercel analytics cache/notification skipped: DB repository is nil.")
	}

	return nil, nil
}

func hashVercelStats(stats models.VercelStats, observation string) string {
	payload := map[string]any{
		"stats": map[string]string{
			"bounceRate": stats.BounceRate,
			"countries":  stats.Countries,
			"devices":    stats.Devices,
			"os":         stats.OS,
			"pageViews":  stats.PageViews,
			"referrers":  stats.Referrers,
			"topPages":   stats.TopPages,
			"visitors":   stats.Visitors,
		},
		"observation": observation,
	}
	data, _ := json.Marshal(payload)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func logInfo(format string, args ...any) {
	log.Printf(format, args...)
}

func shortHash(hash string) string {
	if len(hash) <= 12 {
		return hash
	}
	return hash[:12]
}

func logVercelDiff(prev, curr *models.VercelStats) {
	if prev == nil || curr == nil {
		return
	}
	changes := []string{}
	addChange := func(name, oldValue, newValue string) {
		if oldValue != newValue {
			changes = append(changes, fmt.Sprintf("%s: %q -> %q", name, oldValue, newValue))
		}
	}
	addChange("visitors", prev.Visitors, curr.Visitors)
	addChange("pageViews", prev.PageViews, curr.PageViews)
	addChange("bounceRate", prev.BounceRate, curr.BounceRate)
	addChange("topPages", prev.TopPages, curr.TopPages)
	addChange("referrers", prev.Referrers, curr.Referrers)
	addChange("countries", prev.Countries, curr.Countries)
	addChange("devices", prev.Devices, curr.Devices)
	addChange("os", prev.OS, curr.OS)
	if len(changes) == 0 {
		logInfo("  🧾 Vercel field diff: no metric-field changes; hash may differ only by observation bucket.")
		return
	}
	logInfo("  🧾 Vercel field diff: %s", strings.Join(changes, " | "))
}

func observationKey(now time.Time, bucketHours int) string {
	if bucketHours <= 0 {
		bucketHours = 4
	}
	bucket := int64(bucketHours) * int64(time.Hour)
	return fmt.Sprintf("bucket:%d", now.UnixNano()/bucket)
}

func (s *VercelScraper) handleError(ctx context.Context, page playwright.Page, contextName string, err error) {
	fmt.Printf("  ❌ Error: %v\n", err)
	filename := fmt.Sprintf("%s_%d.png", contextName, time.Now().Unix())
	filePath := filepath.Join(os.TempDir(), filename)

	if _, err := page.Screenshot(playwright.PageScreenshotOptions{
		Path:     playwright.String(filePath),
		FullPage: playwright.Bool(true),
	}); err == nil {
		if s.repo != nil {
			publicUrl, _ := s.repo.UploadScreenshot(ctx, filePath, filename, s.cfg.SupabaseURL, s.cfg.SupabaseKey)
			s.repo.LogIncident(ctx, "vercel", contextName, err.Error(), publicUrl)
		}
		if s.bot != nil {
			s.bot.SendPhotoToOwner(filePath, fmt.Sprintf("🔍 Debug Screenshot: %s", contextName))
		}
	}
}

func extractRegex(text, pattern string) string {
	re := regexp.MustCompile(pattern)
	matches := re.FindStringSubmatch(text)
	if len(matches) > 1 {
		return matches[1]
	}
	return "N/A"
}

func extractTopItem(text, header, stopHeader string) string {
	startIndex := strings.Index(text, header)
	if startIndex == -1 {
		return "N/A"
	}
	startIndex += len(header)

	endIndex := -1
	if stopHeader != "End" {
		endIndex = strings.Index(text[startIndex:], stopHeader)
	}

	substring := text[startIndex:]
	if endIndex != -1 {
		substring = text[startIndex : startIndex+endIndex]
	}

	lines := strings.Split(substring, "\n")
	var validLines []string
	ignoreList := []string{"Routes", "Hostnames", "UTM Parameters", "Browsers", "Visitors", "VISITORS", "Page Views", "Bounce Rate"}

	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		ignored := false
		for _, ig := range ignoreList {
			if l == ig {
				ignored = true
				break
			}
		}
		if !ignored {
			validLines = append(validLines, l)
		}
	}

	if len(validLines) > 0 {
		return strings.Join(pairVercelMetricLines(validLines, 3), ", ")
	}
	return "No data"
}

func pairVercelMetricLines(lines []string, maxItems int) []string {
	var items []string
	for i := 0; i < len(lines) && len(items) < maxItems; i++ {
		current := strings.TrimSpace(lines[i])
		if current == "" {
			continue
		}
		if isVercelMetricValue(current) {
			continue
		}
		if i+1 < len(lines) && isVercelMetricValue(lines[i+1]) {
			items = append(items, current+": "+strings.TrimSpace(lines[i+1]))
			i++
			continue
		}
		items = append(items, current)
	}
	if len(items) == 0 {
		return []string{"No data"}
	}
	return items
}

func isVercelMetricValue(value string) bool {
	value = strings.TrimSpace(value)
	return regexp.MustCompile(`^[\d,.]+%?$`).MatchString(value)
}

func formatMarkdownList(items string) string {
	if items == "N/A" || items == "No data" {
		return "• " + escapeMarkdownV2(items)
	}
	parts := strings.Split(items, ", ")
	var result []string
	for _, p := range parts {
		result = append(result, "• "+escapeMarkdownV2(p))
	}
	return strings.Join(result, "\n")
}

func escapeMarkdownV2(text string) string {
	replacer := strings.NewReplacer(
		"_", "\\_", "*", "\\*", "[", "\\[", "]", "\\]", "(", "\\(",
		")", "\\)", "~", "\\~", "`", "\\`", ">", "\\>", "#", "\\#",
		"+", "\\+", "-", "\\-", "=", "\\=", "|", "\\|", "{", "\\{",
		"}", "\\}", ".", "\\.", "!", "\\!",
	)
	return replacer.Replace(text)
}
