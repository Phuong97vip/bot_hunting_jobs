package cloudflare

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"go-version/internal/config"
	"go-version/internal/database"
	"go-version/internal/models"
	"go-version/internal/scraper"
	"go-version/internal/telegram"

	"github.com/playwright-community/playwright-go"
)

type CloudflareScraper struct {
	cfg  *config.Config
	repo *database.Repository
	bot  *telegram.Bot
}

func NewCloudflareScraper(cfg *config.Config, repo *database.Repository, bot *telegram.Bot) *CloudflareScraper {
	return &CloudflareScraper{
		cfg:  cfg,
		repo: repo,
		bot:  bot,
	}
}

func (s *CloudflareScraper) Name() string {
	return "Cloudflare Worker Analytics"
}

func parseAnalyticsWindow(window string) time.Duration {
	if window == "" {
		return 24 * time.Hour
	}
	if d, err := time.ParseDuration(window); err == nil {
		return d
	}
	if strings.HasSuffix(window, "d") {
		days, err := strconv.Atoi(strings.TrimSuffix(window, "d"))
		if err == nil && days > 0 {
			return time.Duration(days) * 24 * time.Hour
		}
	}
	return 24 * time.Hour
}

func observationKey(now time.Time, bucketHours int) string {
	if bucketHours <= 0 {
		bucketHours = 4
	}
	bucket := int64(bucketHours) * int64(time.Hour)
	return fmt.Sprintf("bucket:%d", now.UnixNano()/bucket)
}

// Scrape uses HTTP directly (no browser needed)
func (s *CloudflareScraper) Scrape(ctx context.Context, browserCtx playwright.BrowserContext) ([]scraper.Job, error) {
	apiToken := os.Getenv("CLOUDFLARE_API_KEY")
	accountId := s.cfg.CloudflareAccountID

	if apiToken == "" {
		fmt.Println("  ⚠️ CLOUDFLARE_API_KEY not found in env. Skipping...")
		return nil, nil
	}

	fmt.Println("🌩️ Checking Cloudflare Worker Analytics...")

	now := time.Now()
	analyticsDuration := parseAnalyticsWindow(s.cfg.AnalyticsWindow)
	windowStart := now.Add(-analyticsDuration)

	query := fmt.Sprintf(`
      query Viewer {
        viewer {
          accounts(filter: {accountTag: "%s"}) {
            workersInvocationsAdaptive(
              limit: 10,
              filter: {
                datetime_geq: "%s",
                datetime_leq: "%s"
              }
            ) {
              sum {
                requests
                errors
              }
              dimensions {
                scriptName
              }
            }
          }
        }
      }
    `, accountId, windowStart.Format(time.RFC3339), now.Format(time.RFC3339))

	reqBody, _ := json.Marshal(map[string]string{"query": query})
	req, err := http.NewRequestWithContext(ctx, "POST", "https://api.cloudflare.com/client/v4/graphql", bytes.NewReader(reqBody))
	if err != nil {
		fmt.Printf("  ❌ Cloudflare Error: %v\n", err)
		return nil, nil
	}

	req.Header.Set("Authorization", "Bearer "+apiToken)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Printf("  ❌ Cloudflare API Error: %v\n", err)
		return nil, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)

	type CFResponse struct {
		Errors []interface{} `json:"errors"`
		Data   struct {
			Viewer struct {
				Accounts []struct {
					WorkersInvocationsAdaptive []struct {
						Sum struct {
							Requests int `json:"requests"`
							Errors   int `json:"errors"`
						} `json:"sum"`
						Dimensions struct {
							ScriptName string `json:"scriptName"`
						} `json:"dimensions"`
					} `json:"workersInvocationsAdaptive"`
				} `json:"accounts"`
			} `json:"viewer"`
		} `json:"data"`
	}

	var parsed CFResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		fmt.Printf("  ❌ Cloudflare API Parse Error: %v\n", err)
		return nil, nil
	}

	if len(parsed.Errors) > 0 {
		fmt.Printf("  ❌ Cloudflare GraphQL Errors: %v\n", parsed.Errors)
		return nil, nil
	}

	if len(parsed.Data.Viewer.Accounts) == 0 {
		fmt.Println("  ℹ️ No Cloudflare Worker traffic in last 24h.")
		return nil, nil
	}

	data := parsed.Data.Viewer.Accounts[0].WorkersInvocationsAdaptive
	if len(data) == 0 {
		fmt.Println("  ℹ️ No Cloudflare Worker traffic in last 24h.")
		return nil, nil
	}

	currentStats := make(map[string]models.CloudflareWorkerInvocation)
	totalRequests := 0
	for _, item := range data {
		name := item.Dimensions.ScriptName
		reqs := item.Sum.Requests
		errs := item.Sum.Errors
		currentStats[name] = models.CloudflareWorkerInvocation{
			Requests: reqs,
			Errors:   errs,
		}
		totalRequests += reqs
	}

	statsJSON, _ := json.MarshalIndent(currentStats, "", "  ")
	fmt.Printf("  📊 Current Cloudflare Stats:\n%s\n", string(statsJSON))

	latestTimestamp, err := fetchLatestInvocationTimestamp(ctx, client, apiToken, accountId, windowStart, now)
	if err != nil {
		fmt.Printf("  ⚠️ Failed to fetch latest timestamp, relying on observation bucket: %v\n", err)
		latestTimestamp = observationKey(now, s.cfg.ObservationBucketHours)
	}

	currentHash := hashCloudflareStats(currentStats, latestTimestamp)

	// Get VN time (UTC+7)
	loc := time.FixedZone("VN", 7*3600)
	todayVN := now.In(loc).Format("2006-01-02")

	if s.repo != nil {
		cachedData, err := s.repo.GetLatestCloudflareSnapshotFor(ctx, accountId, s.cfg.CloudflareTargetKey, s.cfg.AnalyticsWindow)
		if err != nil {
			cachedData = &models.CloudflareStats{}
		}

		isNewDay := cachedData.LastSentDate != todayVN
		isDataChanged := currentHash != cachedData.Hash
		hasTraffic := totalRequests > 0

		shouldNotify := hasTraffic && (isDataChanged || isNewDay)
		fmt.Printf("  📋 Cache check → today: %s, lastSentDate: %s, hashChanged: %v, newDay: %v, hasTraffic: %v\n",
			todayVN, cachedData.LastSentDate, isDataChanged, isNewDay, hasTraffic)

		if shouldNotify {
			reason := "📈 Traffic changed"
			if isNewDay && !isDataChanged {
				reason = "🗓️ New day — daily summary"
			}
			fmt.Printf("  🔔 Notifying: %s\n", reason)

			msg := fmt.Sprintf("🌩️ *Cloudflare Workers Report* (%s)\n_Reason: %s_\n", s.cfg.AnalyticsWindow, reason)
			for name, stats := range currentStats {
				msg += fmt.Sprintf("\n📦 *%s*:\n  • Requests: `%d`\n  • Errors: `%d`", name, stats.Requests, stats.Errors)
			}

			if s.bot != nil {
				s.bot.SendMarkdownToOwner(msg)
			}

			s.repo.SaveCloudflareSnapshot(ctx, models.CloudflareStats{
				AccountID:     accountId,
				TargetKey:     s.cfg.CloudflareTargetKey,
				MetricWindow:  s.cfg.AnalyticsWindow,
				Hash:          currentHash,
				LastSentDate:  todayVN,
				Timestamp:     now.Format(time.RFC3339),
				TotalRequests: totalRequests,
				Stats:         currentStats,
			})
			fmt.Printf("  ✅ Cache updated (hash + lastSentDate → %s).\n", todayVN)
		} else if !hasTraffic {
			fmt.Println("  💤 No traffic in last 24h. Skipping notification.")
		} else {
			fmt.Printf("  💤 Cloudflare data unchanged and already reported today (%s). Skipping.\n", todayVN)
		}
	}

	return nil, nil
}

