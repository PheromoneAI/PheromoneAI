// Package config loads pheromoneai's layered configuration and validates it at
// startup.
//
// Configuration is layered (low → high precedence):
//
//	configs/default.yaml → configs/{env}.yaml → PHEROMONEAI_* env vars → --config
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
// bootstrap-postgres-and-redis, Crypto/JWT → crypto-jwt, Auth → oidc-github-login).
type Config struct {
	App          AppConfig          `mapstructure:"app"`
	HTTP         HTTPConfig         `mapstructure:"http"`
	Database     DatabaseConfig     `mapstructure:"database"`
	Redis        RedisConfig        `mapstructure:"redis"`
	Worker       WorkerConfig       `mapstructure:"worker"`
	Logging      LoggingConfig      `mapstructure:"logging"`
	Crypto       CryptoConfig       `mapstructure:"crypto"`
	JWT          JWTConfig          `mapstructure:"jwt"`
	Auth         AuthConfig         `mapstructure:"auth"`
	ObjectStore  ObjectStoreConfig  `mapstructure:"object_store"`
	StreamBridge StreamBridgeConfig `mapstructure:"stream_bridge"`
	Gateway      GatewayConfig      `mapstructure:"gateway"`
	Eval         EvalConfig         `mapstructure:"eval"`
	Memory       MemoryConfig       `mapstructure:"memory"`
	Metrics      MetricsConfig      `mapstructure:"metrics"`
	Cronjobs     CronjobsConfig     `mapstructure:"cronjobs"`
}

// EvalConfig tunes the evaluation subsystem (scenarios, eval runs, LLM-judge,
// sharing). MockMCPServers are reset before each eval run; ParallelTestCases is
// the per-run test_case concurrency (1 = serial); ShareDefaultTTLDays and
// ComparisonCacheTTLMinutes drive the share + comparison-cache TTLs; JudgeModelID
// selects the model used by the LLM-as-Judge (empty → v0.1 noop judge, which
// auto-passes judge assertions until a real judge model is wired).
//
// NOTE: validation (env-bound keys, required-field checks) lands with task 12
// (config + metrics + docs); this struct + the setDefaults entries are the
// minimum the Worker needs to construct the eval Engine.
type EvalConfig struct {
	MockMCPServers            []EvalMockMCPServer `mapstructure:"mock_mcp_servers"`
	ParallelTestCasesDefault  int                 `mapstructure:"parallel_test_cases_default"`
	ShareDefaultTTLDays       int                 `mapstructure:"share_default_ttl_days"`
	ComparisonCacheTTLMinutes int                 `mapstructure:"comparison_cache_ttl_minutes"`
	JudgeModelID              string              `mapstructure:"judge_model_id"`
}

// EvalMockMCPServer is one mock MCP server to /reset before an eval run. It
// mirrors eval.MockMCPServer but lives in config so the YAML layer can decode it
// directly; the Worker maps config.EvalMockMCPServer → eval.MockMCPServer at
// Engine construction.
type EvalMockMCPServer struct {
	URL     string            `mapstructure:"url"`
	Headers map[string]string `mapstructure:"headers,omitempty"`
}

// GatewayConfig holds gateway-specific tuning. SSE drives the heartbeat cadence
// and the wait-endpoint ceiling; CORS for the external API reuses
// http.gateway.cors (the per-instance allowlist) rather than a duplicate here.
// BaseURL is the gateway's external base URL (no trailing slash) used to build
// Agent Card url fields + the Worker's a2a_call GatewayClient target.
type GatewayConfig struct {
	SSE       GatewaySSEConfig `mapstructure:"sse"`
	BaseURL   string           `mapstructure:"base_url"`
	RateLimit GatewayRateLimit `mapstructure:"ratelimit"`
}

