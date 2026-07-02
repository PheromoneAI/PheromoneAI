package config

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/afero"
	"github.com/spf13/viper"
)

// EnvVarPrefix is the env-var namespace Load binds over the merged YAML.
const EnvVarPrefix = "PHEROMONEAI"

// EnvEnvVar selects the environment overlay (configs/{value}.yaml).
const EnvEnvVar = "PHEROMONEAI_ENV"

// defaultConfigDir is the base directory searched for configs/default.yaml and
// configs/{env}.yaml when --config is not given.
const defaultConfigDir = "configs"

// envBoundKeys are the config keys eligible for PHEROMONEAI_* env-var override.
// Each maps to an env var named PHEROMONEAI_<UPPER_WITH_UNDERSCORES> via the
// prefix + replacer configured on the viper instance. Listing them explicitly
// lets env vars override keys even when the YAML base omits the section.
var envBoundKeys = []string{
	"app.name",
	"app.env",
	"app.component",
	"http.admin.addr",
	"http.admin.read_timeout",
	"http.admin.write_timeout",
	"http.admin.idle_timeout",
	"http.admin.shutdown_timeout",
	"http.admin.max_header_bytes",
	"http.admin.max_body_bytes",
	"http.gateway.addr",
	"http.gateway.read_timeout",
	"http.gateway.write_timeout",
	"http.gateway.idle_timeout",
	"http.gateway.shutdown_timeout",
	"http.gateway.max_header_bytes",
	"http.gateway.max_body_bytes",
	"database.host",
	"database.port",
	"database.name",
	"database.user",
	"database.password",
	"database.sslmode",
	"database.max_conns",
	"database.min_conns",
	"database.max_conn_lifetime",
	"database.max_conn_idle_time",
	"database.health_check_period",
	"database.statement_timeout",
	"redis.url",
	"redis.password",
	"redis.pool_size",
	"redis.min_idle_conns",
	"redis.dial_timeout",
	"redis.read_timeout",
	"redis.write_timeout",
	"worker.concurrency",
	"worker.probe_addr",
	"worker.heartbeat_interval_seconds",
	"worker.shutdown_timeout_seconds",
	"worker.fetch_idle_sleep_ms",
	"worker.callback_base_url",
	"logging.level",
	"logging.format",
	"logging.output",
	"crypto.encryption_key",
	"jwt.secret",
	"jwt.issuer",
	"jwt.audience",
	"jwt.access_ttl",
	"auth.oidc.provider",
	"auth.oidc.client_id",
	"auth.oidc.client_secret",
	"auth.oidc.redirect_url",
	"auth.post_login_redirect_url",
	"auth.bootstrap_admin_github_subject",
	"object_store.endpoint",
	"object_store.access_key",
	"object_store.secret_key",
	"object_store.bucket",
	"object_store.uploads_bucket",
	"object_store.region",
	"object_store.use_ssl",
	"object_store.auto_create",
	"stream_bridge.backend",
	"stream_bridge.reconnect.max_attempts",
	"stream_bridge.reconnect.base_delay_ms",
	"stream_bridge.reconnect.max_delay_ms",
	"stream_bridge.batch.window_ms",
	"stream_bridge.batch.max_buffer",
	"stream_bridge.stream.maxlen",
	"stream_bridge.stream.ttl_seconds",
	"gateway.sse.heartbeat_interval_seconds",
	"gateway.sse.wait_timeout_seconds",
	"memory.enabled",
	"memory.debounce_seconds",
	"memory.context_ttl",
	"memory.max_facts",
	"memory.retrieval.embedding_provider",
	"memory.retrieval.embedding_model",
	"memory.retrieval.embedding_dimensions",
	"memory.retrieval.embedding_api_key",
	"memory.retrieval.embedding_base_url",
	"memory.retrieval.top_k",
	"memory.retrieval.rrf_k",
	"metrics.pushgateway_url",
	"cronjobs.worker_heartbeat_timeout_seconds",
	"cronjobs.agent_purge_after_days",
	"cronjobs.team_purge_after_days",
	"cronjobs.memory_max_per_user_agent",
	"cronjobs.memory_age_days",
	"cronjobs.memory_min_confidence",
	"cronjobs.memory_vector_dedup_threshold",
	"cronjobs.share_link_purge_after_days",
	"cronjobs.a2a_session_gc_after_days",
	"cronjobs.batch_size",
	"cronjobs.pushgateway_url",
}

// ErrSecretMissing signals that a secret field required by the active component
// was not provided via env vars. Callers may branch on this to emit a
// `secret_missing`-tagged error.
var ErrSecretMissing = errors.New("secret_missing")

