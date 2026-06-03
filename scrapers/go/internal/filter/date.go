package filter

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

const sixtyDaysMs = 60 * 24 * 60 * 60 * 1000

var (
	isoDateRegex  = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)
	yearOnlyRegex = regexp.MustCompile(`\b(20\d{2})\b`)
	dmyDateRegex  = regexp.MustCompile(`\b(\d{1,2})[/-](\d{1,2})[/-](20\d{2})\b`)
	vnDateRegex   = regexp.MustCompile(`\b(\d{1,2})\s+thang\s+(\d{1,2}),?\s*(20\d{2})\b`)
	enDMYRegex    = regexp.MustCompile(`\b(\d{1,2})\s+(jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|jun(?:e)?|jul(?:y)?|aug(?:ust)?|sep(?:tember)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)\s+(20\d{2})\b`)
	enMDYRegex    = regexp.MustCompile(`\b(jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|jun(?:e)?|jul(?:y)?|aug(?:ust)?|sep(?:tember)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)\s+(\d{1,2}),?\s+(20\d{2})\b`)
	relativeRegex = regexp.MustCompile(`\b(\d+)\s*(minutes?|mins?|min|phut|hours?|hrs?|gio|days?|ngay|weeks?|tuan|months?|thang|h|d|w)\b`)
)

func IsRecentJob(dateStr string) bool {
	if dateStr == "" || dateStr == "N/A" || strings.EqualFold(dateStr, "Recent") {
		return true
	}

	now := time.Now()
	if jobDate, ok := ParseJobDate(dateStr, now); ok {
		return isWithin60Days(now, jobDate)
	}

	//case 3: year only fallback
	if match := yearOnlyRegex.FindStringSubmatch(dateStr); match != nil {
		year, _ := strconv.Atoi(match[1])
		validYears := []int{now.Year(), now.Year() - 1}
		for _, validYear := range validYears {
			if year == validYear {
				return true
			}
		}
		return false
	}

	//default
	return true
}

func NormalizeJobDate(dateStr string) string {
	return NormalizeJobDateWithNow(dateStr, time.Now())
}

func NormalizeJobDateWithNow(dateStr string, now time.Time) string {
	raw := strings.Join(strings.Fields(dateStr), " ")
	if raw == "" {
		return ""
	}
	lower := strings.ToLower(raw)
	if lower == "n/a" || lower == "unknown" || lower == "recent" {
		return raw
	}
	if parsed, ok := ParseJobDate(raw, now); ok {
		return parsed.Format("2006-01-02")
	}
	return raw
}

func ParseJobDate(dateStr string, now time.Time) (time.Time, bool) {
	raw := strings.Join(strings.Fields(dateStr), " ")
	if raw == "" {
		return time.Time{}, false
	}
	if loc, err := time.LoadLocation("Asia/Ho_Chi_Minh"); err == nil {
		now = now.In(loc)
	}

	if isoDateRegex.MatchString(raw) {
		if parsed, err := time.ParseInLocation("2006-01-02", raw[:10], now.Location()); err == nil {
			return parsed, true
		}
	}

	normalized := normalizeDateText(raw)

	if parsed, ok := parseDMYMatch(dmyDateRegex.FindStringSubmatch(normalized), now); ok {
		return parsed, true
	}
	if parsed, ok := parseDMYMatch(vnDateRegex.FindStringSubmatch(normalized), now); ok {
		return parsed, true
	}
	if match := enDMYRegex.FindStringSubmatch(normalized); len(match) == 4 {
		day, _ := strconv.Atoi(match[1])
		month := englishMonth(match[2])
		year, _ := strconv.Atoi(match[3])
		if month > 0 {
			return time.Date(year, month, day, 0, 0, 0, 0, now.Location()), true
		}
	}
	if match := enMDYRegex.FindStringSubmatch(normalized); len(match) == 4 {
		month := englishMonth(match[1])
		day, _ := strconv.Atoi(match[2])
		year, _ := strconv.Atoi(match[3])
		if month > 0 {
			return time.Date(year, month, day, 0, 0, 0, 0, now.Location()), true
		}
	}

	switch {
	case regexp.MustCompile(`\b(today|hom nay|just now|vua xong)\b`).MatchString(normalized):
		return startOfDay(now), true
	case regexp.MustCompile(`\b(yesterday|hom qua)\b`).MatchString(normalized):
		return startOfDay(now.AddDate(0, 0, -1)), true
	}

	if match := relativeRegex.FindStringSubmatch(normalized); len(match) == 3 {
		amount, err := strconv.Atoi(match[1])
		if err != nil {
			return time.Time{}, false
		}
		unit := match[2]
		switch {
		case strings.HasPrefix(unit, "minute") || strings.HasPrefix(unit, "min") || unit == "phut":
			return now.Add(-time.Duration(amount) * time.Minute), true
		case strings.HasPrefix(unit, "hour") || strings.HasPrefix(unit, "hr") || unit == "gio" || unit == "h":
			return now.Add(-time.Duration(amount) * time.Hour), true
		case strings.HasPrefix(unit, "day") || unit == "ngay" || unit == "d":
			return startOfDay(now.AddDate(0, 0, -amount)), true
		case strings.HasPrefix(unit, "week") || unit == "tuan" || unit == "w":
			return startOfDay(now.AddDate(0, 0, -7*amount)), true
		case strings.HasPrefix(unit, "month") || unit == "thang":
			return startOfDay(now.AddDate(0, -amount, 0)), true
		}
	}

	return time.Time{}, false
}

func isWithin60Days(now, jobDate time.Time) bool {
	diff := now.Sub(jobDate)
	//reject if older than 60 days
	if diff > 60*24*time.Hour {
		return false
	}

	//reject if future date >2 days (timezone issues)
	if diff < -2*24*time.Hour {
		return false
	}
	return true
}

func parseDMYMatch(match []string, now time.Time) (time.Time, bool) {
	if len(match) != 4 {
		return time.Time{}, false
	}
	day, _ := strconv.Atoi(match[1])
	month, _ := strconv.Atoi(match[2])
	year, _ := strconv.Atoi(match[3])
	if day < 1 || day > 31 || month < 1 || month > 12 {
		return time.Time{}, false
	}
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, now.Location()), true
}

func normalizeDateText(value string) string {
	value = strings.ToLower(value)
	decomposed := norm.NFD.String(value)
	var builder strings.Builder
	for _, r := range decomposed {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		switch r {
		case 'đ':
			builder.WriteRune('d')
		default:
			builder.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(builder.String()), " ")
}

func englishMonth(value string) time.Month {
	switch strings.ToLower(value[:3]) {
	case "jan":
		return time.January
	case "feb":
		return time.February
	case "mar":
		return time.March
	case "apr":
		return time.April
	case "may":
		return time.May
	case "jun":
		return time.June
	case "jul":
		return time.July
	case "aug":
		return time.August
	case "sep":
		return time.September
	case "oct":
		return time.October
	case "nov":
		return time.November
	case "dec":
		return time.December
	default:
		return 0
	}
}

func startOfDay(value time.Time) time.Time {
	return time.Date(value.Year(), value.Month(), value.Day(), 0, 0, 0, 0, value.Location())
}
