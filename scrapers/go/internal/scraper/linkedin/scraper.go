package linkedin

import (
	"context"
	"fmt"
	"go-version/internal/browser"
	"go-version/internal/config"
	"go-version/internal/filter"
	"go-version/internal/scraper"
	"log"
	neturl "net/url"
	"regexp"
	"strings"
	"time"

	"github.com/playwright-community/playwright-go"
)

const (
	// Public guest search URL: Golang jobs in HCM, 25km radius. No f_E filter so all levels can reach Groq.
	jobSearchURL = "https://www.linkedin.com/jobs/search?keywords=Golang&location=Ho%20Chi%20Minh%20City&geoId=102267004&distance=25&f_TPR=&position=1&pageNum=0"

	maxJobsToProcess = 15
)

type LinkedInScraper struct {
	cfg *config.Config
}

func NewLinkedInScraper(cfg *config.Config) *LinkedInScraper {
	return &LinkedInScraper{cfg: cfg}
}

func (s *LinkedInScraper) Name() string {
	return "LinkedIn"
}

func (s *LinkedInScraper) Scrape(ctx context.Context, browserCtx playwright.BrowserContext) ([]scraper.Job, error) {
	log.Println("💼 Searching LinkedIn Jobs (Guest Mode)...")

	page, err := browserCtx.NewPage()
	if err != nil {
		return nil, fmt.Errorf("failed to create page: %v", err)
	}
	defer page.Close()

	// --- WARM UP PHASE (same pattern as Facebook scraper) ---
	log.Println("🏠 Navigating to LinkedIn home for warm-up...")
	if _, err := page.Goto("https://www.linkedin.com", playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateDomcontentloaded,
		Timeout:   playwright.Float(30000),
	}); err != nil {
		log.Printf("⚠️ Warm-up failed (non-critical): %v", err)
	} else {
		log.Println("⏳ Warming up for ~4s with random behaviors...")
		for i := 0; i < 4; i++ {
			browser.MouseJiggle(page)
			browser.RandomDelay(800, 1500)
		}
		log.Println("✅ Warm-up complete.")
	}
	// --- END WARM UP ---

	// Navigate to the public job search URL directly
	log.Printf("  🌐 Visiting LinkedIn Guest Jobs: %s", jobSearchURL)
	if _, err := page.Goto(jobSearchURL, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateDomcontentloaded,
		Timeout:   playwright.Float(30000),
	}); err != nil {
		return nil, fmt.Errorf("failed to load linkedin jobs page: %w", err)
	}

	// Wait for the public job list selector
	log.Println("  ⏳ Waiting for job list to render...")
	if _, err := page.WaitForSelector("ul.jobs-search__results-list li", playwright.PageWaitForSelectorOptions{
		Timeout: playwright.Float(20000),
		State:   playwright.WaitForSelectorStateAttached,
	}); err != nil {
		return nil, fmt.Errorf("linkedin job list not found (may be behind bot-check): %w", err)
	}

	browser.RandomDelay(1500, 3000)

	// Human scroll to load lazy images and trigger dynamic content
	for i := 0; i < 3; i++ {
		page.Evaluate("window.scrollBy(0, Math.floor(Math.random() * 500) + 300)")
		browser.RandomDelay(600, 1200)
	}

	// Extract all job cards from the public list
	jobCards, err := page.Locator("ul.jobs-search__results-list li .base-card").All()
	if err != nil || len(jobCards) == 0 {
		return nil, fmt.Errorf("no job cards found on LinkedIn jobs page")
	}
	log.Printf("  📄 Found %d job cards.", len(jobCards))

	limit := len(jobCards)
	if limit > maxJobsToProcess {
		limit = maxJobsToProcess
	}

	var jobs []scraper.Job

	for i := 0; i < limit; i++ {
		card := jobCards[i]

		// Extract list-level fields: title, company, location, posted date, URL
		title, _ := card.Locator("h3.base-search-card__title").InnerText()
		company, _ := card.Locator("h4.base-search-card__subtitle").InnerText()
		location, _ := card.Locator("span.job-search-card__location").InnerText()
		postedDate := extractPostedDate(card)
		jobURL := extractCardURL(card)

		title = strings.TrimSpace(title)
		company = strings.TrimSpace(company)
		location = strings.TrimSpace(location)

		if title == "" || jobURL == "" {
			continue
		}

		log.Printf("  🔍 [%d/%d] %s @ %s | %s", i+1, limit, title, company, location)

		// Simulate click on card to open side-pane detail
		description := s.fetchJobDescription(page, card, jobURL)
		if detailLocation := extractDetailHeaderLocation(page); isBlankLinkedInLocation(location) && detailLocation != "" {
			location = detailLocation
			log.Printf("      📍 Detail header location: %s", location)
		}

		job := scraper.Job{
			Title:       title,
			Company:     company,
			URL:         jobURL,
			Location:    location,
			Description: description,
			Source:      "LinkedIn",
			Techstack:   "Golang",
			PostedDate:  postedDate,
		}

		job.MatchScore = filter.CalculateMatchScore(job)
		if job.MatchScore < 1 {
			log.Printf("      ⚠️ Low score (%d), skipping: %s", job.MatchScore, title)
			continue
		}

		log.Printf("      ✅ Valid job! Score: %d — %s", job.MatchScore, title)
		jobs = append(jobs, job)

		browser.RandomDelay(800, 1800)
	}

	log.Printf("  ✅ LinkedIn scraped %d valid jobs.", len(jobs))
	return jobs, nil
}