// GatewayRateLimit tunes the gateway QuotaMiddleware + callback IP limiter
// (design §13). DefaultInputTokenEstimate is the flat token pre-allocation;
// QuotaCacheTTLSeconds bounds the agent_quotas cache; CallbackIPRPMLimit is the
// fixed per-IP limit on the async-MCP-callback route.
type GatewayRateLimit struct {
	Enabled                   bool  `mapstructure:"enabled"`
	DefaultInputTokenEstimate int64 `mapstructure:"default_input_token_estimate"`
	MinEstimate               int64 `mapstructure:"min_estimate"`
	MaxEstimate               int64 `mapstructure:"max_estimate"`
	QuotaCacheTTLSeconds      int   `mapstructure:"quota_cache_ttl_seconds"`
	CallbackIPRPMLimit        int64 `mapstructure:"callback_ip_rpm_limit"`
}

// GatewaySSEConfig tunes the gateway SSE forwarding. Durations are integer
// seconds here (matching the spec's heartbeat_interval_seconds /
// wait_timeout_seconds) and converted to time.Duration in cmd/gateway.
type GatewaySSEConfig struct {
	HeartbeatIntervalSeconds int `mapstructure:"heartbeat_interval_seconds"` // 15
	WaitTimeoutSeconds       int `mapstructure:"wait_timeout_seconds"`       // 300
}

// StreamBridgeConfig drives the Worker→Redis→Gateway event pipe. backend selects
// the implementation ("redis" prod / "memory" single-process dev); the rest tune
// micro-batching, stream retention, and reconnect backoff. Durations are integer
// ms/s here (matching the spec's window_ms / ttl_seconds) and converted to
// time.Duration at the cmd main that builds the Publisher/Subscriber.
type StreamBridgeConfig struct {
	Backend   string                   `mapstructure:"backend"` // "redis" (default) / "memory"
	Reconnect StreamBridgeReconnectCfg `mapstructure:"reconnect"`
	Batch     StreamBridgeBatchCfg     `mapstructure:"batch"`
	Stream    StreamBridgeStreamCfg    `mapstructure:"stream"`
}

// StreamBridgeReconnectCfg tunes the Subscriber's exponential backoff.
type StreamBridgeReconnectCfg struct {
	MaxAttempts int `mapstructure:"max_attempts"`  // 10
	BaseDelayMS int `mapstructure:"base_delay_ms"` // 500
	MaxDelayMS  int `mapstructure:"max_delay_ms"`  // 8000
}

// StreamBridgeBatchCfg tunes the Worker EventBatcher.
type StreamBridgeBatchCfg struct {
	WindowMS  int `mapstructure:"window_ms"`  // 20
	MaxBuffer int `mapstructure:"max_buffer"` // 1000
}

// StreamBridgeStreamCfg tunes the Redis Stream retention.
type StreamBridgeStreamCfg struct {
	MaxLen     int `mapstructure:"maxlen"`      // 5000 (XADD MAXLEN ~ N)
	TTLSeconds int `mapstructure:"ttl_seconds"` // 3600
}

// ObjectStoreConfig drives the S3/MinIO object store used for Skill ZIP / SKILL.md
// storage. AccessKey/SecretKey are env-only secrets; the rest has safe defaults.
// admin uploads SKILL.md here (Skill CRUD) and worker reads it (LoadCapabilities),
// so both components require a configured store (see validateComponent).
//
// Bucket holds Skill content (pheromoneai-skills). UploadsBucket is an isolated
// bucket (pheromoneai-uploads) for user avatar uploads; it is verified/created
// with the same AutoCreate logic as Bucket at startup.
type ObjectStoreConfig struct {
	Endpoint      string `mapstructure:"endpoint"`       // "minio:9000" or "s3.amazonaws.com" (host[:port])
	AccessKey     string `mapstructure:"access_key"`     // secret: env-only
	SecretKey     string `mapstructure:"secret_key"`     // secret: env-only
	Bucket        string `mapstructure:"bucket"`         // "pheromoneai-skills" (Skill content)
	UploadsBucket string `mapstructure:"uploads_bucket"` // "pheromoneai-uploads" (avatar uploads)
	Region        string `mapstructure:"region"`         // "us-east-1"
	UseSSL        bool   `mapstructure:"use_ssl"`        // true for TLS
	AutoCreate    bool   `mapstructure:"auto_create"`    // dev: create bucket if missing; prod: fail
}

