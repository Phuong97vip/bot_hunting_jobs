// Load envs from .env
// Load YAML config
// Validate config
// Provide default values

package config

import (
	"log"
	"os"
	"strconv"

	"github.com/joho/godotenv"
	"gopkg.in/yaml.v3"
)

type Config struct {
	TelegramToken          string   `yaml:"telegram_token" env:"TELEGRAM_BOT_TOKEN"`
	TelegramChatID         int64    `yaml:"telegram_chat_id" env:"TELEGRAM_CHAT_ID"`
	Keywords               []string `yaml:"keywords"`
	SocialSearchKeywords   []string `yaml:"social_search_keywords"`
	VercelURL              string   `yaml:"vercel_url" env:"VERCEL_ANALYTICS_URL"`
	VercelTargetKey        string   `yaml:"vercel_target_key" env:"VERCEL_TARGET_KEY"`
	AnalyticsWindow        string   `yaml:"analytics_window" env:"ANALYTICS_METRIC_WINDOW"`
	ObservationBucketHours int      `yaml:"analytics_observation_bucket_hours" env:"ANALYTICS_OBSERVATION_BUCKET_HOURS"`
	CloudflareAccountID    string   `yaml:"cloudflare_account_id" env:"CLOUDFLARE_ACCOUNT_ID"`
	CloudflareTargetKey    string   `yaml:"cloudflare_target_key" env:"CLOUDFLARE_TARGET_KEY"`

	//Search criteria
	Locations       []string `yaml:"locations"`
	FacebookGroups  []string `yaml:"facebook_groups"`
	ExcludeKeywords []string `yaml:"exclude_keywords"`
	//Paths
	CookiesPath string `yaml:"cookies_path"`
	CachePath   string `yaml:"cache_path"`
	DatabaseURL string `yaml:"database_url" env:"DATABASE_URL"`
	SupabaseURL string `env:"SUPABASE_URL"`
	SupabaseKey string `env:"SUPABASE_SERVICE_ROLE_KEY"`
}

func Load() *Config {
	_ = godotenv.Load()

	//Load yaml config
	cfg := &Config{}

	data, err := os.ReadFile("configs/config.yaml")
	if err != nil {
		log.Printf("Warning: Could not read config.yaml: %v", err)
	} else {
		if err := yaml.Unmarshal(data, cfg); err != nil {
			log.Fatalf("Error parsing config.yaml: %v", err)
		}
	}

	//Override with env vars
	if token := os.Getenv("TELEGRAM_BOT_TOKEN"); token != "" {
		cfg.TelegramToken = token
	}

	if dbURL := os.Getenv("DATABASE_URL"); dbURL != "" {
		cfg.DatabaseURL = dbURL
	}

	if vercelURL := os.Getenv("VERCEL_ANALYTICS_URL"); vercelURL != "" {
		cfg.VercelURL = vercelURL
	}
	if vercelTargetKey := os.Getenv("VERCEL_TARGET_KEY"); vercelTargetKey != "" {
		cfg.VercelTargetKey = vercelTargetKey
	}
	if analyticsWindow := os.Getenv("ANALYTICS_METRIC_WINDOW"); analyticsWindow != "" {
		cfg.AnalyticsWindow = analyticsWindow
	}
	if bucketHours := os.Getenv("ANALYTICS_OBSERVATION_BUCKET_HOURS"); bucketHours != "" {
		hours, err := strconv.Atoi(bucketHours)
		if err != nil {
			log.Fatalf("Invalid ANALYTICS_OBSERVATION_BUCKET_HOURS: %v", err)
		}
		cfg.ObservationBucketHours = hours
	}
	if cfAccountID := os.Getenv("CLOUDFLARE_ACCOUNT_ID"); cfAccountID != "" {
		cfg.CloudflareAccountID = cfAccountID
	}
	if cfTargetKey := os.Getenv("CLOUDFLARE_TARGET_KEY"); cfTargetKey != "" {
		cfg.CloudflareTargetKey = cfTargetKey
	}

	if supURL := os.Getenv("SUPABASE_URL"); supURL != "" {
		cfg.SupabaseURL = supURL
	}
	if supKey := os.Getenv("SUPABASE_SERVICE_ROLE_KEY"); supKey != "" {
		cfg.SupabaseKey = supKey
	}

	if chatID := os.Getenv("TELEGRAM_CHAT_ID"); chatID != "" {
		id, err := strconv.ParseInt(chatID, 10, 64)
		if err != nil {
			log.Fatalf("Invalid TELEGRAM_CHAT_ID: %v", err)
		}
		cfg.TelegramChatID = id
	}

	//Set default values if not set
	if cfg.CookiesPath == "" {
		cfg.CookiesPath = "../.cookies"
	}

	if cfg.CachePath == "" {
		cfg.CachePath = "../.cache"
	}
	if cfg.VercelURL == "" {
		cfg.VercelURL = "https://vercel.com/dquang0504s-projects/my-portfolio/analytics?period=24h"
	}
	if cfg.VercelTargetKey == "" {
		cfg.VercelTargetKey = "my-portfolio"
	}
	if cfg.AnalyticsWindow == "" {
		cfg.AnalyticsWindow = "24h"
	}
	if cfg.ObservationBucketHours <= 0 {
		cfg.ObservationBucketHours = 4
	}
	if cfg.CloudflareAccountID == "" {
		cfg.CloudflareAccountID = "05bdf9a77d8976b78faf594736063c5d"
	}
	if cfg.CloudflareTargetKey == "" {
		cfg.CloudflareTargetKey = "workers"
	}

	//Validate required fields
	if cfg.TelegramToken == "" {
		log.Fatal("TELEGRAM_BOT_TOKEN is required")
	}

	if cfg.TelegramChatID == 0 {
		log.Fatal("TELEGRAM_CHAT_ID is required")
	}

	return cfg
}
