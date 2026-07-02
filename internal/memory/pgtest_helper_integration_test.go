//go:build integration

package memory_test

import (
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/config"
)

// configFromConnString parses a postgres:// URL into a config.DatabaseConfig
// for pg.Open. It mirrors internal/store/pg/client_test.go's helper (which is
// in package pg_test and not importable here).
func configFromConnString(t *testing.T, connStr string) config.DatabaseConfig {
	t.Helper()
	u, err := url.Parse(connStr)
	if err != nil {
		t.Fatalf("parse %q: %v", connStr, err)
	}
	port, _ := strconv.Atoi(u.Port())
	cfg := config.DatabaseConfig{
		Host:              u.Hostname(),
		Port:              port,
		Name:              stringsTrimPrefix(u.Path, "/"),
		User:              "pheromoneai",
		SSLMode:           "disable",
		MaxConns:          5,
		MinConns:          1,
		MaxConnLifetime:   time.Hour,
		MaxConnIdleTime:   30 * time.Minute,
		HealthCheckPeriod: time.Minute,
		StatementTimeout:  30 * time.Second,
	}
	if u.User != nil {
		cfg.User = u.User.Username()
		cfg.Password, _ = u.User.Password()
	}
	return cfg
}

// stringsTrimPrefix is a thin wrapper to avoid importing strings for one call.
func stringsTrimPrefix(s, prefix string) string {
	if len(s) >= len(prefix) && s[:len(prefix)] == prefix {
		return s[len(prefix):]
	}
	return s
}