// AuthConfig drives GitHub OIDC login. OIDC secrets (ClientSecret) are env-only;
// the rest has safe defaults. BootstrapAdminSubject is the deployer's GitHub
// user id (as a string) that, on first login, binds onto the seeded u_admin.
type AuthConfig struct {
	OIDC                  OIDCConfig    `mapstructure:"oidc"`
	StateCookieName       string        `mapstructure:"state_cookie_name"`       // "_oidc_state"
	StateTTL              time.Duration `mapstructure:"state_ttl"`               // 5m
	PostLoginRedirectURL  string        `mapstructure:"post_login_redirect_url"` // /auth/success
	BootstrapAdminSubject string        `mapstructure:"bootstrap_admin_github_subject"`
}

// OIDCConfig holds the GitHub OAuth2 client parameters. ClientSecret MUST be
// injected via env vars; the redirect_url must match the GitHub OAuth App config
// exactly (see design.md "redirect_url 白名单").
type OIDCConfig struct {
	Provider     string   `mapstructure:"provider"` // "github"
	ClientID     string   `mapstructure:"client_id"`
	ClientSecret string   `mapstructure:"client_secret"` // secret: env-only
	RedirectURL  string   `mapstructure:"redirect_url"`
	Scopes       []string `mapstructure:"scopes"` // ["read:user","user:email"]
}

// CryptoConfig holds the AES-256-GCM master key for encrypting business secrets
// (model API keys, agent SK, share-link passwords). The key is base64-encoded
// raw 32 bytes (256 bits) injected via env vars; it is deliberately separate
// from JWTConfig so a leak of one secret does not compromise the other
// (see design.md "EncryptionKey vs JWTSecret 分离").
type CryptoConfig struct {
	EncryptionKey string `mapstructure:"encryption_key"` // base64, 32 bytes; env-only
}

// JWTConfig holds HS256 JWT signing parameters. Secret is the HMAC key (env-only,
// >= 32 chars). Issuer/Audience/AccessTTL pin the claims the Signer enforces on
// both sign and parse, so a token minted for one deployment cannot be replayed
// against another.
type JWTConfig struct {
	Secret    string        `mapstructure:"secret"`     // secret: env-only, >= 32 chars
	Issuer    string        `mapstructure:"issuer"`     // "pheromoneai"
	Audience  string        `mapstructure:"audience"`   // "pheromoneai-web"
	AccessTTL time.Duration `mapstructure:"access_ttl"` // 24h
}

// AppConfig holds process identity.
type AppConfig struct {
	Name      string `mapstructure:"name"`
	Env       string `mapstructure:"env"`       // dev / staging / prod
	Component string `mapstructure:"component"` // admin / gateway / worker / cronjobs
}

// HTTPConfig holds per-instance HTTP server configuration for the admin and
// gateway binaries. Each binary reads only its own instance; the other is
// ignored. Worker does not use Gin — its lightweight probe address lives in
// WorkerConfig.ProbeAddr (see internal/worker/probe.go).
type HTTPConfig struct {
	Admin   HTTPInstanceConfig `mapstructure:"admin"`
	Gateway HTTPInstanceConfig `mapstructure:"gateway"`
}