// Load reads layered configuration for the given component.
//
// Precedence (low → high): configs/default.yaml → configs/{PHEROMONEAI_ENV}.yaml
// → PHEROMONEAI_* env vars → the file at configPath (when set).
//
// When configPath is empty, the on-disk configs/ directory is used. When set,
// configPath replaces the YAML base entirely (env vars still overlay on top).
//
// fsys may be nil to use the real filesystem; tests pass an afero.MemMapFs.
func Load(component Component, configPath string, fsys afero.Fs) (*Config, error) {
	if fsys == nil {
		fsys = afero.NewOsFs()
	}

	v := viper.NewWithOptions(viper.KeyDelimiter("."))
	v.SetEnvPrefix(EnvVarPrefix)
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	// Sensible in-memory defaults so a bare default.yaml can stay minimal.
	setDefaults(v)

	// The env overlay is driven ONLY by the PHEROMONEAI_ENV env var. We must not
	// fall back to app.env's default ("dev") here, or every bare startup would
	// look for a configs/dev.yaml that need not exist.
	env := os.Getenv(EnvEnvVar)

	// We read YAML files ourselves (via afero) and feed viper through
	// ReadConfig/MergeConfig. This makes path handling uniform across the real
	// filesystem and an in-memory test fs, and avoids viper's CWD-based
	// AddConfigPath discovery.
	yamlFiles, err := resolveYAMLFiles(fsys, configPath, env)
	if err != nil {
		return nil, err
	}
	for i, path := range yamlFiles {
		raw, rerr := afero.ReadFile(fsys, path)
		if rerr != nil {
			return nil, fmt.Errorf("read config %q: %w", path, rerr)
		}
		v.SetConfigType("yaml")
		if i == 0 {
			if err := v.ReadConfig(bytes.NewReader(raw)); err != nil {
				return nil, fmt.Errorf("parse config %q: %w", path, err)
			}
		} else {
			if err := v.MergeConfig(bytes.NewReader(raw)); err != nil {
				return nil, fmt.Errorf("merge config %q: %w", path, err)
			}
		}
	}

	warnSecretsInYAML(yamlFiles, fsys)

	// Bind a fixed set of config keys to env vars so PHEROMONEAI_DATABASE_HOST
	// overrides database.host even when the YAML base omits the database
	// section. Viper's AutomaticEnv alone only resolves keys that already exist
	// in the merged config, so we enumerate the overridable keys explicitly.
	for _, key := range envBoundKeys {
		_ = v.BindEnv(key)
	}

	cfg := &Config{}
	if err := v.Unmarshal(cfg, func(dc *mapstructure.DecoderConfig) {
		// StringToTimeDurationHookFunc lets YAML/env supply durations as "30s",
		// "1h" etc. Without it mapstructure cannot convert string → time.Duration
		// and the pool-tuning fields would fail to decode.
		dc.DecodeHook = mapstructure.ComposeDecodeHookFunc(
			mapstructure.StringToTimeDurationHookFunc(),
			dc.DecodeHook,
		)
	}); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}
	if cfg.App.Component == "" {
		cfg.App.Component = string(component)
	}
	if cfg.App.Env == "" {
		cfg.App.Env = env
	}
	return cfg, nil
}

// resolveYAMLFiles returns the ordered list of YAML files to load. With
// configPath set, only that file is used. Otherwise default.yaml plus an
// optional {env}.yaml overlay. A missing requested file is an error whose
// message names the expected path.
func resolveYAMLFiles(fsys afero.Fs, configPath, env string) ([]string, error) {
	if configPath != "" {
		exists, err := afero.Exists(fsys, configPath)
		if err != nil {
			return nil, fmt.Errorf("stat --config %q: %w", configPath, err)
		}
		if !exists {
			return nil, fmt.Errorf("config file not found: %s", configPath)
		}
		return []string{configPath}, nil
	}

	defaultPath := filepath.Join(defaultConfigDir, "default.yaml")
	exists, err := afero.Exists(fsys, defaultPath)
	if err != nil {
		return nil, fmt.Errorf("stat default config %q: %w", defaultPath, err)
	}
	if !exists {
		return nil, fmt.Errorf("default config not found: %s", defaultPath)
	}
	files := []string{defaultPath}

	if env != "" {
		overlay := filepath.Join(defaultConfigDir, env+".yaml")
		exists, err := afero.Exists(fsys, overlay)
		if err != nil {
			return nil, fmt.Errorf("stat env config %q: %w", overlay, err)
		}
		if !exists {
			return nil, fmt.Errorf("env config not found: %s", overlay)
		}
		files = append(files, overlay)
	}
	return files, nil
}

// warnSecretsInYAML scans the raw YAML files for secret-shaped keys and warns.
// It does not block startup (legacy compatibility) but leaves a traceable line.
// The warning goes to stderr because Load runs before the logger exists.
func warnSecretsInYAML(files []string, fsys afero.Fs) {
	for _, path := range files {
		raw, err := afero.ReadFile(fsys, path)
		if err != nil {
			continue
		}
		for key := range flattenYAMLY(raw, path) {
			if isSecretKey(key) {
				logf("WARN: 检测到 YAML 中含敏感字段 %q，请改用 env vars 注入", key)
			}
		}
	}
}

// flattenYAMLY parses raw YAML into a flat dotted-key map using a throwaway
// viper instance (no env, no defaults) so only YAML-sourced keys are inspected.
func flattenYAMLY(raw []byte, label string) map[string]any {
	sub := viper.New()
	sub.SetConfigType("yaml")
	if err := sub.ReadConfig(bytes.NewReader(raw)); err != nil {
		return map[string]any{}
	}
	_ = label
	return flatten(sub.AllSettings(), "")
}

func flatten(m map[string]any, prefix string) map[string]any {
	out := map[string]any{}
	for k, val := range m {
		key := k
		if prefix != "" {
			key = prefix + "." + k
		}
		if nested, ok := val.(map[string]any); ok {
			maps.Copy(out, flatten(nested, key))
		} else {
			out[key] = val
		}
	}
	return out
}

// isSecretKey reports whether a dotted config key names a secret field.
// Matching is case-insensitive substring against the secret keywords.
func isSecretKey(key string) bool {
	lower := strings.ToLower(key)
	for _, kw := range secretKeywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// secretKeywords mirrors internal/logging's redaction set so YAML scanning and
// log redaction agree on what counts as sensitive.
var secretKeywords = []string{
	"password",
	"secret",
	"api_key",
	"apikey",
	"token",
	"access_key",
	"refresh_token",
}

// logf writes a pre-logger message to stderr. Once logging.Init has run, the
// process uses slog; this is only for the window before that.
func logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
}

