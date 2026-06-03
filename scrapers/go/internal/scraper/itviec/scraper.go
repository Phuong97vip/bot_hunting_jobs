package itviec

import (
	"context"
	"fmt"
	"go-version/internal/browser"
	"go-version/internal/config"
	"go-version/internal/scraper"
	"go-version/utils"
	"log"
	neturl "net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/playwright-community/playwright-go"
)

type ITViecScraper struct {
	cfg *config.Config
	sem chan struct{}
}

type itviecDetailFields struct {
	Company    string
	Location   string
	PostedRaw  string
	PostedDate string
}

func NewITViecScraper(cfg *config.Config) *ITViecScraper {
	return &ITViecScraper{cfg: cfg, sem: make(chan struct{}, 3)}
}

func (s *ITViecScraper) Name() string {
	return "ITViec"
}

func (s *ITViecScraper) Scrape(ctx context.Context, browserCtx playwright.BrowserContext) ([]scraper.Job, error) {
	var jobs []scraper.Job

	//init page
	page, err := browserCtx.NewPage()
	if err != nil {
		return nil, fmt.Errorf("itviec: failed to create page: %w", err)
	}
	defer page.Close()

	//configure locations mapping
	locations := []struct {
		Slug string
		Name string
	}{
		{
			Slug: "ho-chi-minh-hcm",
			Name: "Ho Chi Minh",
		},
		{
			Slug: "can-tho",
			Name: "Can Tho",
		},
	}

	cardSelector := `div.card-jobs-list div.job-card[data-search--pagination-target="jobCard"]`

	for _, keyword := range s.cfg.Keywords {
		for _, loc := range locations {
			//check context cancellation
			if ctx.Err() != nil {
				return jobs, ctx.Err()
			}

			searchURL := buildSearchURL(keyword, loc.Slug)
			log.Printf("  🔍 Searching: %s - %s - all levels", keyword, loc.Name)

			//navigate directly to the inline-filter URL observed from ITViec network requests
			if _, err := page.Goto(searchURL, playwright.PageGotoOptions{
				WaitUntil: playwright.WaitUntilStateDomcontentloaded,
				Timeout:   playwright.Float(30000),
			}); err != nil {
				log.Printf("    ⚠️ Navigation failed: %v", err)
				continue
			}

			//antibot check
			if err := s.handleCloudflare(page); err != nil {
				log.Printf("    🚫 Cloudflare blocked: %v", err)
				return jobs, err // Stop scraping if blocked
			}

			browser.LogError("WaitForSelector cardSelector", err)

			//Check empty state
			if browser.IsVisible(page.Locator(`div[data-jobs--filter-target="searchNoInfo"]:not(.d-none)`)) {
				log.Printf("    ⚠️ No jobs found (Empty State)")
				continue
			}

			//get job cards
			cards, err := page.Locator(cardSelector).All()
			if err != nil {
				log.Printf("    ⚠️ Error getting job cards: %v", err)
				continue
			}
			if len(cards) == 0 {
				log.Printf("    ℹ️ Found 0 job cards")
				continue
			}
			log.Printf("    📦 Found %d job cards", len(cards))

			//process first 15 cards
			limit := 15
			if len(cards) < limit {
				limit = len(cards)
			}

			for i := 0; i < limit; i++ {
				card := cards[i]
				job, err := s.processJobCard(ctx, page, card, keyword)
				if err != nil {
					continue
				}
				jobs = append(jobs, *job)
				log.Printf("      ✅ %s - %s", job.Title, job.Company)
			}
		}
	}

	//dedup by URL
	uniqueJobs := make(map[string]scraper.Job)
	for _, job := range jobs {
		uniqueJobs[job.URL] = job
	}

	result := make([]scraper.Job, 0, len(uniqueJobs))
	for _, job := range uniqueJobs {
		result = append(result, job)
	}

	return result, nil
}

func buildSearchURL(keyword, citySlug string) string {
	params := neturl.Values{}
	params.Set("query", strings.TrimSpace(keyword))
	params.Set("city", citySlug)
	params.Set("inline_filter", "true")
	params.Set("salary_ranges_changed", "true")
	params.Add("salary_ranges[]", "500")
	params.Add("salary_ranges[]", "10000")
	return "https://itviec.com/it-jobs?" + params.Encode()
}

