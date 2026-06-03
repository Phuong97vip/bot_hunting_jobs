package threads

import (
	"context"
	"fmt"
	"go-version/internal/ai"
	"go-version/internal/browser"
	"go-version/internal/classifier"
	"go-version/internal/config"
	"go-version/internal/filter"
	"go-version/internal/scraper"
	"log"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/playwright-community/playwright-go"
)

var jobKeywordRegex = regexp.MustCompile(`(?i)\b(golang|go\s?lang|go\s?dev|go\s?engineer|backend\s?go)\b`)
var threadsPageMarkerRegex = regexp.MustCompile(`(?s)\b(\d{1,2})\s*/\s*(\d{1,2})\b`)

type ThreadsScraper struct {
	cfg      *config.Config
	aiClient *ai.GrokClient
	observer scraper.CandidateObservationSink
}

func NewThreadsScraper(cfg *config.Config, aiClient *ai.GrokClient, observer scraper.CandidateObservationSink) *ThreadsScraper {
	return &ThreadsScraper{
		cfg:      cfg,
		aiClient: aiClient,
		observer: observer,
	}
}

func (s *ThreadsScraper) Name() string {
	return "Threads"
}

func extractThreadsDOMPosts(page playwright.Page) []scraper.Job {
	containers, _ := page.QuerySelectorAll(`div[data-pressable-container="true"]`)
	jobs := make([]scraper.Job, 0, len(containers))
	for _, container := range containers {
		text, _ := container.InnerText()
		text = strings.TrimSpace(text)
		if len(text) < 5 {
			continue
		}

		linkEl, _ := container.QuerySelector(`a[href*="/post/"]`)
		if linkEl == nil {
			continue
		}
		postURL, _ := linkEl.GetAttribute("href")
		if postURL == "" {
			continue
		}
		fullURL := postURL
		if strings.HasPrefix(postURL, "/") {
			fullURL = "https://www.threads.com" + postURL
		}

		username := "unknown"
		if userEl, _ := container.QuerySelector(`a[href^="/@"]:not([href*="/post/"])`); userEl != nil {
			if href, _ := userEl.GetAttribute("href"); href != "" {
				username = strings.ReplaceAll(strings.ReplaceAll(href, "/@", ""), "/", "")
			}
		} else if match := regexp.MustCompile(`@([^/]+)/post/`).FindStringSubmatch(fullURL); len(match) > 1 {
			username = match[1]
		}

		postedDate := "Unknown"
		if timeEl, _ := container.QuerySelector(`time[datetime]`); timeEl != nil {
			if dateTime, _ := timeEl.GetAttribute("datetime"); dateTime != "" {
				if parsed, err := time.Parse(time.RFC3339, dateTime); err == nil {
					postedDate = parsed.UTC().Format("2006-01-02")
				}
			}
		}

		jobs = append(jobs, scraper.Job{
			ID:          fullURL,
			Title:       "Golang Opportunity",
			Company:     "@" + username,
			URL:         fullURL,
			Description: text,
			Source:      "Threads",
			PostedDate:  postedDate,
		})
	}
	return jobs
}

func parseThreadsPostedDate(value string) int64 {
	value = strings.TrimSpace(value)
	if value == "" || strings.EqualFold(value, "Unknown") {
		return 0
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return 0
	}
	return parsed.Unix()
}

func hasThreadsMultiPageMarker(text string) bool {
	_, total := threadsPageMarker(text)
	return total > 1
}

func threadsPageMarker(text string) (int, int) {
	for _, match := range threadsPageMarkerRegex.FindAllStringSubmatch(text, -1) {
		if len(match) < 3 {
			continue
		}
		var page, total int
		if _, err := fmt.Sscanf(match[1], "%d", &page); err != nil {
			continue
		}
		if _, err := fmt.Sscanf(match[2], "%d", &total); err != nil {
			continue
		}
		if page >= 1 && total > 1 && page <= total && total <= 20 {
			return page, total
		}
	}
	return 0, 0
}

