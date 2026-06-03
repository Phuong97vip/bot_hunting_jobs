package topdev

import (
	"context"
	"fmt"
	"go-version/internal/browser"
	"go-version/internal/config"
	"go-version/internal/scraper"
	"go-version/utils"
	"log"
	"strings"

	"github.com/playwright-community/playwright-go"
)

func NewTopDevScraper(cfg *config.Config) *TopDevScraper {
	return &TopDevScraper{cfg: cfg}
}

func (s *TopDevScraper) Name() string {
	return "TopDev"
}

func (s *TopDevScraper) Scrape(ctx context.Context, browserCtx playwright.BrowserContext) ([]scraper.Job, error) {
	log.Println("📋 Searching TopDev.vn...")

	page, err := browserCtx.NewPage()
	if err != nil {
		return nil, fmt.Errorf("topdev: failed to create page: %w", err)
	}
	defer page.Close()

	screenshotDebugger := utils.NewScreenShotDebugger()
	if err := warmUp(page, screenshotDebugger); err != nil {
		log.Printf("⚠️ TopDev warm-up warning: %v", err)
	}

	keywords := s.cfg.Keywords
	if len(keywords) == 0 {
		keywords = []string{"golang"}
	}

	var allJobs []scraper.Job
	isBlocked := false

	for _, keyword := range keywords {
		if isBlocked {
			break
		}
		for _, level := range topDevLevels {
			if isBlocked {
				break
			}

			searchURL := buildSearchURL(keyword, level.ID)
			log.Printf("  🔍 Searching: %s (%s) - HCM/Can Tho", keyword, level.Name)

			if _, err := page.Goto(searchURL, playwright.PageGotoOptions{
				WaitUntil: playwright.WaitUntilStateDomcontentloaded,
				Timeout:   playwright.Float(120000),
			}); err != nil {
				log.Printf("  ⚠️ TopDev navigation error for %s (%s): %v", keyword, level.Name, err)
				continue
			}

			title, _ := page.Title()
			currentURL := page.URL()
			log.Printf("    🔍 DEBUG: Page title: %s", title)
			log.Printf("    🔍 DEBUG: Current URL: %s", currentURL)

			if isCloudflareTitle(title) {
				log.Println("    🛡️ Cloudflare challenge detected. Skipping TopDev scraper.")
				screenshotDebugger.CaptureAndLog(page, "topdev-cloudflare-blocked", "🚨 TopDev: Blocked by Cloudflare")
				isBlocked = true
				break
			}

			if strings.Contains(currentURL, "hiring-reward") || strings.Contains(currentURL, "promo") {
				closePromo(page)
			}

			browser.RandomDelay(800, 1500)
			_ = browser.MouseJiggle(page)
			_, _ = page.Evaluate("window.scrollBy(0, 200)")
			browser.RandomDelay(1500, 2500)

			hasSuggestions, _ := page.Locator(`span.font-semibold.text-brand-500:has-text("Jobs you may be interested in")`).Count()
			if hasSuggestions > 0 {
				log.Printf("    ⏭️ No exact matches for %s (%s)", keyword, level.Name)
				continue
			}

			jobCards, err := page.Locator(`div.text-card-foreground.shadow.cursor-pointer.bg-white, div.cursor-pointer[class*="text-card-foreground"][class*="rounded-[16px]"]`).All()
			if err != nil {
				log.Printf("    ⚠️ Error finding TopDev job cards: %v", err)
				continue
			}
			if len(jobCards) == 0 {
				log.Printf("    ⚠️ No job cards found for %q (%s)", keyword, level.Name)
				continue
			}

			log.Printf("    📦 Found %d job cards", len(jobCards))
			limit := len(jobCards)
			if limit > 15 {
				limit = 15
			}

			for i := 0; i < limit; i++ {
				job, ok := extractJobFromCard(ctx, page, jobCards[i], keyword, level.Name)
				if !ok {
					continue
				}
				allJobs = append(allJobs, job)
				log.Printf("      ✅ %s - %s", job.Title, job.Company)
			}
		}
	}

	return dedupeJobs(allJobs), nil
}
