package vietnamworks

import (
	"context"
	"fmt"
	"go-version/internal/browser"
	"go-version/internal/config"
	"go-version/internal/scraper"
	"log"
	"strings"

	"github.com/playwright-community/playwright-go"
)

type VietnamWorksScraper struct {
	cfg *config.Config
}

func NewVietnamWorksScraper(cfg *config.Config) *VietnamWorksScraper {
	return &VietnamWorksScraper{cfg: cfg}
}

func (s *VietnamWorksScraper) Name() string {
	return "VietnamWorks"
}

func (s *VietnamWorksScraper) Scrape(ctx context.Context, browserCtx playwright.BrowserContext) ([]scraper.Job, error) {
	log.Println("🇻🇳 Searching VietnamWorks...")

	page, err := browserCtx.NewPage()
	if err != nil {
		return nil, fmt.Errorf("failed to create page: %v", err)
	}
	defer page.Close()

	// URL provided by user
	searchUrl := "https://www.vietnamworks.com/viec-lam?q=golang&l=29.15&sortBy=date"
	log.Printf("  🔍 URL: %s", searchUrl)

	if _, err := page.Goto(searchUrl, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateNetworkidle,
		Timeout:   playwright.Float(60000),
	}); err != nil {
		return nil, fmt.Errorf("failed to goto search URL: %v", err)
	}

	// Stealth: Settle time
	browser.RandomDelay(3000, 5000)

	// Stealth: Human-like scroll
	if err := browser.HumanScroll(page); err != nil {
		log.Printf("⚠️ Warning: Stealth scroll failed: %v", err)
	}
	browser.RandomDelay(1000, 2000)

	// Extract jobs via Evaluate
	jobData, err := page.Evaluate(`() => {
		const results = [];
		const cards = document.querySelectorAll('div.search_list.view_job_item');
		
		cards.forEach(card => {
			try {
				const titleAnchor = card.querySelector('h2 a');
				const title = titleAnchor?.innerText?.replace(/^Mới\s+/, '').trim();
				const url = titleAnchor?.href;
				
				if (!title || !url) return;

				const companyAnchor = card.querySelector('div[class*="gUZzDT"] a, a[title][href*="/nha-tuyen-dung/"]');
				const company = companyAnchor?.innerText?.trim() || 'Unknown Company';

				const salarySpan = card.querySelector('span[class*="cfzaBi"]');
				const salary = salarySpan?.innerText?.trim() || 'Negotiable';

				const locationSpan = card.querySelector('span[class*="kVIiDJ"]');
				const location = locationSpan?.innerText?.trim() || 'Unknown';

				const dateText = card.querySelector('div[class*="cOFrSM"]')?.innerText?.trim() || 'Today';

				const techTags = Array.from(card.querySelectorAll('label[class*="jJOvRn"]'))
					.map(lbl => lbl.title || lbl.innerText)
					.filter(Boolean);

				results.push({
					title,
					url,
					company,
					location,
					salary,
					dateText,
					techTags
				});
			} catch (e) {}
		});
		return results;
	}`)

	if err != nil {
		return nil, fmt.Errorf("failed to evaluate job extraction: %v", err)
	}

	// Cast jobData to []interface{} and then to our Job struct
	rawJobs := jobData.([]interface{})
	log.Printf("  📦 Found %d job cards", len(rawJobs))

	detailPage, err := browserCtx.NewPage()
	if err != nil {
		log.Printf("  ⚠️ VietnamWorks detail page disabled: %v", err)
	}
	if detailPage != nil {
		defer detailPage.Close()
	}

	var jobs []scraper.Job
	for _, raw := range rawJobs {
		item := raw.(map[string]interface{})

		title := item["title"].(string)
		company := item["company"].(string)
		url := item["url"].(string)
		location := item["location"].(string)
		salary := item["salary"].(string)
		dateText := item["dateText"].(string)

		var techTags []string
		for _, tag := range item["techTags"].([]interface{}) {
			techTags = append(techTags, tag.(string))
		}

		job := scraper.Job{
			Title:       title,
			Company:     company,
			URL:         url,
			Location:    location,
			Salary:      salary,
			Source:      "VietnamWorks",
			Description: fmt.Sprintf("Salary: %s | Tags: %s | Posted: %s", salary, strings.Join(techTags, ", "), dateText),
			PostedDate:  dateText,
			Techstack:   strings.Join(techTags, ", "),
		}

		enrichVietnamWorksDetail(detailPage, &job)
		jobs = append(jobs, job)
	}

	return jobs, nil
}