// fetchJobDescription clicks a card to show the side-pane and extracts the full job description.
// Falls back to gracefully returning empty string if the pane doesn't load.
func (s *LinkedInScraper) fetchJobDescription(page playwright.Page, card playwright.Locator, jobURL string) string {
	// Click the card link to load the detail side-pane
	if err := card.Click(playwright.LocatorClickOptions{Force: playwright.Bool(true)}); err != nil {
		log.Printf("      ⚠️ Click failed, skipping description: %v", err)
		return ""
	}

	// Wait for the detail pane to appear
	descPane := page.Locator(".show-more-less-html__markup, .description__text, .job-details-jobs-unified-top-card__primary-description-without-tagline")
	if _, err := page.WaitForSelector(".show-more-less-html__markup, .description__text", playwright.PageWaitForSelectorOptions{
		Timeout: playwright.Float(8000),
		State:   playwright.WaitForSelectorStateVisible,
	}); err != nil {
		log.Printf("      ⚠️ Description pane not visible: %v", err)
		return ""
	}

	browser.RandomDelay(500, 1000)

	// Click "Show more" button to expand the full description if present
	showMoreBtn := page.Locator("button.show-more-less-html__button--more[data-tracking-control-name='public_jobs_show-more-html-btn']")
	if count, _ := showMoreBtn.Count(); count > 0 {
		if visible, _ := showMoreBtn.IsVisible(); visible {
			showMoreBtn.Click(playwright.LocatorClickOptions{Force: playwright.Bool(true)})
			time.Sleep(600 * time.Millisecond)
		}
	}

	description, _ := descPane.First().InnerText()
	description = strings.TrimSpace(description)
	return description
}

func extractDetailHeaderLocation(page playwright.Page) string {
	raw, err := page.Evaluate(`() => {
		const clean = (value) => (value || '').replace(/\s+/g, ' ').trim();
		const candidates = Array.from(document.querySelectorAll('main p, section p, div[class*="top-card"] p, p'))
			.map((element) => clean(element.innerText || element.textContent || ''))
			.filter(Boolean);

		for (const text of candidates) {
			const lower = text.toLowerCase();
			if (!text.includes('·')) continue;
			if (!/(ago|applicant|candidate|ngày trước|ứng viên)/i.test(text)) continue;
			const location = clean(text.split('·')[0]);
			if (location && !/(ago|applicant|candidate|ngày trước|ứng viên)/i.test(location)) {
				return location;
			}
		}
		return '';
	}`)
	if err != nil || raw == nil {
		return ""
	}
	return cleanText(fmt.Sprint(raw))
}

func isBlankLinkedInLocation(location string) bool {
	location = strings.TrimSpace(location)
	return location == "" || strings.EqualFold(location, "Unknown") || strings.EqualFold(location, "N/A")
}

// extractCardURL pulls the canonical job URL from the card anchor tag, stripping tracking params.
func extractCardURL(card playwright.Locator) string {
	anchor := card.Locator("a.base-card__full-link")
	href, err := anchor.GetAttribute("href")
	if err != nil || href == "" {
		return ""
	}
	// Strip tracking query params (refId, trackingId, etc.) to get the canonical URL for dedup
	if idx := strings.Index(href, "?"); idx != -1 {
		href = href[:idx]
	}
	if !strings.HasPrefix(href, "http") {
		href = "https://www.linkedin.com" + href
	}
	return normalizeLinkedInURL(href)
}

func normalizeLinkedInURL(rawURL string) string {
	parsed, err := neturl.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" {
		return strings.TrimSpace(rawURL)
	}
	host := strings.ToLower(parsed.Host)
	if host == "linkedin.com" || strings.HasSuffix(host, ".linkedin.com") {
		parsed.Scheme = "https"
		parsed.Host = "www.linkedin.com"
	}
	return parsed.String()
}

// extractPostedDate reads the <time> element's datetime attribute or inner text.
func extractPostedDate(card playwright.Locator) string {
	timeEl := card.Locator("time.job-search-card__listdate, time.job-search-card__listdate--new")

	// Prefer the machine-readable datetime attribute
	if dt, err := timeEl.GetAttribute("datetime"); err == nil && dt != "" {
		return dt
	}
	// Fallback to human-readable text (e.g. "4 days ago")
	if txt, err := timeEl.InnerText(); err == nil && txt != "" {
		return strings.TrimSpace(txt)
	}
	return "Recent"
}

// cleanText strips extra whitespace and common UI noise from extracted text.
func cleanText(s string) string {
	s = regexp.MustCompile(`\s+`).ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}