func cleanThreadsPageText(text string) string {
	text = threadsPageMarkerRegex.ReplaceAllString(text, "")
	lines := strings.Split(text, "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.EqualFold(line, "Translate") || strings.EqualFold(line, "More") {
			continue
		}
		if threadsPageMarkerRegex.MatchString(line) {
			continue
		}
		cleaned = append(cleaned, line)
	}
	return strings.TrimSpace(strings.Join(cleaned, "\n"))
}

func enrichThreadsMultiPagePost(detailPage playwright.Page, job *scraper.Job) {
	if detailPage == nil || job == nil || strings.TrimSpace(job.URL) == "" || !hasThreadsMultiPageMarker(job.Description) {
		return
	}
	_, err := detailPage.Goto(job.URL, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateDomcontentloaded,
		Timeout:   playwright.Float(30000),
	})
	if err != nil {
		log.Printf("      ⚠️ Threads detail enrichment failed: %v", err)
		return
	}
	detailPage.WaitForTimeout(1500)
	for i := 0; i < 2; i++ {
		detailPage.Evaluate("window.scrollBy(0, Math.floor(window.innerHeight * 0.8))")
		detailPage.WaitForTimeout(700)
	}

	containers, _ := detailPage.QuerySelectorAll(`div[data-pressable-container="true"]`)
	pages := map[int]string{}
	totalPages := 0
	for _, container := range containers {
		text, _ := container.InnerText()
		pageNo, total := threadsPageMarker(text)
		if pageNo == 0 {
			continue
		}
		if total > totalPages {
			totalPages = total
		}
		cleaned := cleanThreadsPageText(text)
		if cleaned != "" {
			pages[pageNo] = cleaned
		}
	}
	if totalPages <= 1 || len(pages) <= 1 {
		return
	}

	pageNumbers := make([]int, 0, len(pages))
	for pageNo := range pages {
		pageNumbers = append(pageNumbers, pageNo)
	}
	sort.Ints(pageNumbers)
	parts := make([]string, 0, len(pageNumbers))
	for _, pageNo := range pageNumbers {
		parts = append(parts, pages[pageNo])
	}
	joined := strings.TrimSpace(strings.Join(parts, "\n\n---\n\n"))
	if joined != "" && len(joined) > len(job.Description) {
		job.Description = joined
		log.Printf("      🧵 Expanded Threads multi-page post: %d/%d pages", len(pageNumbers), totalPages)
	}
}

