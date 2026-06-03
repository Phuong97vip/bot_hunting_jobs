package topdev

import (
	"context"
	"go-version/internal/browser"
	"go-version/internal/filter"
	"go-version/internal/scraper"
	"go-version/internal/text"
	"log"
	"strings"

	"github.com/playwright-community/playwright-go"
)

func extractJobFromCard(ctx context.Context, page playwright.Page, card playwright.Locator, keyword, levelName string) (scraper.Job, bool) {
	if ctx.Err() != nil {
		return scraper.Job{}, false
	}

	titleEl := card.Locator(`a[href*="/detail-jobs/"], a[href*="/viec-lam/"]`).First()
	title, _ := titleEl.TextContent(playwright.LocatorTextContentOptions{Timeout: playwright.Float(1000)})
	link, _ := titleEl.GetAttribute("href", playwright.LocatorGetAttributeOptions{Timeout: playwright.Float(1000)})

	title = strings.TrimSpace(title)
	if title == "" || link == "" {
		return scraper.Job{}, false
	}

	company, _ := card.Locator(`span.text-text-500.line-clamp-1, a[href*="/companies/"], a[href*="/nha-tuyen-dung/"]`).First().TextContent(playwright.LocatorTextContentOptions{Timeout: playwright.Float(1000)})
	salary, err := card.Locator(`span.text-brand-500`).First().TextContent(playwright.LocatorTextContentOptions{Timeout: playwright.Float(1000)})
	if err != nil || strings.TrimSpace(salary) == "" {
		salary = "Negotiable"
	}

	job := scraper.Job{
		Title:      title,
		Company:    cleanCompany(company),
		URL:        normalizeTopDevURL(link),
		Salary:     strings.TrimSpace(salary),
		Location:   extractLocation(card),
		Source:     "TopDev",
		Techstack:  "Golang",
		PostedDate: "Recent",
	}

	description := extractDescription(page, card, title)
	job.Description = strings.TrimSpace(trimDescription(description))
	job.MatchScore = filter.CalculateMatchScore(job)

	if !matchesKeyword(job, keyword) || !filter.ShouldIncludeJob(job) {
		return scraper.Job{}, false
	}

	return job, true
}

func extractDescription(page playwright.Page, card playwright.Locator, title string) string {
	_ = card.ScrollIntoViewIfNeeded()
	browser.RandomDelay(300, 600)
	if err := card.Click(playwright.LocatorClickOptions{Force: playwright.Bool(true), Timeout: playwright.Float(3000)}); err != nil {
		log.Printf("      ⚠️ Could not open TopDev detail panel for %s: %v", title, err)
	}
	browser.RandomDelay(800, 1200)

	detailContainer := page.Locator(`div.h-\[54vh\].overflow-auto, div.xl\:h-\[66vh\]`).First()
	_ = detailContainer.WaitFor(playwright.LocatorWaitForOptions{
		State:   playwright.WaitForSelectorStateVisible,
		Timeout: playwright.Float(5000),
	})
	description, _ := detailContainer.TextContent(playwright.LocatorTextContentOptions{Timeout: playwright.Float(2000)})
	return description
}

func extractLocation(card playwright.Locator) string {
	texts, err := card.Locator(`span.line-clamp-1`).AllTextContents()
	if err != nil {
		return "Unknown"
	}

	for _, item := range texts {
		clean := strings.TrimSpace(item)
		normalized := text.Normalize(clean)
		if strings.Contains(normalized, "ho chi minh") || strings.Contains(normalized, "can tho") {
			return clean
		}
	}

	return "Unknown"
}

func cleanCompany(company string) string {
	return strings.TrimSpace(strings.ReplaceAll(company, "Logo", ""))
}

func trimDescription(description string) string {
	description = strings.TrimSpace(description)
	if len([]rune(description)) <= 5000 {
		return description
	}
	return string([]rune(description)[:5000])
}

func matchesKeyword(job scraper.Job, keyword string) bool {
	searchText := text.Normalize(job.Title + " " + job.Description)
	keywordText := text.Normalize(keyword)
	return strings.Contains(searchText, keywordText) ||
		strings.Contains(searchText, "golang") ||
		strings.Contains(searchText, " go ")
}

func dedupeJobs(jobs []scraper.Job) []scraper.Job {
	uniqueJobs := make([]scraper.Job, 0, len(jobs))
	seenURLs := make(map[string]bool)
	for _, job := range jobs {
		if job.URL == "" || seenURLs[job.URL] {
			continue
		}
		seenURLs[job.URL] = true
		uniqueJobs = append(uniqueJobs, job)
	}
	return uniqueJobs
}
