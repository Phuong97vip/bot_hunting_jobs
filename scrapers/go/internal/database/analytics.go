package database

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"go-version/internal/models"
	"os"
	"time"
)

const (
	defaultVercelTargetKey       = "my-portfolio"
	defaultAnalyticsMetricWindow = "24h"
	defaultCloudflareTargetKey   = "workers"
	defaultCloudflareAccountID   = "05bdf9a77d8976b78faf594736063c5d"
)

func analyticsHash(v any) string {
	data, _ := json.Marshal(v)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func withDefault(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}

func defaultCFAccountID() string {
	return withDefault(os.Getenv("CLOUDFLARE_ACCOUNT_ID"), defaultCloudflareAccountID)
}

// GetLatestVercelSnapshot fetches the most recent Vercel analytics snapshot.
func (r *Repository) GetLatestVercelSnapshot(ctx context.Context) (*models.VercelStats, error) {
	stats, err := r.GetLatestVercelSnapshotFor(ctx, defaultVercelTargetKey, defaultAnalyticsMetricWindow)
	if err != nil {
		return nil, err
	}
	// Keep the legacy method returning only comparable metric fields.
	stats.TargetKey = ""
	stats.MetricWindow = ""
	stats.DataHash = ""
	return stats, nil
}

// GetLatestVercelSnapshotFor fetches the latest Vercel snapshot for a target/window pair.
func (r *Repository) GetLatestVercelSnapshotFor(ctx context.Context, targetKey, metricWindow string) (*models.VercelStats, error) {
	targetKey = withDefault(targetKey, defaultVercelTargetKey)
	metricWindow = withDefault(metricWindow, defaultAnalyticsMetricWindow)

	query := `
		SELECT target_key, metric_window, data_hash, raw_json
		FROM vercel
		WHERE target_key = $1 AND metric_window = $2
		ORDER BY scraped_at DESC
		LIMIT 1`
	var storedTargetKey, storedMetricWindow, dataHash string
	var rawJSON []byte
	err := r.db.QueryRow(ctx, query, targetKey, metricWindow).Scan(&storedTargetKey, &storedMetricWindow, &dataHash, &rawJSON)
	if err != nil {
		return nil, err
	}
	var stats models.VercelStats
	if err := json.Unmarshal(rawJSON, &stats); err != nil {
		return nil, err
	}
	stats.TargetKey = storedTargetKey
	stats.MetricWindow = storedMetricWindow
	stats.DataHash = dataHash
	return &stats, nil
}

// SaveVercelSnapshot inserts a new Vercel analytics snapshot row.
func (r *Repository) SaveVercelSnapshot(ctx context.Context, stats models.VercelStats) error {
	rawStats := stats
	rawStats.TargetKey = ""
	rawStats.MetricWindow = ""
	rawStats.DataHash = ""

	stats.TargetKey = withDefault(stats.TargetKey, defaultVercelTargetKey)
	stats.MetricWindow = withDefault(stats.MetricWindow, defaultAnalyticsMetricWindow)
	if stats.DataHash == "" {
		stats.DataHash = analyticsHash(rawStats)
	}

	rawJSON, _ := json.Marshal(rawStats)
	query := `
		INSERT INTO vercel (
			target_key, metric_window, visitors, page_views, bounce_rate, top_pages,
			referrers, countries, devices, os, raw_json, data_hash
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`
	_, err := r.db.Exec(ctx, query,
		stats.TargetKey, stats.MetricWindow, stats.Visitors, stats.PageViews, stats.BounceRate,
		stats.TopPages, stats.Referrers, stats.Countries, stats.Devices, stats.OS, string(rawJSON), stats.DataHash,
	)
	return err
}

// GetLatestCloudflareSnapshot fetches the most recent Cloudflare snapshot.
func (r *Repository) GetLatestCloudflareSnapshot(ctx context.Context) (*models.CloudflareStats, error) {
	return r.GetLatestCloudflareSnapshotFor(ctx, defaultCFAccountID(), defaultCloudflareTargetKey, defaultAnalyticsMetricWindow)
}

// GetLatestCloudflareSnapshotFor fetches the latest Cloudflare snapshot for an account/target/window tuple.
func (r *Repository) GetLatestCloudflareSnapshotFor(ctx context.Context, accountID, targetKey, metricWindow string) (*models.CloudflareStats, error) {
	accountID = withDefault(accountID, defaultCFAccountID())
	targetKey = withDefault(targetKey, defaultCloudflareTargetKey)
	metricWindow = withDefault(metricWindow, defaultAnalyticsMetricWindow)

	query := `
		SELECT account_id, target_key, metric_window, data_hash, last_sent_date, stats_json, total_requests
		FROM cloudflare
		WHERE account_id = $1 AND target_key = $2 AND metric_window = $3
		ORDER BY scraped_at DESC
		LIMIT 1`
	var storedAccountID, storedTargetKey, storedMetricWindow, hash string
	var lastSentDate time.Time
	var statsJSON []byte
	var totalRequests int

	err := r.db.QueryRow(ctx, query, accountID, targetKey, metricWindow).
		Scan(&storedAccountID, &storedTargetKey, &storedMetricWindow, &hash, &lastSentDate, &statsJSON, &totalRequests)
	if err != nil {
		return nil, err
	}

	var stats map[string]models.CloudflareWorkerInvocation
	if err := json.Unmarshal(statsJSON, &stats); err != nil {
		return nil, err
	}

	return &models.CloudflareStats{
		AccountID:     storedAccountID,
		TargetKey:     storedTargetKey,
		MetricWindow:  storedMetricWindow,
		Hash:          hash,
		LastSentDate:  lastSentDate.Format("2006-01-02"),
		TotalRequests: totalRequests,
		Stats:         stats,
	}, nil
}

// SaveCloudflareSnapshot inserts a new Cloudflare snapshot.
func (r *Repository) SaveCloudflareSnapshot(ctx context.Context, stats models.CloudflareStats) error {
	stats.AccountID = withDefault(stats.AccountID, defaultCFAccountID())
	stats.TargetKey = withDefault(stats.TargetKey, defaultCloudflareTargetKey)
	stats.MetricWindow = withDefault(stats.MetricWindow, defaultAnalyticsMetricWindow)
	if stats.Hash == "" {
		stats.Hash = analyticsHash(stats.Stats)
	}

	statsJSON, _ := json.Marshal(stats.Stats)
	query := `
		INSERT INTO cloudflare (account_id, target_key, metric_window, total_requests, stats_json, data_hash, last_sent_date)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`
	_, err := r.db.Exec(ctx, query,
		stats.AccountID, stats.TargetKey, stats.MetricWindow,
		stats.TotalRequests, string(statsJSON), stats.Hash, stats.LastSentDate,
	)
	return err
}

// LogIncident inserts an incident into scraper_incidents.
func (r *Repository) LogIncident(ctx context.Context, platform, incidentType, errorMsg, screenshotURL string) error {
	return r.LogIncidentWithContext(ctx, platform, incidentType, errorMsg, screenshotURL, nil)
}

// LogIncidentWithContext inserts an incident with optional JSON metadata.
func (r *Repository) LogIncidentWithContext(ctx context.Context, platform, incidentType, errorMsg, screenshotURL string, contextJSON []byte) error {
	if len(contextJSON) == 0 {
		contextJSON = []byte("{}")
	}

	query := `
		INSERT INTO scraper_incidents (platform, incident_type, error_msg, screenshot_url, context_json)
		VALUES ($1, $2, $3, $4, $5)`
	_, err := r.db.Exec(ctx, query, platform, incidentType, errorMsg, screenshotURL, string(contextJSON))
	if err != nil {
		return fmt.Errorf("failed to log incident: %w", err)
	}
	return nil
}
