package topdev

import "go-version/internal/config"

type TopDevScraper struct {
	cfg *config.Config
}

type topDevLevel struct {
	ID   string
	Name string
}

var topDevLevels = []topDevLevel{
	{ID: "", Name: "All Levels"},
}

const (
	topDevHomeURL = "https://topdev.vn/"
	topDevBaseURL = "https://topdev.vn"
)
