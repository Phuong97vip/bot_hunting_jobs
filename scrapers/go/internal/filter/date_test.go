package filter

import (
	"testing"
	"time"
)

func TestIsRecentJob(t *testing.T) {
	now := time.Now()
	recentISO := now.Add(-5 * 24 * time.Hour).Format("2006-01-02")
	oldISO := now.Add(-65 * 24 * time.Hour).Format("2006-01-02")

	recentSlash := now.Add(-5 * 24 * time.Hour).Format("02/01/2006")
	oldSlash := now.Add(-65 * 24 * time.Hour).Format("02/01/2006")

	tests := []struct {
		name     string
		dateStr  string
		expected bool
	}{
		{
			name:     "Empty date",
			dateStr:  "",
			expected: true,
		},
		{
			name:     "N/A date",
			dateStr:  "N/A",
			expected: true,
		},
		{
			name:     "Recent keyword",
			dateStr:  "Recent",
			expected: true,
		},
		{
			name:     "Recent ISO format",
			dateStr:  recentISO,
			expected: true,
		},
		{
			name:     "Old ISO format",
			dateStr:  oldISO,
			expected: false,
		},
		{
			name:     "Recent slash format",
			dateStr:  recentSlash,
			expected: true,
		},
		{
			name:     "Old slash format",
			dateStr:  oldSlash,
			expected: false,
		},
		{
			name:     "Current year fallback",
			dateStr:  "Year 2026",
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IsRecentJob(tt.dateStr)
			if got != tt.expected {
				t.Errorf("IsRecentJob(%q) = %v; want %v", tt.dateStr, got, tt.expected)
			}
		})
	}
}

func TestNormalizeJobDate(t *testing.T) {
	now := time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		dateStr  string
		expected string
	}{
		{
			name:     "English Facebook date",
			dateStr:  "Monday 11 May 2026 at 10:55",
			expected: "2026-05-11",
		},
		{
			name:     "English Facebook date with hour only",
			dateStr:  "Saturday 28 February 2026 at 17",
			expected: "2026-02-28",
		},
		{
			name:     "Vietnamese Facebook date",
			dateStr:  "Thứ Tư, 4 Tháng 2, 2026 lúc 10:21",
			expected: "2026-02-04",
		},
		{
			name:     "Vietnamese Facebook date in March",
			dateStr:  "Thứ Tư, 4 Tháng 3, 2026 lúc 23:16",
			expected: "2026-03-04",
		},
		{
			name:     "Recent remains unknown",
			dateStr:  "Recent",
			expected: "Recent",
		},
		{
			name:     "Unknown remains unknown",
			dateStr:  "Unknown",
			expected: "Unknown",
		},
		{
			name:     "Relative date",
			dateStr:  "2 days ago",
			expected: "2026-05-31",
		},
		{
			name:     "Slash date",
			dateStr:  "25/05/2026",
			expected: "2026-05-25",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := NormalizeJobDateWithNow(tt.dateStr, now)
			if got != tt.expected {
				t.Errorf("NormalizeJobDateWithNow(%q) = %q; want %q", tt.dateStr, got, tt.expected)
			}
		})
	}
}
