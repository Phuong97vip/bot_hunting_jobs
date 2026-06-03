package filter

import (
	"go-version/internal/scraper"
	"go-version/internal/text"
)

func ShouldIncludeJob(job scraper.Job) bool {
	searchText := text.Normalize(job.Title + " " + job.Description)
	//must contain golang/go
	if !keywordRegex.MatchString(searchText) {
		return false
	}

	//anti-title check: reject if title has toxic keywords AND does NOT contain go/golang
	titleText := text.Normalize(job.Title)
	if antiTitleRegex.MatchString(titleText) && !keywordRegex.MatchString(titleText) {
		return false
	}

	//must be recent (<= 60 days)
	if !IsRecentJob(job.PostedDate) {
		return false
	}

	return true
}
