package topdev

import (
	"net/url"
	"strings"
)

func buildSearchURL(keyword, levelID string) string {
	params := url.Values{}
	params.Set("keyword", keyword)
	params.Set("page", "1")
	params.Set("region_ids", "79,92")
	if levelID != "" {
		params.Set("job_levels_ids", levelID)
	}
	return topDevBaseURL + "/jobs/search?" + params.Encode()
}

func normalizeTopDevURL(link string) string {
	if strings.HasPrefix(link, "http") {
		return link
	}
	if strings.HasPrefix(link, "/") {
		return topDevBaseURL + link
	}
	return topDevBaseURL + "/" + link
}