// handleCloudflare checks and attempt to solve turnstile
func (s *ITViecScraper) handleCloudflare(page playwright.Page) error {
	title, err := page.Title()
	browser.LogError("Page Title", err)
	if strings.Contains(title, "Attention Required") || strings.Contains(title, "Just a moment") || strings.Contains(title, "Cloudflare") {
		log.Println("    🛡️ Cloudflare challenge detected on ITViec...")
		time.Sleep(3 * time.Second)
	}

	//Find turnstile frame
	frames := page.Frames()
	var turnstileFrame playwright.Frame
	for _, f := range frames {
		if strings.Contains(f.URL(), "cloudflare") || strings.Contains(f.Name(), "turnstile") {
			turnstileFrame = f
			break
		}
	}

	if turnstileFrame != nil {
		log.Println("    🤖 Found Cloudflare/Turnstile Frame, checking for checkbox...")
		checkbox := turnstileFrame.Locator(`input[type="checkbox"], .ctp-checkbox-label, #challenge-stage`).First()
		if browser.IsVisible(checkbox) {
			browser.MouseJiggle(page)
			checkbox.Click()
			log.Println("    🖱️ Clicked Turnstile checkbox!")
			time.Sleep(5 * time.Second)
		}
	}

	//final check
	newTitle, err := page.Title()
	browser.LogError("Page Title", err)
	if strings.Contains(newTitle, "Attention Required") || strings.Contains(newTitle, "Cloudflare") {
		// Capture screenshot
		utils.NewScreenShotDebugger().CaptureAndLog(page, "itviec-cloudflare-blocked", "🚨 ITViec: Cloudflare Challenge Detected")
		return fmt.Errorf("Cloudflare challenge persist")
	}
	log.Println("    ✅ Cloudflare challenge passed!")
	return nil
}

func (s *ITViecScraper) processJobCard(ctx context.Context, page playwright.Page, card playwright.Locator, keyword string) (*scraper.Job, error) {
	//Basic info
	titleEl := card.Locator(`h3[data-search--job-selection-target="jobTitle"], h3`).First()
	title, err := titleEl.TextContent()
	if err != nil {
		return nil, err
	}

	company := browser.SafeInnerText(card.Locator(`a[href^="/companies/"].text-rich-grey, a[href^="/companies/"]`).First())
	salary := browser.SafeInnerText(card.Locator("div.salary span.ips-2").First())
	if salary == "" {
		salary = "Negotiable"
	}

	locEl := card.Locator("div.text-rich-grey[title]").Last()
	location := browser.SafeInnerText(locEl)
	postedDate := browser.SafeInnerText(card.Locator("span.small-text.text-dark-grey").First())
	tags, err := card.Locator(`[data-responsive-tag-list-target="tag"]`).AllTextContents()
	browser.LogError("Tags extraction", err)

	//Click for details
	if err := card.ScrollIntoViewIfNeeded(); err != nil {
		return nil, err
	}
	if err := card.Click(playwright.LocatorClickOptions{
		Force: playwright.Bool(true),
	}); err != nil {
		return nil, err
	}

	//short wait
	time.Sleep(500 * time.Millisecond)

	fullURL := buildJobURL(card, titleEl)

	//get description
	description := ""
	detailPanel := page.Locator("div.preview-job-content, div.job-details").First()
	if browser.IsVisible(detailPanel) {
		description, err = detailPanel.InnerText(playwright.LocatorInnerTextOptions{
			Timeout: playwright.Float(1500),
		})
		browser.LogError("Description InnerText", err)
	}
	detail := extractITViecDetailFields(page)
	if detail.Company != "" {
		company = detail.Company
	}
	if detail.Location != "" {
		location = detail.Location
	}
	if detail.PostedDate != "" {
		postedDate = detail.PostedDate
	} else if parsed := parseITViecPostedDate(postedDate, time.Now()); parsed != "" {
		postedDate = parsed
	}

	descriptionParts := []string{}
	if location != "" {
		descriptionParts = append(descriptionParts, "Location: "+location)
	}
	if postedDate != "" {
		descriptionParts = append(descriptionParts, "Posted: "+postedDate)
	}
	if description != "" {
		descriptionParts = append(descriptionParts, description)
	}

	job := &scraper.Job{
		Title:       strings.TrimSpace(title),
		Company:     strings.TrimSpace(company),
		URL:         fullURL,
		Salary:      strings.TrimSpace(salary),
		Location:    strings.TrimSpace(location),
		Description: strings.Join(strings.Fields(strings.Join(descriptionParts, "\n\n")), " "),
		Source:      "ITViec",
		Techstack:   cleanJoinedText(tags, "Golang"),
		PostedDate:  cleanText(postedDate, "Recent"),
	}

	//check keyword presence in title/desc
	kLower := strings.ToLower(keyword)
	if !strings.Contains(strings.ToLower(job.Title), kLower) && !strings.Contains(strings.ToLower(job.Description), kLower) {
		return nil, fmt.Errorf("keyword not found in job title or description")
	}
	return job, nil
}