// HTTPInstanceConfig configures one HTTP server instance (admin or gateway).
// Addr is the listen address (":8080" / ":8081"); the timeouts are enforced on
// the underlying http.Server so a slow client cannot hold a connection open.
// SSE handlers bypass WriteTimeout by managing their own context deadline.
type HTTPInstanceConfig struct {
	Addr            string        `mapstructure:"addr"`             // ":8080" / ":8081"
	ReadTimeout     time.Duration `mapstructure:"read_timeout"`     // 30s
	WriteTimeout    time.Duration `mapstructure:"write_timeout"`    // 30s
	IdleTimeout     time.Duration `mapstructure:"idle_timeout"`     // 120s
	ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout"` // 30s
	MaxHeaderBytes  int           `mapstructure:"max_header_bytes"` // 1MB
	MaxBodyBytes    int64         `mapstructure:"max_body_bytes"`   // 10MB
	CORS            CORSConfig    `mapstructure:"cors"`
	TrustedProxies  []string      `mapstructure:"trusted_proxies"` // X-Forwarded-For trust scope
}

// CORSConfig configures the CORS middleware. AllowedOrigins is the exact-origin
// allowlist; production MUST NOT contain "*" (Validate enforces this). The
// middleware is hand-rolled to avoid pulling gin-contrib/cors.
type CORSConfig struct {
	AllowedOrigins []string `mapstructure:"allowed_origins"`
	AllowedMethods []string `mapstructure:"allowed_methods"`
	AllowedHeaders []string `mapstructure:"allowed_headers"`
	ExposeHeaders  []string `mapstructure:"expose_headers"`
	MaxAge         int      `mapstructure:"max_age"`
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

// WorkerConfig holds worker-pool sizing, heartbeat tuning, and the lightweight
// probe server address; required only when component=worker. The worker does
// not run Gin, so its /health /ready /metrics probe mux binds to ProbeAddr
// (default ":8090" — also the spec's worker.http_port).
type WorkerConfig struct {
	Concurrency              int    `mapstructure:"concurrency"`
	ProbeAddr                string `mapstructure:"probe_addr"`                 // ":8090"
	HeartbeatIntervalSeconds int    `mapstructure:"heartbeat_interval_seconds"` // 5
	ShutdownTimeoutSeconds   int    `mapstructure:"shutdown_timeout_seconds"`   // 30
	FetchIdleSleepMs         int    `mapstructure:"fetch_idle_sleep_ms"`        // 200
	// CallbackBaseURL is the gateway's external URL the Worker hands
	// callback-enabled MCP tools so the MCP server can POST its async result
	// back. Empty is allowed at startup (callback is an optional capability;
	// the Worker logs WARN and fails a run only if it actually hits a
	// callback_enabled tool). K8s: https://api.example.com or the in-cluster
	// Service DNS. Local: http://localhost:8081.
	CallbackBaseURL string `mapstructure:"callback_base_url"`
}

// MemoryConfig drives the cross-session memory system (add-memory-system). The
// worker is the only consumer: a MemoryMiddleware hook enqueues on run success,
// a background ExtractorLoop goroutine polls the Redis Sorted Set queue and calls
// an LLM to extract facts/context into agent_memories (pgvector), and a Retriever
// injects memories into the agent SOUL at run start. Durations are integer
// seconds (debounce/context_ttl) or float seconds (poll jitter) here, converted
// to time.Duration in cmd/worker. Validation runs only for component=worker when
// Enabled (see validateMemory): context_ttl MUST exceed debounce_seconds, and
// embedding_dimensions MUST match the schema's VECTOR(1536).
type MemoryConfig struct {
	Enabled            bool                  `mapstructure:"enabled"`              // true
	DebounceSeconds    int                   `mapstructure:"debounce_seconds"`     // 30
	PollIntervalBase   float64               `mapstructure:"poll_interval_base"`   // 30.0
	PollIntervalJitter float64               `mapstructure:"poll_interval_jitter"` // 10.0
	ContextTTL         int                   `mapstructure:"context_ttl"`          // 300, must be > debounce_seconds
	MaxFacts           int                   `mapstructure:"max_facts"`            // 100
	InjectionEnabled   bool                  `mapstructure:"injection_enabled"`    // true
	MaxInjectionTokens int                   `mapstructure:"max_injection_tokens"` // 2000
	ExtractionModel    string                `mapstructure:"extraction_model"`     // "" → use the agent's own model
	Retrieval          MemoryRetrievalConfig `mapstructure:"retrieval"`
	FactRetention      MemoryFactRetention   `mapstructure:"fact_retention"`
}

// MemoryRetrievalConfig tunes memory retrieval: the hybrid fact search (keyword
// + pgvector + RRF fusion) and the embedding provider. EmbeddingAPIKey is an
// env-only secret (env-bound, never written to config.yaml).
type MemoryRetrievalConfig struct {
	Backend             string `mapstructure:"backend"`              // "vector"
	TopK                int    `mapstructure:"top_k"`                // 10
	EmbeddingProvider   string `mapstructure:"embedding_provider"`   // "openai" / "bge_m3"
	EmbeddingModel      string `mapstructure:"embedding_model"`      // "text-embedding-3-small"
	EmbeddingDimensions int    `mapstructure:"embedding_dimensions"` // 1536, schema-locked
	EmbeddingAPIKey     string `mapstructure:"embedding_api_key"`    // OpenAI only; env-only secret
	EmbeddingBaseURL    string `mapstructure:"embedding_base_url"`   // OpenAI: empty=default; BGE-M3: http://bge-m3:8080
	RRFK                int    `mapstructure:"rrf_k"`                // 60
}

// MemoryFactRetention tunes the Phase 10 cronjob fact cleanup (the helper SQL
// lands here; the cronjob itself is add-cronjobs-and-cleanup).
type MemoryFactRetention struct {
	MaxPerUserAgent int `mapstructure:"max_per_user_agent"` // 100
	Days            int `mapstructure:"days"`               // 90
}

// LoggingConfig drives the slog handler.
type LoggingConfig struct {
	Level  string `mapstructure:"level"`  // debug / info / warn / error
	Format string `mapstructure:"format"` // json / text
	Output string `mapstructure:"output"` // stdout / file:/path
}

// MetricsConfig drives the monitoring surface. PushgatewayURL is the address
// (no trailing slash) cronjobs push their once-on-exit metrics to; an empty
// value disables the push (development / simplified deployments). Long-running
// processes (admin/gateway/worker) expose /metrics directly and ignore this
// field — only cronjobs read it.
type MetricsConfig struct {
	PushgatewayURL string `mapstructure:"pushgateway_url"`
}

// CronjobsConfig drives the cronjobs binary (add-cronjobs-and-cleanup). Each
// knob backs one of the 7 scheduled tasks; PushgatewayURL is optional (empty =
// skip the post-run metric push). Durations are integer seconds/days here and
// converted to SQL INTERVAL strings inside the task implementations. Validation
// (validateCronjobs) runs for component=cronjobs; other components ignore the
// section (it is harmless to leave populated in a shared config).
type CronjobsConfig struct {
	WorkerHeartbeatTimeoutSeconds int     `mapstructure:"worker_heartbeat_timeout_seconds"` // 30
	AgentPurgeAfterDays           int     `mapstructure:"agent_purge_after_days"`           // 30
	TeamPurgeAfterDays            int     `mapstructure:"team_purge_after_days"`            // 30
	MemoryMaxPerUserAgent         int     `mapstructure:"memory_max_per_user_agent"`        // 100
	MemoryAgeDays                 int     `mapstructure:"memory_age_days"`                  // 90
	MemoryMinConfidence           float64 `mapstructure:"memory_min_confidence"`            // 0.7
	MemoryVectorDedupThreshold    float64 `mapstructure:"memory_vector_dedup_threshold"`    // 0.95
	ShareLinkPurgeAfterDays       int     `mapstructure:"share_link_purge_after_days"`      // 7
	A2ASessionGCAfterDays         int     `mapstructure:"a2a_session_gc_after_days"`        // 30
	BatchSize                     int     `mapstructure:"batch_size"`                       // 1000
	PushgatewayURL                string  `mapstructure:"pushgateway_url"`                  // "" → skip push
}