func (s *ThreadsScraper) Scrape(ctx context.Context, browserCtx playwright.BrowserContext) ([]scraper.Job, error) {
	page, err := browserCtx.NewPage()
	if err != nil {
		return nil, fmt.Errorf("failed to create page: %v", err)
	}
	defer page.Close()

	log.Println("  🔐 Checking Threads authentication status...")
	_, err = page.Goto("https://www.threads.com/", playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateDomcontentloaded,
	})
	if err != nil {
		return nil, err
	}

	time.Sleep(3 * time.Second)
	if strings.Contains(page.URL(), "/login") {
		return nil, fmt.Errorf("login wall detected")
	}

	var allJobs []scraper.Job
	keywords := s.cfg.Keywords
	if len(keywords) == 0 {
		return nil, fmt.Errorf("no keywords configured")
	}

	twoMonthsMs := int64(60 * 24 * 60 * 60)
	cutoffDate := time.Now().Unix() - twoMonthsMs
	detailPage, err := browserCtx.NewPage()
	if err != nil {
		log.Printf("  ⚠️ Threads detail enrichment disabled: %v", err)
	}
	if detailPage != nil {
		defer detailPage.Close()
	}

	for _, keyword := range keywords {
		log.Printf("  🔍 Searching Threads for: %s", keyword)
		searchUrl := fmt.Sprintf("https://www.threads.com/search?q=%s&serp_type=default&filter=recent", url.QueryEscape(keyword))

		_, err := page.Goto(searchUrl, playwright.PageGotoOptions{
			WaitUntil: playwright.WaitUntilStateDomcontentloaded,
		})
		if err != nil {
			continue
		}

		time.Sleep(4 * time.Second)

		previousHeight := 0
		noChangeCount := 0
		seenPostIds := make(map[string]bool)

		for i := 0; i < 5; i++ {
			keywordJobs := extractThreadsDOMPosts(page)
			if len(keywordJobs) > 0 {
				log.Printf("    📥 Extracted %d posts via DOM", len(keywordJobs))
			}

			newPosts := 0
			for _, job := range keywordJobs {
				if seenPostIds[job.ID] {
					continue
				}
				seenPostIds[job.ID] = true

				if scraper.IsJobSeen(ctx, s.observer, job.URL) {
					log.Printf("      Skipped already saved Threads job before Groq: %s", job.URL)
					continue
				}

				enrichThreadsMultiPagePost(detailPage, &job)
				text := job.Description

				if !jobKeywordRegex.MatchString(text) {
					continue
				}

				if !filter.IsSocialHiringPost(text) {
					continue
				}

				// Call FastText via Python (mandatory accuracy path)
				res, err := classifier.ClassifyWithFastText(ctx, text)
				if err == nil {
					if !res.IsHiring && res.Confidence > 0.6 {
						log.Printf("      ❌ Post filtered out by FastText ML classifier")
						confidence := res.Confidence
						scraper.SaveCandidateObservation(ctx, s.observer, scraper.NewModelObservation(
							job,
							scraper.ObservationStageSocialHiring,
							"reject",
							"fasttext_not_hiring",
							"social-hiring-fasttext",
							"",
							text,
							res,
							&confidence,
						))
						continue
					}
				} else {
					log.Printf("      ⚠️ FastText classifier failed: %v", err)
				}

				postedUnix := parseThreadsPostedDate(job.PostedDate)
				if postedUnix > 0 && postedUnix < cutoffDate {
					continue
				}

				job.Salary = filter.ExtractSalary(text)
				job.MatchScore = filter.CalculateMatchScore(job)

				// Optional: get first line of description as title if not set
				lines := strings.Split(text, "\n")
				if len(lines) > 0 {
					job.Title = lines[0]
					if len(job.Title) > 100 {
						job.Title = job.Title[:100]
					}
				}

				allJobs = append(allJobs, job)
				newPosts++
			}

			if newPosts == 0 {
				noChangeCount++
			} else {
				noChangeCount = 0
			}

			if noChangeCount >= 5 {
				break
			}

			browser.HumanScroll(page)
			time.Sleep(3 * time.Second)

			height, _ := page.Evaluate("document.body.scrollHeight")
			h := height.(int)
			if h == previousHeight {
				page.Evaluate("window.scrollTo(0, document.body.scrollHeight)")
				time.Sleep(2 * time.Second)
			}
			previousHeight = h
		}
	}

	// Dedup internally
	uniqueJobs := make([]scraper.Job, 0)
	seen := make(map[string]bool)
	for _, j := range allJobs {
		if !seen[j.URL] {
			seen[j.URL] = true
			uniqueJobs = append(uniqueJobs, j)
		}
	}

	log.Printf("  📊 Collected %d Threads posts", len(uniqueJobs))

	// AI Batch Validation
	if s.aiClient != nil && len(uniqueJobs) > 0 {
		validatedJobs, err := s.aiClient.ValidateSocialJobsBatchWithObservations(ctx, uniqueJobs, s.observer)
		if err == nil {
			uniqueJobs = validatedJobs
		} else {
			log.Printf("      ⚠️ AI Validation Error: %v", err)
			log.Printf("      ⚠️ Keeping %d locally validated Threads jobs because AI validation failed.", len(uniqueJobs))
		}
	}

	return uniqueJobs, nil
}