func extractITViecDetailFields(page playwright.Page) itviecDetailFields {
	raw, err := page.Evaluate(`() => {
		const clean = (value) => (value || '').replace(/\s+/g, ' ').trim();
		const root = document.querySelector('div.preview-job-content, div.job-details') || document;
		const company = clean(root.querySelector('.employer-name')?.textContent);
		const blocks = Array.from(root.querySelectorAll('div.d-inline-block.text-dark-grey, div.preview-header-item'));
		const locationBlock = blocks.find((el) => el.querySelector('use[href*="#map-pin"]'));
		const postedBlock = blocks.find((el) => el.querySelector('use[href*="#clock"]'));
		const location = clean(locationBlock?.querySelector('.normal-text.text-rich-grey')?.textContent || locationBlock?.textContent);
		const postedRaw = clean(postedBlock?.querySelector('.normal-text.text-rich-grey')?.textContent || postedBlock?.textContent);
		return { company, location, postedRaw };
	}`)
	if err != nil {
		return itviecDetailFields{}
	}
	data, ok := raw.(map[string]interface{})
	if !ok {
		return itviecDetailFields{}
	}
	fields := itviecDetailFields{
		Company:   mapCleanString(data, "company"),
		Location:  mapCleanString(data, "location"),
		PostedRaw: mapCleanString(data, "postedRaw"),
	}
	fields.PostedDate = parseITViecPostedDate(fields.PostedRaw, time.Now())
	return fields
}

func mapCleanString(data map[string]interface{}, key string) string {
	value, ok := data[key]
	if !ok || value == nil {
		return ""
	}
	return cleanText(fmt.Sprint(value), "")
}

func parseITViecPostedDate(raw string, now time.Time) string {
	text := strings.ToLower(cleanText(raw, ""))
	if text == "" {
		return ""
	}
	if loc, err := time.LoadLocation("Asia/Ho_Chi_Minh"); err == nil {
		now = now.In(loc)
	}
	text = strings.ReplaceAll(text, "posted", " ")
	text = strings.ReplaceAll(text, "cập nhật", " ")
	text = strings.ReplaceAll(text, "cap nhat", " ")
	text = cleanText(text, "")
	if text == "" {
		return ""
	}
	if strings.Contains(text, "today") || strings.Contains(text, "hôm nay") || strings.Contains(text, "hom nay") || strings.Contains(text, "recent") {
		return now.Format("2006-01-02")
	}
	for _, layout := range []string{"2006-01-02", "02/01/2006", "2/1/2006", "02-01-2006", "2-1-2006"} {
		if parsed, err := time.ParseInLocation(layout, text, now.Location()); err == nil {
			return parsed.Format("2006-01-02")
		}
	}
	matches := regexp.MustCompile(`(?i)(\d+)\s*(minutes?|mins?|phút|phut|hours?|hrs?|giờ|gio|days?|ngày|ngay)\s*(ago|trước|truoc)?`).FindStringSubmatch(text)
	if len(matches) < 3 {
		return ""
	}
	amount, err := strconv.Atoi(matches[1])
	if err != nil {
		return ""
	}
	unit := matches[2]
	switch {
	case strings.HasPrefix(unit, "minute"), strings.HasPrefix(unit, "min"), strings.Contains(unit, "phút"), strings.Contains(unit, "phut"):
		now = now.Add(-time.Duration(amount) * time.Minute)
	case strings.HasPrefix(unit, "hour"), strings.HasPrefix(unit, "hr"), strings.Contains(unit, "giờ"), strings.Contains(unit, "gio"):
		now = now.Add(-time.Duration(amount) * time.Hour)
	case strings.HasPrefix(unit, "day"), strings.Contains(unit, "ngày"), strings.Contains(unit, "ngay"):
		now = now.AddDate(0, 0, -amount)
	default:
		return ""
	}
	return now.Format("2006-01-02")
}

func buildJobURL(card playwright.Locator, titleEl playwright.Locator) string {
	if url := browser.SafeAttribute(titleEl, "data-url"); strings.TrimSpace(url) != "" {
		return strings.TrimSpace(url)
	}
	if contentPath := browser.SafeAttribute(card, "data-search--job-selection-job-url-value"); strings.TrimSpace(contentPath) != "" {
		cleanPath := strings.TrimSpace(contentPath)
		if idx := strings.Index(cleanPath, "/content"); idx != -1 {
			cleanPath = cleanPath[:idx]
		}
		if strings.HasPrefix(cleanPath, "/") {
			cleanPath = "https://itviec.com" + cleanPath
		}
		if !strings.Contains(cleanPath, "?lab_feature=preview_jd_page") {
			cleanPath += "?lab_feature=preview_jd_page"
		}
		return cleanPath
	}
	return "https://itviec.com/it-jobs"
}

func cleanText(value, fallback string) string {
	cleaned := strings.Join(strings.Fields(value), " ")
	if cleaned == "" {
		return fallback
	}
	return cleaned
}

func cleanJoinedText(values []string, fallback string) string {
	cleaned := make([]string, 0, len(values))
	seen := make(map[string]bool)
	for _, value := range values {
		item := strings.Join(strings.Fields(value), " ")
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		cleaned = append(cleaned, item)
	}
	if len(cleaned) == 0 {
		return fallback
	}
	return strings.Join(cleaned, ", ")
}