func setDefaults(v *viper.Viper) {
	// app.name is intentionally NOT defaulted: it is a required field and
	// Validate must surface its absence. app.env gets a "dev" fallback so a
	// bare config still names an environment.
	v.SetDefault("app.env", "dev")
	v.SetDefault("logging.level", "info")
	v.SetDefault("logging.format", "json")
	v.SetDefault("logging.output", "stdout")

	// HTTP instance defaults (see design.md "HTTP server 超时设置"). Admin and
	// gateway share the same timeout profile; only Addr differs. The defaults
	// are applied per-instance so a bare default.yaml can stay minimal and each
	// binary still gets safe timeouts even when its section is omitted.
	setHTTPInstanceDefaults(v, "http.admin", ":8080")
	setHTTPInstanceDefaults(v, "http.gateway", ":8081")

	// Worker probe server (net/http mux, no Gin). Default :8090 per the
	// architecture's port allocation table. The pool/heartbeat/shutdown tuning
	// matches the worker-eino spec (add-worker-with-eino).
	v.SetDefault("worker.probe_addr", ":8090")
	v.SetDefault("worker.heartbeat_interval_seconds", 5)
	v.SetDefault("worker.shutdown_timeout_seconds", 30)
	v.SetDefault("worker.fetch_idle_sleep_ms", 200)

	// PostgreSQL pool defaults (see design.md "连接池默认值"). MaxConns=25 fits
	// ~4 replicas against a 100-connection PG instance; StatementTimeout=30s
	// keeps accidental long queries from dragging the DB.
	v.SetDefault("database.port", 5432)
	v.SetDefault("database.sslmode", "prefer")
	v.SetDefault("database.max_conns", 25)
	v.SetDefault("database.min_conns", 2)
	v.SetDefault("database.max_conn_lifetime", time.Hour)
	v.SetDefault("database.max_conn_idle_time", 30*time.Minute)
	v.SetDefault("database.health_check_period", time.Minute)
	v.SetDefault("database.statement_timeout", 30*time.Second)

	// Redis pool defaults. pool_size=0 means "derive from CPU count at Open
	// time" (go-redis default is 10*GOMAXPROCS); the other knobs match the
	// spec's defaults.
	v.SetDefault("redis.pool_size", 0)
	v.SetDefault("redis.min_idle_conns", 2)
	v.SetDefault("redis.dial_timeout", 5*time.Second)
	v.SetDefault("redis.read_timeout", 3*time.Second)
	v.SetDefault("redis.write_timeout", 3*time.Second)

	// JWT signing defaults (see design.md "JWT 算法：HS256"). Secret and the
	// encryption key are NOT defaulted: they must be injected via env vars and
	// Validate rejects an empty/weak value. Issuer/Audience/AccessTTL have safe
	// defaults so a deployment only needs to set the two secrets.
	v.SetDefault("jwt.issuer", "pheromoneai")
	v.SetDefault("jwt.audience", "pheromoneai-web")
	v.SetDefault("jwt.access_ttl", 24*time.Hour)

	// Auth (GitHub OIDC) defaults. ClientID/ClientSecret/RedirectURL are NOT
	// defaulted: they come from env vars (admin-only) and Validate enforces
	// presence for component=admin. State cookie + post-login redirect have
	// safe defaults; BootstrapAdminSubject is optional (only the deployer sets it).
	v.SetDefault("auth.oidc.provider", "github")
	v.SetDefault("auth.oidc.scopes", []string{"read:user", "user:email"})
	v.SetDefault("auth.state_cookie_name", "_oidc_state")
	v.SetDefault("auth.state_ttl", 5*time.Minute)
	v.SetDefault("auth.post_login_redirect_url", "/auth/success")

	// Object store (S3/MinIO) for Skill storage. Endpoint/AccessKey/SecretKey are
	// NOT defaulted: they are env-injected and Validate enforces presence for
	// admin/worker (the two components that touch Skill content). Bucket/
	// UploadsBucket/Region/UseSSL/AutoCreate have safe defaults so a deployment
	// only sets the three connection secrets. UploadsBucket defaults to an
	// isolated bucket (pheromoneai-uploads) for avatar uploads. AutoCreate defaults
	// false (production-safe); dev overlays set it true.
	v.SetDefault("object_store.bucket", "pheromoneai-skills")
	v.SetDefault("object_store.uploads_bucket", "pheromoneai-uploads")
	v.SetDefault("object_store.region", "us-east-1")
	v.SetDefault("object_store.use_ssl", false)
	v.SetDefault("object_store.auto_create", false)

	// StreamBridge (Worker→Redis→Gateway event pipe). Defaults match the spec;
	// backend defaults to "redis" (production). "memory" is single-process dev
	// only and warns when loaded in a cluster (K8s env detected at startup).
	v.SetDefault("stream_bridge.backend", "redis")
	v.SetDefault("stream_bridge.reconnect.max_attempts", 10)
	v.SetDefault("stream_bridge.reconnect.base_delay_ms", 500)
	v.SetDefault("stream_bridge.reconnect.max_delay_ms", 8000)
	v.SetDefault("stream_bridge.batch.window_ms", 20)
	v.SetDefault("stream_bridge.batch.max_buffer", 1000)
	v.SetDefault("stream_bridge.stream.maxlen", 5000)
	v.SetDefault("stream_bridge.stream.ttl_seconds", 3600)

	// Gateway SSE forwarding (add-gateway-sse-and-sandbox). Heartbeat 15s keeps
	// nginx's 60s proxy_read_timeout at bay; wait_timeout 300s is the wait
	// endpoint ceiling. Both are integer seconds here; cmd/gateway converts.
	v.SetDefault("gateway.sse.heartbeat_interval_seconds", 15)
	v.SetDefault("gateway.sse.wait_timeout_seconds", 300)

	// Gateway rate-limit / quota (add-rate-limit-quota). Enabled defaults true
	// so the QuotaMiddleware mounts; agents without an agent_quotas row are
	// unlimited (the middleware short-circuits). Token pre-allocation estimates
	// follow design §"Token 预占算法" (flat 1000, clamp 500-10000). The quota
	// cache TTL is 30s (design §"跨 Gateway 实例的缓存失效"). The callback IP
	// limit is the spec's 60 req/min/IP default.
	v.SetDefault("gateway.ratelimit.enabled", true)
	v.SetDefault("gateway.ratelimit.default_input_token_estimate", 1000)
	v.SetDefault("gateway.ratelimit.min_estimate", 500)
	v.SetDefault("gateway.ratelimit.max_estimate", 10000)
	v.SetDefault("gateway.ratelimit.quota_cache_ttl_seconds", 30)
	v.SetDefault("gateway.ratelimit.callback_ip_rpm_limit", 60)

	// Metrics (add-monitoring-and-helm). pushgateway_url is the address cronjobs
	// push their once-on-exit metrics to. Default empty so a dev cronjob does not
	// try to reach a non-existent Pushgateway (push is a no-op when empty); the
	// Helm chart sets http://pushgateway:9091 in the ConfigMap for K8s deployments.
	v.SetDefault("metrics.pushgateway_url", "")

	// Eval subsystem (add-eval-system). parallel_test_cases_default=1 = serial
	// (deterministic, easy to reason about); share_default_ttl_days=30 matches
	// the spec's default share link TTL; comparison_cache_ttl_minutes=10 bounds
	// the comparison cache. judge_model_id is NOT defaulted: empty → v0.1 noop
	// judge (auto-pass). mock_mcp_servers is NOT defaulted (empty list). Full
	// validation lands with task 12.
	v.SetDefault("eval.parallel_test_cases_default", 1)
	v.SetDefault("eval.share_default_ttl_days", 30)
	v.SetDefault("eval.comparison_cache_ttl_minutes", 10)

	// Memory system (add-memory-system), worker-only. Defaults match the spec:
	// 30s debounce, 300s context TTL (10x debounce headroom), 30s±10s poll,
	// 1536-dim OpenAI text-embedding-3-small (schema-locked VECTOR(1536)).
	// EmbeddingAPIKey is NOT defaulted — it is env-injected.
	v.SetDefault("memory.enabled", true)
	v.SetDefault("memory.debounce_seconds", 30)
	v.SetDefault("memory.poll_interval_base", 30.0)
	v.SetDefault("memory.poll_interval_jitter", 10.0)
	v.SetDefault("memory.context_ttl", 300)
	v.SetDefault("memory.max_facts", 100)
	v.SetDefault("memory.injection_enabled", true)
	v.SetDefault("memory.max_injection_tokens", 2000)
	v.SetDefault("memory.retrieval.backend", "vector")
	v.SetDefault("memory.retrieval.top_k", 10)
	v.SetDefault("memory.retrieval.embedding_provider", "openai")
	v.SetDefault("memory.retrieval.embedding_model", "text-embedding-3-small")
	v.SetDefault("memory.retrieval.embedding_dimensions", 1536)
	v.SetDefault("memory.retrieval.rrf_k", 60)
	v.SetDefault("memory.fact_retention.max_per_user_agent", 100)
	v.SetDefault("memory.fact_retention.days", 90)

	// Cronjobs binary (add-cronjobs-and-cleanup). Defaults match the spec/tasks:
	// 30s heartbeat reaper threshold, 30-day soft-delete retention for agent/
	// team purge, 100 facts per (uid,agent_id) with 90-day age + 0.7 confidence
	// floor, 0.95 vector dedup similarity, 7-day post-expiry share-link grace,
	// 30-day a2a session GC, 1000-row batches. PushgatewayURL is NOT defaulted
	// (empty = skip the post-run metric push; production sets it via env).
	v.SetDefault("cronjobs.worker_heartbeat_timeout_seconds", 30)
	v.SetDefault("cronjobs.agent_purge_after_days", 30)
	v.SetDefault("cronjobs.team_purge_after_days", 30)
	v.SetDefault("cronjobs.memory_max_per_user_agent", 100)
	v.SetDefault("cronjobs.memory_age_days", 90)
	v.SetDefault("cronjobs.memory_min_confidence", 0.7)
	v.SetDefault("cronjobs.memory_vector_dedup_threshold", 0.95)
	v.SetDefault("cronjobs.share_link_purge_after_days", 7)
	v.SetDefault("cronjobs.a2a_session_gc_after_days", 30)
	v.SetDefault("cronjobs.batch_size", 1000)
}