func fetchLatestInvocationTimestamp(ctx context.Context, client *http.Client, apiToken, accountID string, windowStart, windowEnd time.Time) (string, error) {
	query := fmt.Sprintf(`
      query Viewer {
        viewer {
          accounts(filter: {accountTag: "%s"}) {
            workersInvocationsAdaptive(
              limit: 1,
              filter: {
                datetime_geq: "%s",
                datetime_leq: "%s"
              },
              orderBy: [datetime_DESC]
            ) {
              dimensions {
                datetime
              }
            }
          }
        }
      }
    `, accountID, windowStart.Format(time.RFC3339), windowEnd.Format(time.RFC3339))

	reqBody, _ := json.Marshal(map[string]string{"query": query})
	req, err := http.NewRequestWithContext(ctx, "POST", "https://api.cloudflare.com/client/v4/graphql", bytes.NewReader(reqBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+apiToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var parsed struct {
		Errors []interface{} `json:"errors"`
		Data   struct {
			Viewer struct {
				Accounts []struct {
					WorkersInvocationsAdaptive []struct {
						Dimensions struct {
							Datetime string `json:"datetime"`
						} `json:"dimensions"`
					} `json:"workersInvocationsAdaptive"`
				} `json:"accounts"`
			} `json:"viewer"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Errors) > 0 {
		return "", fmt.Errorf("graphql errors: %v", parsed.Errors)
	}
	if len(parsed.Data.Viewer.Accounts) == 0 || len(parsed.Data.Viewer.Accounts[0].WorkersInvocationsAdaptive) == 0 {
		return "", fmt.Errorf("no latest invocation timestamp")
	}
	return parsed.Data.Viewer.Accounts[0].WorkersInvocationsAdaptive[0].Dimensions.Datetime, nil
}

func hashCloudflareStats(stats map[string]models.CloudflareWorkerInvocation, latestTimestamp string) string {
	canonicalStats := make(map[string]map[string]int, len(stats))
	for name, invocation := range stats {
		canonicalStats[name] = map[string]int{
			"errors":   invocation.Errors,
			"requests": invocation.Requests,
		}
	}
	payload := map[string]any{
		"stats":           canonicalStats,
		"latestTimestamp": latestTimestamp,
	}
	hashData, _ := json.Marshal(payload)
	hashBytes := sha256.Sum256(hashData)
	return hex.EncodeToString(hashBytes[:])
}
