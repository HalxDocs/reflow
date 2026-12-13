// Package config loads + validates process configuration from the environment.
// Secrets are references; no secret values are logged. Invalid configuration
// fails fast at startup.
package config

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/HalxDocs/reflow/internal/observability"
)

// Config holds process configuration.
type Config struct {
	Env       string `json:"env"`
	LogLevel  string `json:"log_level"`
	LogFormat string `json:"log_format"`

	DatabaseURL string `json:"-"` // secret-containing DSN; never log

	TemporalHostPort  string `json:"temporal_host_port"`
	TemporalNamespace string `json:"temporal_namespace"`
	TemporalTaskQueue string `json:"temporal_task_queue"`

	APIAddr  string `json:"api_addr"`
	APIToken string `json:"-"` // secret

	ProjectID    string `json:"project_id"`
	ProjectName  string `json:"project_name"`
	DefaultActor string `json:"default_actor"`

	AutoMigrate bool `json:"auto_migrate"`

	// WorkerMaxConcurrentActivities bounds concurrent activity executions
	// in the worker process (Temporal MaxConcurrentActivityExecutionSize).
	WorkerMaxConcurrentActivities int `json:"worker_max_concurrent_activities"`

	// MetricsAddr is the worker's Prometheus scrape listen address
	// (e.g. ":9090"). Empty disables the worker metrics endpoint.
	MetricsAddr string `json:"metrics_addr"`

	SecretFileRoots []string `json:"secret_file_roots"`
}

// Load reads environment variables. Prefix REFLOW_ where noted.
func Load() Config {
	return Config{
		Env:       envOr("REFLOW_ENV", "development"),
		LogLevel:  envOr("REFLOW_LOG_LEVEL", "info"),
		LogFormat: envOr("REFLOW_LOG_FORMAT", "json"),

		DatabaseURL: firstEnv("REFLOW_DATABASE_URL", "DATABASE_URL"),

		TemporalHostPort:  envOr("REFLOW_TEMPORAL_HOST_PORT", envOr("TEMPORAL_HOST_PORT", "localhost:7233")),
		TemporalNamespace: envOr("REFLOW_TEMPORAL_NAMESPACE", envOr("TEMPORAL_NAMESPACE", "default")),
		TemporalTaskQueue: envOr("REFLOW_TEMPORAL_TASK_QUEUE", "reflow"),

		APIAddr:  envOr("REFLOW_API_ADDR", ":8080"),
		APIToken: os.Getenv("REFLOW_API_TOKEN"),

		ProjectID:    envOr("REFLOW_PROJECT_ID", "default"),
		ProjectName:  envOr("REFLOW_PROJECT_NAME", "Default"),
		DefaultActor: envOr("REFLOW_ACTOR", "local-dev"),

		AutoMigrate: boolEnv("REFLOW_AUTO_MIGRATE", true),

		WorkerMaxConcurrentActivities: intEnv("REFLOW_WORKER_MAX_CONCURRENT_ACTIVITIES", 10),

		MetricsAddr: envOr("REFLOW_METRICS_ADDR", ":9090"),

		SecretFileRoots: splitList(os.Getenv("REFLOW_SECRET_FILE_ROOTS")),
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}

func intEnv(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func boolEnv(key string, def bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

func splitList(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Validate checks required settings.
func (c Config) Validate() error {
	var errs []string
	if c.DatabaseURL == "" {
		errs = append(errs, "DATABASE_URL (or REFLOW_DATABASE_URL) is required")
	}
	if c.ProjectID == "" {
		errs = append(errs, "REFLOW_PROJECT_ID must not be empty")
	}
	// 0 means unset (zero-value Config literals); Load supplies the default
	// and the worker applies it defensively. Negative or huge values are
	// configuration errors.
	if c.WorkerMaxConcurrentActivities < 0 || c.WorkerMaxConcurrentActivities > 1000 {
		errs = append(errs, "REFLOW_WORKER_MAX_CONCURRENT_ACTIVITIES must be between 0 (unset) and 1000")
	}
	if c.MetricsAddr != "" {
		if _, _, err := net.SplitHostPort(c.MetricsAddr); err != nil {
			errs = append(errs, fmt.Sprintf("REFLOW_METRICS_ADDR %q is not host:port: %v", c.MetricsAddr, err))
		}
	}
	if c.Env == "production" {
		if c.APIToken == "" {
			errs = append(errs, "REFLOW_API_TOKEN is required in production")
		}
		if !strings.Contains(c.DatabaseURL, "sslmode=") || strings.Contains(c.DatabaseURL, "sslmode=disable") {
			errs = append(errs, "production DATABASE_URL must not disable TLS (sslmode=disable); use sslmode=require/verify-full")
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("invalid configuration: %s", strings.Join(errs, "; "))
	}
	return nil
}

// SafeSummary returns loggable non-secret configuration.
func (c Config) SafeSummary() map[string]any {
	return observability.Scrub(map[string]any{
		"env":                              c.Env,
		"log_level":                        c.LogLevel,
		"temporal_host_port":               c.TemporalHostPort,
		"temporal_namespace":               c.TemporalNamespace,
		"temporal_task_queue":              c.TemporalTaskQueue,
		"api_addr":                         c.APIAddr,
		"project_id":                       c.ProjectID,
		"auto_migrate":                     c.AutoMigrate,
		"worker_max_concurrent_activities": c.WorkerMaxConcurrentActivities,
		"metrics_addr":                     c.MetricsAddr,
		"database_configured":              c.DatabaseURL != "",
		"api_token_configured":             c.APIToken != "",
	})
}