func enrichVietnamWorksDetail(detailPage playwright.Page, job *scraper.Job) {
	if detailPage == nil || job == nil || strings.TrimSpace(job.URL) == "" {
		return
	}

	if _, err := detailPage.Goto(job.URL, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateDomcontentloaded,
		Timeout:   playwright.Float(60000),
	}); err != nil {
		log.Printf("      ⚠️ VietnamWorks detail goto failed: %v", err)
		return
	}
	detailPage.WaitForTimeout(1500)

	showMore := detailPage.Locator(`button[aria-label="Xem thêm"], button:has-text("Xem thêm")`)
	if browser.SafeCount(showMore) > 0 {
		if err := showMore.First().Click(playwright.LocatorClickOptions{Timeout: playwright.Float(3000)}); err == nil {
			detailPage.WaitForTimeout(800)
		}
	}

	rawDetail, err := detailPage.Evaluate(`() => {
		const clean = (value) => (value || '').replace(/\s+/g, ' ').trim();
		const bodyText = document.body?.innerText || '';
		const lines = bodyText.split(/\n+/).map(clean).filter(Boolean);

		const labelValue = (label) => {
			const normalizedLabel = label.toUpperCase();
			for (let i = 0; i < lines.length; i++) {
				if (lines[i].toUpperCase() === normalizedLabel) {
					return lines[i + 1] || '';
				}
			}
			const re = new RegExp(label + '\\s*\\n\\s*([^\\n]+)', 'i');
			return bodyText.match(re)?.[1]?.trim() || '';
		};

		const findLocation = () => {
			const cityPattern = /(Hà Nội|Ha Noi|Hồ Chí Minh|Ho Chi Minh|TP\\.?\\s*HCM|HCM|Sài Gòn|Sai Gon|Cần Thơ|Can Tho)/i;
			const cityMatchPattern = /(Hà Nội|Ha Noi|Hồ Chí Minh|Ho Chi Minh|TP\\.?\\s*HCM|HCM|Sài Gòn|Sai Gon|Cần Thơ|Can Tho)/gi;
			const candidates = Array.from(document.querySelectorAll('span, div'))
				.map((element) => clean(element.innerText || element.textContent || ''))
				.filter((text) => text.length > 0 && text.length <= 80 && cityPattern.test(text))
				.filter((text) => !/việc làm|jobs|tuyển dụng|nhà tuyển dụng|ứng tuyển/i.test(text));
			for (const candidate of candidates) {
				if (candidate.includes(',') || cityPattern.test(candidate)) return candidate;
			}
			const matches = Array.from(new Set((bodyText.match(cityMatchPattern) || []).map(clean)));
			if (matches.length > 0) return matches.slice(0, 3).join(', ');
			return '';
		};

		const info = {
			postedDate: labelValue('NGÀY ĐĂNG'),
			level: labelValue('CẤP BẬC'),
			industry: labelValue('NGÀNH NGHỀ'),
			techStack: labelValue('KỸ NĂNG'),
			minYears: labelValue('SỐ NĂM KINH NGHIỆM TỐI THIỂU'),
			workType: labelValue('LOẠI HÌNH LÀM VIỆC'),
			workDays: labelValue('NGÀY LÀM VIỆC'),
			workHours: labelValue('GIỜ LÀM VIỆC'),
			location: findLocation(),
			description: bodyText
		};
		return info;
	}`)
	if err != nil {
		log.Printf("      ⚠️ VietnamWorks detail extraction failed: %v", err)
		return
	}

	detail, ok := rawDetail.(map[string]interface{})
	if !ok {
		return
	}
	if postedDate := stringValue(detail, "postedDate"); postedDate != "" {
		job.PostedDate = postedDate
	}
	if location := stringValue(detail, "location"); location != "" {
		job.Location = location
	}
	if techStack := stringValue(detail, "techStack"); techStack != "" {
		job.Techstack = techStack
	}
	applyVietnamWorksLevel(job, stringValue(detail, "level"))
	if description := stringValue(detail, "description"); description != "" {
		job.Description = buildVietnamWorksDescription(*job, detail, description)
	}
	log.Printf("      📄 Detail extracted: posted=%q location=%q tech=%q", job.PostedDate, job.Location, job.Techstack)
}

func buildVietnamWorksDescription(job scraper.Job, detail map[string]interface{}, bodyText string) string {
	parts := []string{
		"Salary: " + job.Salary,
		"Location: " + job.Location,
		"Posted: " + job.PostedDate,
		"Level: " + stringValue(detail, "level"),
		"Min years: " + stringValue(detail, "minYears"),
		"Work type: " + stringValue(detail, "workType"),
		"Work days: " + stringValue(detail, "workDays"),
		"Work hours: " + stringValue(detail, "workHours"),
		"Tags: " + job.Techstack,
	}
	return strings.Join(parts, " | ") + "\n\n" + bodyText
}

func applyVietnamWorksLevel(job *scraper.Job, levelText string) {
	levelText = strings.TrimSpace(levelText)
	if job == nil || levelText == "" {
		return
	}
	normalized := strings.ToLower(levelText)
	var code string
	var rank int
	switch {
	case strings.Contains(normalized, "thực tập") || strings.Contains(normalized, "intern"):
		code, rank = "intern", 0
	case strings.Contains(normalized, "mới tốt nghiệp") || strings.Contains(normalized, "fresher"):
		code, rank = "fresher", 1
	case strings.Contains(normalized, "trưởng phòng") || strings.Contains(normalized, "giám đốc") || strings.Contains(normalized, "manager"):
		code, rank = "manager", 6
	case strings.Contains(normalized, "trưởng nhóm") || strings.Contains(normalized, "lead"):
		code, rank = "lead", 5
	case strings.Contains(normalized, "senior") || strings.Contains(normalized, "cao cấp"):
		code, rank = "senior", 4
	case strings.Contains(normalized, "junior"):
		code, rank = "junior", 2
	case strings.Contains(normalized, "nhân viên"):
		code, rank = "junior", 2
	default:
		return
	}
	confidence := 0.9
	job.LevelCode = code
	job.LevelRank = &rank
	job.LevelConfidence = &confidence
	job.LevelEvidence = "VietnamWorks CẤP BẬC: " + levelText
	job.LevelSource = "vietnamworks"
}

func stringValue(values map[string]interface{}, key string) string {
	value, ok := values[key]
	if !ok || value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(value))
}
