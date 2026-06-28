// Package config loads agentmesh's layered configuration and validates it at
// startup.
//
// Configuration is layered (low → high precedence):
//
//	configs/default.yaml → configs/{env}.yaml → AGENTMESH_* env vars → --config
//
// Secrets (DB password, encryption keys, JWT secret, API keys) MUST come from
// env vars or a Secret Manager, never from YAML. Load warns when it detects a
// secret-shaped key in a YAML file.
package config

import "time"

// Component is the binary identity passed to Load. It selects which
// component-specific validation rules apply and is written into logs as the
// `service` field.
type Component string

const (
	ComponentAdmin    Component = "admin"
	ComponentGateway  Component = "gateway"
	ComponentWorker   Component = "worker"
	ComponentCronjobs Component = "cronjobs"
)

// Config is the root configuration structure. Sub-structs gain fields as the
// proposals that own them land (HTTP → bootstrap-http-server, Database/Redis →
// bootstrap-postgres-and-redis, JWT → crypto-jwt).
type Config struct {
	App      AppConfig      `mapstructure:"app"`
	HTTP     HTTPConfig     `mapstructure:"http"`
	Database DatabaseConfig `mapstructure:"database"`
	Redis    RedisConfig    `mapstructure:"redis"`
	Worker   WorkerConfig   `mapstructure:"worker"`
	Logging  LoggingConfig  `mapstructure:"logging"`
	JWT      JWTConfig      `mapstructure:"jwt"`
}

// AppConfig holds process identity.
type AppConfig struct {
	Name      string `mapstructure:"name"`
	Env       string `mapstructure:"env"`       // dev / staging / prod
	Component string `mapstructure:"component"` // admin / gateway / worker / cronjobs
}

// HTTPConfig is populated by bootstrap-http-server; only the port lives here
// now so gateway's component validation can require it.
type HTTPConfig struct {
	Port            int `mapstructure:"port"`
	ReadTimeoutSec  int `mapstructure:"read_timeout_sec"`
	WriteTimeoutSec int `mapstructure:"write_timeout_sec"`
}

// DatabaseConfig configures the PostgreSQL connection pool (pgx/v5). Secrets
// (Password) MUST be injected via env vars, never YAML.
type DatabaseConfig struct {
	Host              string        `mapstructure:"host"`
	Port              int           `mapstructure:"port"`
	Name              string        `mapstructure:"name"`
	User              string        `mapstructure:"user"`
	Password          string        `mapstructure:"password"` // secret: env-only
	SSLMode           string        `mapstructure:"sslmode"`  // disable / require / verify-ca / verify-full
	MaxConns          int32         `mapstructure:"max_conns"`
	MinConns          int32         `mapstructure:"min_conns"`
	MaxConnLifetime   time.Duration `mapstructure:"max_conn_lifetime"`
	MaxConnIdleTime   time.Duration `mapstructure:"max_conn_idle_time"`
	HealthCheckPeriod time.Duration `mapstructure:"health_check_period"`
	StatementTimeout  time.Duration `mapstructure:"statement_timeout"`
}

// RedisConfig configures the Redis client (go-redis/v9). URL carries auth/TLS;
// Password is an optional env-only override for non-URL auth schemes.
type RedisConfig struct {
	URL          string        `mapstructure:"url"`
	Password     string        `mapstructure:"password"` // secret: env-only (optional)
	PoolSize     int           `mapstructure:"pool_size"`
	MinIdleConns int           `mapstructure:"min_idle_conns"`
	DialTimeout  time.Duration `mapstructure:"dial_timeout"`
	ReadTimeout  time.Duration `mapstructure:"read_timeout"`
	WriteTimeout time.Duration `mapstructure:"write_timeout"`
}

// WorkerConfig holds worker-pool sizing; required only when component=worker.
type WorkerConfig struct {
	Concurrency int `mapstructure:"concurrency"`
}

// LoggingConfig drives the slog handler.
type LoggingConfig struct {
	Level  string `mapstructure:"level"`  // debug / info / warn / error
	Format string `mapstructure:"format"` // json / text
	Output string `mapstructure:"output"` // stdout / file:/path
}

// JWTConfig is a placeholder filled by the crypto-and-jwt-utilities proposal.
type JWTConfig struct {
	Secret string `mapstructure:"secret"` // secret: env-only
}