// setHTTPInstanceDefaults applies the shared timeout/size defaults to one HTTP
// instance section. AllowedOrigins is intentionally NOT defaulted here: the
// per-env YAML overlays (development/production) supply it, and production's
// "*" ban is enforced by Validate rather than by a default.
func setHTTPInstanceDefaults(v *viper.Viper, prefix, addr string) {
	v.SetDefault(prefix+".addr", addr)
	v.SetDefault(prefix+".read_timeout", 30*time.Second)
	v.SetDefault(prefix+".write_timeout", 30*time.Second)
	v.SetDefault(prefix+".idle_timeout", 120*time.Second)
	v.SetDefault(prefix+".shutdown_timeout", 30*time.Second)
	v.SetDefault(prefix+".max_header_bytes", 1<<20)       // 1MB
	v.SetDefault(prefix+".max_body_bytes", int64(10<<20)) // 10MB
	v.SetDefault(prefix+".trusted_proxies", []string{"127.0.0.1"})
	v.SetDefault(prefix+".cors.allowed_methods", []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"})
	v.SetDefault(prefix+".cors.allowed_headers", []string{"Authorization", "Content-Type", "X-Request-Id", "traceparent"})
	v.SetDefault(prefix+".cors.expose_headers", []string{"X-Request-Id"})
	v.SetDefault(prefix+".cors.max_age", 600)
}

// Validate checks required fields and component-specific requirements. A
// missing required field yields a non-nil error whose message names the field
// path; callers should exit with code 2.
func Validate(cfg *Config, component Component) error {
	if missing := missingRequiredFields(cfg); len(missing) > 0 {
		return fmt.Errorf("missing required config fields: %s", strings.Join(missing, ", "))
	}

	if err := validateDatabase(cfg); err != nil {
		return err
	}
	if err := validateRedis(cfg); err != nil {
		return err
	}
	if err := validateCORS(cfg); err != nil {
		return err
	}
	if err := validateCrypto(cfg); err != nil {
		return err
	}
	if err := validateAuth(cfg, component); err != nil {
		return err
	}
	if err := validateStreamBridge(cfg); err != nil {
		return err
	}
	if err := validateGateway(cfg); err != nil {
		return err
	}
	if err := validateMemory(cfg, component); err != nil {
		return err
	}
	if err := validateCronjobs(cfg, component); err != nil {
		return err
	}

	return validateComponent(cfg, component)
}

// missingRequiredFields returns the dotted paths of required fields that are
// empty. Database and Redis are required by every component (admin/gateway/
// worker all read+write PG; cronjobs runs cleanup against PG/Redis). See
// ARCHITECTURE.md §5 startup dependency table.
func missingRequiredFields(cfg *Config) []string {
	var missing []string
	if cfg.App.Name == "" {
		missing = append(missing, "app.name")
	}
	if cfg.App.Env == "" {
		missing = append(missing, "app.env")
	}
	if cfg.Logging.Level == "" {
		missing = append(missing, "logging.level")
	}
	if cfg.Logging.Format == "" {
		missing = append(missing, "logging.format")
	}
	if cfg.Database.Host == "" {
		missing = append(missing, "database.host")
	}
	if cfg.Database.Name == "" {
		missing = append(missing, "database.name")
	}
	if cfg.Database.User == "" {
		missing = append(missing, "database.user")
	}
	if cfg.Redis.URL == "" {
		missing = append(missing, "redis.url")
	}
	return missing
}

// validateComponent applies the per-binary rules that depend on which process
// is starting.
func validateComponent(cfg *Config, component Component) error {
	switch component {
	case ComponentWorker:
		if cfg.Worker.Concurrency <= 0 {
			return errors.New("worker.concurrency must be > 0 for component=worker")
		}
		if cfg.Worker.ProbeAddr == "" {
			return errors.New("worker.probe_addr must be set for component=worker")
		}
		// Worker encrypts/decrypts agent SK and model keys but never signs JWTs
		// (it is not in the JWT domain). See ARCHITECTURE.md §5.
		if err := requireCryptoSecrets(cfg, requireEncryptionOnly); err != nil {
			return err
		}
		// Worker runs LoadCapabilities, which fetches SKILL.md from the object
		// store, so it needs a configured store too.
		if err := requireObjectStore(cfg); err != nil {
			return err
		}
		if err := validateEval(cfg); err != nil {
			return err
		}
	case ComponentAdmin:
		if cfg.HTTP.Admin.Addr == "" {
			return errors.New("http.admin.addr must be set for component=admin")
		}
		// admin signs JWTs (OIDC login) AND encrypts business secrets. OIDC
		// presence is enforced by validateAuth (admin is the only OIDC consumer).
		if err := requireCryptoSecrets(cfg, requireJWT|requireEncryption); err != nil {
			return err
		}
		// admin uploads SKILL.md to the object store (Skill CRUD), so it needs a
		// configured store.
		if err := requireObjectStore(cfg); err != nil {
			return err
		}
	case ComponentGateway:
		if cfg.HTTP.Gateway.Addr == "" {
			return errors.New("http.gateway.addr must be set for component=gateway")
		}
		// gateway verifies JWTs/Service Tokens (shared secret) AND encrypts.
		if err := requireCryptoSecrets(cfg, requireJWT|requireEncryption); err != nil {
			return err
		}
	case ComponentCronjobs:
		// cronjobs has no HTTP port and no worker pool; nothing extra yet.
	default:
		return fmt.Errorf("unknown component %q", component)
	}
	return nil
}

// cryptoRequirement is a bitmask of which crypto secrets a component needs.
type cryptoRequirement uint8

const (
	requireEncryption cryptoRequirement = 1 << iota
	requireJWT
	requireEncryptionOnly = requireEncryption
)

// requireCryptoSecrets enforces that the component's required secrets are
// present. A missing required secret yields an error wrapping ErrSecretMissing
// so callers can surface a stable `secret_missing` code. Format strength is
// checked separately by validateCrypto (which runs for any provided value).
func requireCryptoSecrets(cfg *Config, req cryptoRequirement) error {
	if req&requireEncryption != 0 && cfg.Crypto.EncryptionKey == "" {
		return fmt.Errorf("%w: crypto.encryption_key required for this component", ErrSecretMissing)
	}
	if req&requireJWT != 0 && cfg.JWT.Secret == "" {
		return fmt.Errorf("%w: jwt.secret required for this component", ErrSecretMissing)
	}
	return nil
}

// requireObjectStore enforces that the object store connection secrets are
// present. admin (Skill upload + avatar upload) and worker (LoadCapabilities
// fetch) both need it; gateway/cronjobs do not. A missing field yields an error
// wrapping ErrSecretMissing so callers can surface a stable `secret_missing`
// code. uploads_bucket is required alongside bucket because admin uploads
// avatars into it.
func requireObjectStore(cfg *Config) error {
	var missing []string
	if cfg.ObjectStore.Endpoint == "" {
		missing = append(missing, "object_store.endpoint")
	}
	if cfg.ObjectStore.AccessKey == "" {
		missing = append(missing, "object_store.access_key")
	}
	if cfg.ObjectStore.SecretKey == "" {
		missing = append(missing, "object_store.secret_key")
	}
	if cfg.ObjectStore.Bucket == "" {
		missing = append(missing, "object_store.bucket")
	}
	if cfg.ObjectStore.UploadsBucket == "" {
		missing = append(missing, "object_store.uploads_bucket")
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: %s required for this component", ErrSecretMissing, strings.Join(missing, ", "))
	}
	return nil
}

// ErrWeakCryptoSecret signals that a crypto secret was provided but fails the
// strength rules (wrong key length, too-short JWT secret, or a known placeholder
// in production). Tagged so callers can surface a stable error code.
var ErrWeakCryptoSecret = errors.New("weak_crypto_secret")

// ErrWeakJWTSecret is returned when the JWT secret is shorter than 32 chars.
var ErrWeakJWTSecret = errors.New("weak_jwt_secret")

// ErrBadEncryptionKey is returned when the encryption key does not base64-decode
// to exactly 32 bytes.
var ErrBadEncryptionKey = errors.New("bad_encryption_key")

// placeholderSecrets are insecure defaults that must never reach production.
// They are tolerated in dev/staging for local convenience but rejected when
// app.env is production-like. The long form clears the 32-char minimum so the
// placeholder rule is exercised independently of the length rule.
var placeholderSecrets = map[string]struct{}{
	"change-me-in-production":            {},
	"change-me":                          {},
	"secret":                             {},
	"changeme":                           {},
	"change-me-in-production-0123456789": {},
}

// validateCrypto checks the FORMAT of any provided crypto secret, regardless of
// component. Empty values are allowed here (presence is enforced per-component
// by requireCryptoSecrets); this only rejects a value that was set but is too
// weak or malformed. Production additionally bans placeholder secrets.
func validateCrypto(cfg *Config) error {
	if cfg.JWT.Secret != "" {
		if len(cfg.JWT.Secret) < jwtSecretMinLen {
			return fmt.Errorf("%w: jwt.secret must be >= %d chars", ErrWeakJWTSecret, jwtSecretMinLen)
		}
		if isProduction(cfg) {
			if _, bad := placeholderSecrets[strings.ToLower(cfg.JWT.Secret)]; bad {
				return fmt.Errorf("%w: jwt.secret is a known placeholder, forbidden when app.env=production", ErrWeakCryptoSecret)
			}
		}
	}
	if cfg.Crypto.EncryptionKey != "" {
		raw, err := base64.StdEncoding.DecodeString(cfg.Crypto.EncryptionKey)
		if err != nil {
			return fmt.Errorf("%w: crypto.encryption_key is not valid base64", ErrBadEncryptionKey)
		}
		if len(raw) != aesKeyLen {
			return fmt.Errorf("%w: crypto.encryption_key must decode to %d bytes, got %d", ErrBadEncryptionKey, aesKeyLen, len(raw))
		}
		if isProduction(cfg) {
			decoded := strings.ToLower(strings.TrimSpace(cfg.Crypto.EncryptionKey))
			if _, bad := placeholderSecrets[decoded]; bad {
				return fmt.Errorf("%w: crypto.encryption_key is a known placeholder, forbidden when app.env=production", ErrWeakCryptoSecret)
			}
		}
	}
	return nil
}

const (
	jwtSecretMinLen = 32
	aesKeyLen       = 32 // AES-256 key length in bytes
)

// ErrOIDCNotConfigured signals that admin started without GitHub OIDC config.
var ErrOIDCNotConfigured = errors.New("oidc_not_configured")

// requireOIDC enforces that admin has the GitHub OAuth2 client parameters. Only
// admin consumes OIDC (it is the login entry point); other components skip this.
func requireOIDC(cfg *Config) error {
	missing := []string{}
	if cfg.Auth.OIDC.ClientID == "" {
		missing = append(missing, "auth.oidc.client_id")
	}
	if cfg.Auth.OIDC.ClientSecret == "" {
		missing = append(missing, "auth.oidc.client_secret")
	}
	if cfg.Auth.OIDC.RedirectURL == "" {
		missing = append(missing, "auth.oidc.redirect_url")
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: missing %s for component=admin", ErrOIDCNotConfigured, strings.Join(missing, ", "))
	}
	return nil
}

// validateAuth checks OIDC config coherence for any component that provides it.
// Presence is enforced per-component by requireOIDC (admin only); here we only
// reject a half-configured OIDC block (client_id set but secret/redirect empty)
// on non-admin components so a typo fails fast. Admin skips this check so that
// a missing field surfaces as ErrOIDCNotConfigured (via requireOIDC) rather than
// a generic coherence error.
func validateAuth(cfg *Config, component Component) error {
	if component == ComponentAdmin {
		return requireOIDC(cfg)
	}
	oidc := cfg.Auth.OIDC
	hasClientID := oidc.ClientID != ""
	hasSecret := oidc.ClientSecret != ""
	hasRedirect := oidc.RedirectURL != ""
	if hasClientID && (!hasSecret || !hasRedirect) {
		var missing []string
		if !hasSecret {
			missing = append(missing, "auth.oidc.client_secret")
		}
		if !hasRedirect {
			missing = append(missing, "auth.oidc.redirect_url")
		}
		return fmt.Errorf("auth.oidc.client_id set but %s missing", strings.Join(missing, ", "))
	}
	return nil
}

// validSSLModes is the set of accepted database.sslmode values. The empty
// string is allowed (pgx defaults to prefer); only an explicit unknown value is
// rejected so a typo fails fast rather than silently degrading security.
var validSSLModes = map[string]struct{}{
	"":            {},
	"disable":     {},
	"allow":       {},
	"prefer":      {},
	"require":     {},
	"verify-ca":   {},
	"verify-full": {},
}

// ErrSSLRequiredInProduction signals that database.sslmode=disable was set in a
// production environment. Tagged so callers can surface a stable error code.
var ErrSSLRequiredInProduction = errors.New("ssl_required_in_production")

func validateDatabase(cfg *Config) error {
	if _, ok := validSSLModes[cfg.Database.SSLMode]; !ok {
		return fmt.Errorf("database.sslmode %q is not one of disable/allow/prefer/require/verify-ca/verify-full", cfg.Database.SSLMode)
	}
	// Production SHALL NOT run with SSL disabled; K8s Secrets inject the CA.
	if isProduction(cfg) && cfg.Database.SSLMode == "disable" {
		return fmt.Errorf("%w: database.sslmode=disable is forbidden when app.env=production", ErrSSLRequiredInProduction)
	}
	return nil
}

// validateStreamBridge enforces the spec's batch/reconnect/stream ranges. The
// defaults (applied by setDefaults during a real Load) always pass; this catches
// a user who sets an out-of-range value via YAML or env. A zero value rejects
// too (window_ms=0 is illegal) so a bare struct cannot slip through.
func validateStreamBridge(cfg *Config) error {
	sb := cfg.StreamBridge
	const (
		windowMin, windowMax       = 1, 200
		bufferMin, bufferMax       = 10, 10000
		maxLenMin, maxLenMax       = 100, 1_000_000
		ttlMin, ttlMax             = 60, 86_400
		attemptsMin                = 1
		baseDelayMin, baseDelayMax = 10, 60_000
	)
	if sb.Batch.WindowMS < windowMin || sb.Batch.WindowMS > windowMax {
		return fmt.Errorf("stream_bridge.batch.window_ms must be in [%d, %d], got %d",
			windowMin, windowMax, sb.Batch.WindowMS)
	}
	if sb.Batch.MaxBuffer < bufferMin || sb.Batch.MaxBuffer > bufferMax {
		return fmt.Errorf("stream_bridge.batch.max_buffer must be in [%d, %d], got %d",
			bufferMin, bufferMax, sb.Batch.MaxBuffer)
	}
	if sb.Stream.MaxLen < maxLenMin || sb.Stream.MaxLen > maxLenMax {
		return fmt.Errorf("stream_bridge.stream.maxlen must be in [%d, %d], got %d",
			maxLenMin, maxLenMax, sb.Stream.MaxLen)
	}
	if sb.Stream.TTLSeconds < ttlMin || sb.Stream.TTLSeconds > ttlMax {
		return fmt.Errorf("stream_bridge.stream.ttl_seconds must be in [%d, %d], got %d",
			ttlMin, ttlMax, sb.Stream.TTLSeconds)
	}
	if sb.Reconnect.MaxAttempts < attemptsMin {
		return fmt.Errorf("stream_bridge.reconnect.max_attempts must be >= %d, got %d",
			attemptsMin, sb.Reconnect.MaxAttempts)
	}
	if sb.Reconnect.BaseDelayMS < baseDelayMin || sb.Reconnect.BaseDelayMS > baseDelayMax {
		return fmt.Errorf("stream_bridge.reconnect.base_delay_ms must be in [%d, %d], got %d",
			baseDelayMin, baseDelayMax, sb.Reconnect.BaseDelayMS)
	}
	if sb.Reconnect.MaxDelayMS < sb.Reconnect.BaseDelayMS || sb.Reconnect.MaxDelayMS > baseDelayMax {
		return fmt.Errorf("stream_bridge.reconnect.max_delay_ms must be in [base_delay_ms, %d], got %d",
			baseDelayMax, sb.Reconnect.MaxDelayMS)
	}
	switch sb.Backend {
	case "", "redis", "memory":
	default:
		return fmt.Errorf("stream_bridge.backend must be redis or memory, got %q", sb.Backend)
	}
	return nil
}

// validateGateway enforces the SSE heartbeat/wait-timeout ranges. The defaults
// (applied by setDefaults during a real Load) always pass; this catches an
// out-of-range value set via YAML or env. A zero value rejects too so a bare
// struct cannot slip through.
func validateGateway(cfg *Config) error {
	sse := cfg.Gateway.SSE
	const (
		heartbeatMin, heartbeatMax = 1, 300
		waitMin, waitMax           = 1, 3600
	)
	if sse.HeartbeatIntervalSeconds < heartbeatMin || sse.HeartbeatIntervalSeconds > heartbeatMax {
		return fmt.Errorf("gateway.sse.heartbeat_interval_seconds must be in [%d, %d], got %d",
			heartbeatMin, heartbeatMax, sse.HeartbeatIntervalSeconds)
	}
	if sse.WaitTimeoutSeconds < waitMin || sse.WaitTimeoutSeconds > waitMax {
		return fmt.Errorf("gateway.sse.wait_timeout_seconds must be in [%d, %d], got %d",
			waitMin, waitMax, sse.WaitTimeoutSeconds)
	}
	return nil
}

// validateEval enforces the eval subsystem ranges. The setDefaults values (1/30/10)
// always pass; this catches out-of-range YAML/env overrides.
func validateEval(cfg *Config) error {
	e := cfg.Eval
	if e.ParallelTestCasesDefault < 1 || e.ParallelTestCasesDefault > 32 {
		return fmt.Errorf("eval.parallel_test_cases_default must be in [1, 32], got %d", e.ParallelTestCasesDefault)
	}
	if e.ShareDefaultTTLDays < 1 || e.ShareDefaultTTLDays > 365 {
		return fmt.Errorf("eval.share_default_ttl_days must be in [1, 365], got %d", e.ShareDefaultTTLDays)
	}
	if e.ComparisonCacheTTLMinutes < 1 || e.ComparisonCacheTTLMinutes > 1440 {
		return fmt.Errorf("eval.comparison_cache_ttl_minutes must be in [1, 1440], got %d", e.ComparisonCacheTTLMinutes)
	}
	return nil
}

// schemaEmbeddingDimensions is the vector dimension locked by migration 0004's
// VECTOR(1536) column. Changing it requires a schema migration; the startup
// check fails fast so a misconfigured embedding model does not silently write
// wrong-dimension vectors.
const schemaEmbeddingDimensions = 1536

// validateMemory enforces the memory-system startup invariants. Memory is
// worker-only: admin/gateway/cronjobs do not consume it, so a disabled or
// absent config is always valid for them. When the worker enables memory:
//   - context_ttl MUST exceed debounce_seconds (else the extractor can claim a
//     member whose context key already expired);
//   - embedding_dimensions MUST equal the schema's VECTOR(1536).
func validateMemory(cfg *Config, component Component) error {
	if component != ComponentWorker || !cfg.Memory.Enabled {
		return nil
	}
	m := cfg.Memory
	if m.ContextTTL <= m.DebounceSeconds {
		return fmt.Errorf("memory.context_ttl must be greater than memory.debounce_seconds, got context_ttl=%d debounce_seconds=%d",
			m.ContextTTL, m.DebounceSeconds)
	}
	if m.Retrieval.EmbeddingDimensions != schemaEmbeddingDimensions {
		return fmt.Errorf("memory.retrieval.embedding_dimensions must be %d (schema-locked VECTOR), got %d",
			schemaEmbeddingDimensions, m.Retrieval.EmbeddingDimensions)
	}
	return nil
}

// validateCronjobs enforces the cronjobs subsystem ranges. Cronjobs is its own
// binary: admin/gateway/worker do not consume the section, so an absent or
// zero-valued config is valid for them (defaults fill in at Load time). When
// the cronjobs binary starts, every knob must be in range so a misconfigured
// retention window cannot, e.g., purge recently soft-deleted rows or reset
// live runs. Float thresholds are clamped to [0, 1] (cosine similarity /
// confidence bounds).
func validateCronjobs(cfg *Config, component Component) error {
	if component != ComponentCronjobs {
		return nil
	}
	c := cfg.Cronjobs
	if c.WorkerHeartbeatTimeoutSeconds <= 0 {
		return fmt.Errorf("cronjobs.worker_heartbeat_timeout_seconds must be > 0, got %d", c.WorkerHeartbeatTimeoutSeconds)
	}
	if c.AgentPurgeAfterDays < 1 {
		return fmt.Errorf("cronjobs.agent_purge_after_days must be >= 1, got %d", c.AgentPurgeAfterDays)
	}
	if c.TeamPurgeAfterDays < 1 {
		return fmt.Errorf("cronjobs.team_purge_after_days must be >= 1, got %d", c.TeamPurgeAfterDays)
	}
	if c.MemoryMaxPerUserAgent < 1 {
		return fmt.Errorf("cronjobs.memory_max_per_user_agent must be >= 1, got %d", c.MemoryMaxPerUserAgent)
	}
	if c.MemoryAgeDays < 1 {
		return fmt.Errorf("cronjobs.memory_age_days must be >= 1, got %d", c.MemoryAgeDays)
	}
	if c.MemoryMinConfidence < 0 || c.MemoryMinConfidence > 1 {
		return fmt.Errorf("cronjobs.memory_min_confidence must be in [0, 1], got %v", c.MemoryMinConfidence)
	}
	if c.MemoryVectorDedupThreshold < 0 || c.MemoryVectorDedupThreshold > 1 {
		return fmt.Errorf("cronjobs.memory_vector_dedup_threshold must be in [0, 1], got %v", c.MemoryVectorDedupThreshold)
	}
	if c.ShareLinkPurgeAfterDays < 1 {
		return fmt.Errorf("cronjobs.share_link_purge_after_days must be >= 1, got %d", c.ShareLinkPurgeAfterDays)
	}
	if c.A2ASessionGCAfterDays < 1 {
		return fmt.Errorf("cronjobs.a2a_session_gc_after_days must be >= 1, got %d", c.A2ASessionGCAfterDays)
	}
	const batchMin, batchMax = 1, 10000
	if c.BatchSize < batchMin || c.BatchSize > batchMax {
		return fmt.Errorf("cronjobs.batch_size must be in [%d, %d], got %d", batchMin, batchMax, c.BatchSize)
	}
	return nil
}

func validateRedis(cfg *Config) error {
	if cfg.Redis.URL == "" {
		return nil // already reported as missing above
	}
	if err := validateRedisURL(cfg.Redis.URL); err != nil {
		return fmt.Errorf("redis.url: %w", err)
	}
	return nil
}

// ErrCORSWildcardInProduction signals that a CORS allowlist contained "*" in a
// production environment. Tagged so callers can surface the stable error code
// `cors_wildcard_in_production` required by the spec.
var ErrCORSWildcardInProduction = errors.New("cors_wildcard_in_production")

// validateCORS enforces the production wildcard ban on both HTTP instances.
// A "*" allowlist in production would let any origin carry credentials, so the
// spec forbids it; dev/staging may use "*" for local convenience.
func validateCORS(cfg *Config) error {
	if !isProduction(cfg) {
		return nil
	}
	for _, inst := range []struct {
		name string
		cors CORSConfig
	}{
		{"http.admin.cors", cfg.HTTP.Admin.CORS},
		{"http.gateway.cors", cfg.HTTP.Gateway.CORS},
	} {
		for _, o := range inst.cors.AllowedOrigins {
			if o == "*" {
				return fmt.Errorf("%w: %s.allowed_origins must not contain \"*\" when app.env=production", ErrCORSWildcardInProduction, inst.name)
			}
		}
	}
	return nil
}

// isProduction reports whether the active environment is a production-like one.
// "prod" and "production" are both accepted (default.yaml uses "dev"/"prod"
// shorthand; configs/production.yaml spells it out).
func isProduction(cfg *Config) bool {
	switch cfg.App.Env {
	case "prod", "production":
		return true
	default:
		return false
	}
}

// validateRedisURL parses the Redis URL and rejects schemes go-redis cannot
// consume. Accepted: redis://, rediss:// (TLS), redis-sentinel://. The URL may
// carry credentials and a DB index, which go-redis parses itself; here we only
// guard against typos and unsupported schemes.
func validateRedisURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("parse: %w", err)
	}
	switch u.Scheme {
	case "redis", "rediss", "redis-sentinel":
		return nil
	default:
		return fmt.Errorf("unsupported scheme %q (want redis://, rediss://, or redis-sentinel://)", u.Scheme)
	}
}

// IsSecretMissing reports whether err is (or wraps) ErrSecretMissing.
func IsSecretMissing(err error) bool { return errors.Is(err, ErrSecretMissing) }
