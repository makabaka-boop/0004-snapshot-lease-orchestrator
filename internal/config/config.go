package config

import (
	"os"
	"strconv"
	"time"
)

// Config holds runtime configuration derived from environment variables.
type Config struct {
	Addr         string
	DBPath       string
	MinTTL       time.Duration
	MaxTTL       time.Duration
	ReclaimEvery time.Duration
	SnapshotImpl string
	DefaultOwner string

	// Business expansion configuration.
	MaxLeasesPerOwner  int
	DefaultPageSize    int
	MaxPageSize        int
	ExpiryWarningLead  time.Duration
	GracePeriod        time.Duration
	WebhookURL         string
	WebhookTimeout     time.Duration
	OutboxPollInterval time.Duration
	OutboxMaxAttempts  int
}

// Load reads configuration from the environment with sensible defaults.
func Load() Config {
	return Config{
		Addr:         getenv("LISTEN_ADDR", ":8080"),
		DBPath:       getenv("DB_PATH", "snapshot-lease.db"),
		MinTTL:       durationEnv("MIN_TTL", 60*time.Second),
		MaxTTL:       durationEnv("MAX_TTL", 24*time.Hour),
		ReclaimEvery: durationEnv("RECLAIM_EVERY", 10*time.Second),
		SnapshotImpl: getenv("SNAPSHOT_IMPL", "postgres"),
		DefaultOwner: getenv("DEFAULT_OWNER", "pipeline"),

		MaxLeasesPerOwner:  intEnv("MAX_LEASES_PER_OWNER", 100),
		DefaultPageSize:    intEnv("DEFAULT_PAGE_SIZE", 20),
		MaxPageSize:        intEnv("MAX_PAGE_SIZE", 100),
		ExpiryWarningLead:  durationEnv("EXPIRY_WARNING_LEAD", 5*time.Minute),
		GracePeriod:        durationEnv("GRACE_PERIOD", 0),
		WebhookURL:         getenv("WEBHOOK_URL", ""),
		WebhookTimeout:     durationEnv("WEBHOOK_TIMEOUT", 5*time.Second),
		OutboxPollInterval: durationEnv("OUTBOX_POLL_INTERVAL", 5*time.Second),
		OutboxMaxAttempts:  intEnv("OUTBOX_MAX_ATTEMPTS", 8),
	}
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func durationEnv(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return time.Duration(n) * time.Second
		}
	}
	return def
}

func intEnv(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}
