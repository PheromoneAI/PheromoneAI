package config

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

// testEncryptionKey is base64(32 zero bytes) — a valid-format AES-256 key used
// only in tests. Production keys come from env vars and must be random.
var testEncryptionKey = base64.StdEncoding.EncodeToString(make([]byte, 32))

// testJWTSecret is a 32-char string meeting the minimum JWT secret length.
const testJWTSecret = "0123456789abcdef0123456789abcdef"

func validBase() *Config {
	return &Config{
		App:     AppConfig{Name: "pheromoneai", Env: "dev"},
		Logging: LoggingConfig{Level: "info", Format: "json"},
		HTTP: HTTPConfig{
			Admin:   HTTPInstanceConfig{Addr: ":8080"},
			Gateway: HTTPInstanceConfig{Addr: ":8081"},
		},
		Worker: WorkerConfig{Concurrency: 4, ProbeAddr: ":8090"},
		Database: DatabaseConfig{
			Host:    "localhost",
			Port:    5432,
			Name:    "pheromoneai",
			User:    "pheromoneai",
			SSLMode: "prefer",
		},
		Redis:  RedisConfig{URL: "redis://localhost:6379/0"},
		Crypto: CryptoConfig{EncryptionKey: testEncryptionKey},
		JWT:    JWTConfig{Secret: testJWTSecret, Issuer: "pheromoneai", Audience: "pheromoneai-web"},
		Auth: AuthConfig{
			OIDC: OIDCConfig{
				Provider:     "github",
				ClientID:     "test-client-id",
				ClientSecret: "test-client-secret",
				RedirectURL:  "http://localhost:8080/api/auth/callback",
			},
			StateCookieName:      "_oidc_state",
			StateTTL:             5 * time.Minute,
			PostLoginRedirectURL: "/auth/success",
		},
		ObjectStore: ObjectStoreConfig{
			Endpoint:      "minio:9000",
			AccessKey:     "test-access-key",
			SecretKey:     "test-secret-key",
			Bucket:        "pheromoneai-skills",
			UploadsBucket: "pheromoneai-uploads",
			Region:        "us-east-1",
		},
		StreamBridge: StreamBridgeConfig{
			Backend:   "redis",
			Reconnect: StreamBridgeReconnectCfg{MaxAttempts: 10, BaseDelayMS: 500, MaxDelayMS: 8000},
			Batch:     StreamBridgeBatchCfg{WindowMS: 20, MaxBuffer: 1000},
			Stream:    StreamBridgeStreamCfg{MaxLen: 5000, TTLSeconds: 3600},
		},
		Gateway:  GatewayConfig{SSE: GatewaySSEConfig{HeartbeatIntervalSeconds: 15, WaitTimeoutSeconds: 300}},
		Eval:     EvalConfig{ParallelTestCasesDefault: 1, ShareDefaultTTLDays: 30, ComparisonCacheTTLMinutes: 10},
		Cronjobs: validCronjobs(),
	}
}

// Scenario: 必填字段缺失 → Validate 返回 error，消息含字段路径。
func TestValidate_MissingAppName(t *testing.T) {
	cfg := validBase()
	cfg.App.Name = ""

	err := Validate(cfg, ComponentGateway)
	if err == nil {
		t.Fatal("expected error for missing app.name, got nil")
	}
	if !strings.Contains(err.Error(), "app.name") {
		t.Errorf("error %q should mention app.name", err.Error())
	}
}

func TestValidate_MissingLoggingLevel(t *testing.T) {
	cfg := validBase()
	cfg.Logging.Level = ""

	err := Validate(cfg, ComponentGateway)
	if err == nil {
		t.Fatal("expected error for missing logging.level, got nil")
	}
	if !strings.Contains(err.Error(), "logging.level") {
		t.Errorf("error %q should mention logging.level", err.Error())
	}
}

// Scenario: 按 component 差异化校验 — worker 要求 Worker.Concurrency > 0。
func TestValidate_WorkerRequiresConcurrency(t *testing.T) {
	cfg := validBase()
	cfg.Worker.Concurrency = 0

	err := Validate(cfg, ComponentWorker)
	if err == nil {
		t.Fatal("expected error for worker.concurrency=0, got nil")
	}
	if !strings.Contains(err.Error(), "worker.concurrency") {
		t.Errorf("error %q should mention worker.concurrency", err.Error())
	}
}

// Scenario: 按 component 差异化校验 — gateway 要求 http.gateway.addr 非空。
func TestValidate_GatewayRequiresHTTPAddr(t *testing.T) {
	cfg := validBase()
	cfg.HTTP.Gateway.Addr = ""

	err := Validate(cfg, ComponentGateway)
	if err == nil {
		t.Fatal("expected error for empty http.gateway.addr, got nil")
	}
	if !strings.Contains(err.Error(), "http.gateway.addr") {
		t.Errorf("error %q should mention http.gateway.addr", err.Error())
	}
}

// admin 也要求 http.admin.addr（与 gateway 同属 HTTP 服务进程）。
func TestValidate_AdminRequiresHTTPAddr(t *testing.T) {
	cfg := validBase()
	cfg.HTTP.Admin.Addr = ""

	if err := Validate(cfg, ComponentAdmin); err == nil {
		t.Fatal("expected error for empty http.admin.addr on admin, got nil")
	}
}

// worker 要求 probe_addr 非空。
func TestValidate_WorkerRequiresProbeAddr(t *testing.T) {
	cfg := validBase()
	cfg.Worker.ProbeAddr = ""

	if err := Validate(cfg, ComponentWorker); err == nil {
		t.Fatal("expected error for empty worker.probe_addr, got nil")
	}
}

// cronjobs 不要求 HTTP.Addr 也不要求 Worker.Concurrency。
func TestValidate_CronjobsMinimal(t *testing.T) {
	cfg := validBase()
	cfg.HTTP.Admin.Addr = ""
	cfg.HTTP.Gateway.Addr = ""
	cfg.Worker.Concurrency = 0

	if err := Validate(cfg, ComponentCronjobs); err != nil {
		t.Fatalf("cronjobs should pass without http/worker config, got: %v", err)
	}
}

// 未知 component → error。
func TestValidate_UnknownComponent(t *testing.T) {
	cfg := validBase()

	if err := Validate(cfg, Component("nope")); err == nil {
		t.Fatal("expected error for unknown component, got nil")
	}
}

// 完整有效配置 → 通过。
func TestValidate_OK(t *testing.T) {
	for _, c := range []Component{ComponentAdmin, ComponentGateway, ComponentWorker, ComponentCronjobs} {
		cfg := validBase()
		if err := Validate(cfg, c); err != nil {
			t.Errorf("component %s: unexpected error: %v", c, err)
		}
	}
}

// validMemory returns a MemoryConfig that passes validateMemory.
func validMemory() MemoryConfig {
	return MemoryConfig{
		Enabled:            true,
		DebounceSeconds:    30,
		PollIntervalBase:   30.0,
		PollIntervalJitter: 10.0,
		ContextTTL:         300,
		MaxFacts:           100,
		InjectionEnabled:   true,
		MaxInjectionTokens: 2000,
		Retrieval: MemoryRetrievalConfig{
			Backend:             "vector",
			TopK:                10,
			EmbeddingProvider:   "openai",
			EmbeddingModel:      "text-embedding-3-small",
			EmbeddingDimensions: 1536,
			RRFK:                60,
		},
		FactRetention: MemoryFactRetention{MaxPerUserAgent: 100, Days: 90},
	}
}

// Scenario: context_ttl 必须 > debounce_seconds（spec 启动校验）。
func TestValidate_MemoryContextTTLMustExceedDebounce(t *testing.T) {
	cfg := validBase()
	cfg.Memory = validMemory()
	cfg.Memory.ContextTTL = 30 // == debounce → invalid

	err := Validate(cfg, ComponentWorker)
	if err == nil {
		t.Fatal("expected error for context_ttl <= debounce_seconds, got nil")
	}
	if !strings.Contains(err.Error(), "context_ttl") {
		t.Errorf("error %q should mention context_ttl", err.Error())
	}
}

// Scenario: embedding_dimensions 必须匹配 schema VECTOR(1536)。
func TestValidate_MemoryEmbeddingDimensionsSchemaLocked(t *testing.T) {
	cfg := validBase()
	cfg.Memory = validMemory()
	cfg.Memory.Retrieval.EmbeddingDimensions = 1024

	err := Validate(cfg, ComponentWorker)
	if err == nil {
		t.Fatal("expected error for embedding_dimensions != 1536, got nil")
	}
	if !strings.Contains(err.Error(), "embedding_dimensions") {
		t.Errorf("error %q should mention embedding_dimensions", err.Error())
	}
}

// Scenario: memory 启用且配置正确 → worker 通过。
func TestValidate_MemoryOK(t *testing.T) {
	cfg := validBase()
	cfg.Memory = validMemory()

	if err := Validate(cfg, ComponentWorker); err != nil {
		t.Fatalf("valid memory config should pass for worker, got: %v", err)
	}
}

// Scenario: memory 禁用 → 跳过校验（admin/gateway/cronjobs 不消费 memory）。
func TestValidate_MemoryDisabledSkipsValidation(t *testing.T) {
	cfg := validBase()
	cfg.Memory = validMemory()
	cfg.Memory.Enabled = false
	cfg.Memory.ContextTTL = 1 // would fail if validated

	for _, c := range []Component{ComponentAdmin, ComponentGateway, ComponentWorker, ComponentCronjobs} {
		if err := Validate(cfg, c); err != nil {
			t.Errorf("component %s: disabled memory should skip validation, got: %v", c, err)
		}
	}
}

// ErrSecretMissing 机制：IsSecretMissing 识别包装错误。
func TestIsSecretMissing(t *testing.T) {
	if !IsSecretMissing(ErrSecretMissing) {
		t.Error("IsSecretMissing(ErrSecretMissing) = false, want true")
	}
	if IsSecretMissing(nil) {
		t.Error("IsSecretMissing(nil) = true, want false")
	}
}

// Scenario: DB 必填字段缺失 → Validate 返回 error，消息含字段路径。
func TestValidate_MissingDatabaseFields(t *testing.T) {
	cases := []struct {
		name  string
		field string
		mut   func(*Config)
	}{
		{"host", "database.host", func(c *Config) { c.Database.Host = "" }},
		{"name", "database.name", func(c *Config) { c.Database.Name = "" }},
		{"user", "database.user", func(c *Config) { c.Database.User = "" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validBase()
			tc.mut(cfg)
			err := Validate(cfg, ComponentGateway)
			if err == nil {
				t.Fatalf("expected error for missing %s, got nil", tc.field)
			}
			if !strings.Contains(err.Error(), tc.field) {
				t.Errorf("error %q should mention %s", err.Error(), tc.field)
			}
		})
	}
}

// Scenario: Redis URL 缺失 → Validate 返回 error。
func TestValidate_MissingRedisURL(t *testing.T) {
	cfg := validBase()
	cfg.Redis.URL = ""

	err := Validate(cfg, ComponentGateway)
	if err == nil {
		t.Fatal("expected error for missing redis.url, got nil")
	}
	if !strings.Contains(err.Error(), "redis.url") {
		t.Errorf("error %q should mention redis.url", err.Error())
	}
}

// Scenario: 不合法 Redis URL → Validate 返回 error。
func TestValidate_InvalidRedisURL(t *testing.T) {
	cfg := validBase()
	cfg.Redis.URL = "http://localhost:6379"

	err := Validate(cfg, ComponentGateway)
	if err == nil {
		t.Fatal("expected error for invalid redis scheme, got nil")
	}
	if !strings.Contains(err.Error(), "redis.url") {
		t.Errorf("error %q should mention redis.url", err.Error())
	}
}

// Scenario: 生产环境 sslmode=disable → ssl_required_in_production。
func TestValidate_ProductionForbidsDisableSSL(t *testing.T) {
	cfg := validBase()
	cfg.App.Env = "production"
	cfg.Database.SSLMode = "disable"

	err := Validate(cfg, ComponentGateway)
	if err == nil {
		t.Fatal("expected ssl_required_in_production error, got nil")
	}
	if !errors.Is(err, ErrSSLRequiredInProduction) {
		t.Errorf("error should wrap ErrSSLRequiredInProduction, got: %v", err)
	}
}

// Scenario: 生产环境 sslmode=verify-full → 通过。
func TestValidate_ProductionAllowsVerifyFullSSL(t *testing.T) {
	cfg := validBase()
	cfg.App.Env = "production"
	cfg.Database.SSLMode = "verify-full"

	if err := Validate(cfg, ComponentGateway); err != nil {
		t.Fatalf("verify-full should be allowed in production, got: %v", err)
	}
}

// Scenario: 未知 sslmode → error。
func TestValidate_UnknownSSLMode(t *testing.T) {
	cfg := validBase()
	cfg.Database.SSLMode = "lax"

	err := Validate(cfg, ComponentGateway)
	if err == nil {
		t.Fatal("expected error for unknown sslmode, got nil")
	}
	if !strings.Contains(err.Error(), "sslmode") {
		t.Errorf("error %q should mention sslmode", err.Error())
	}
}

// Scenario: 生产环境 CORS 含 "*" → cors_wildcard_in_production（admin 实例）。
func TestValidate_ProductionForbidsCORSWildcardAdmin(t *testing.T) {
	cfg := validBase()
	cfg.App.Env = "production"
	cfg.HTTP.Admin.CORS.AllowedOrigins = []string{"*"}

	err := Validate(cfg, ComponentAdmin)
	if err == nil {
		t.Fatal("expected cors_wildcard_in_production error, got nil")
	}
	if !errors.Is(err, ErrCORSWildcardInProduction) {
		t.Errorf("error should wrap ErrCORSWildcardInProduction, got: %v", err)
	}
}

// Scenario: 生产环境 CORS 含 "*" → cors_wildcard_in_production（gateway 实例）。
func TestValidate_ProductionForbidsCORSWildcardGateway(t *testing.T) {
	cfg := validBase()
	cfg.App.Env = "production"
	cfg.HTTP.Gateway.CORS.AllowedOrigins = []string{"https://ok.example.com", "*"}

	err := Validate(cfg, ComponentGateway)
	if err == nil {
		t.Fatal("expected cors_wildcard_in_production error, got nil")
	}
	if !errors.Is(err, ErrCORSWildcardInProduction) {
		t.Errorf("error should wrap ErrCORSWildcardInProduction, got: %v", err)
	}
}

// Scenario: dev 环境 CORS 含 "*" → 允许（仅生产禁）。
func TestValidate_DevAllowsCORSWildcard(t *testing.T) {
	cfg := validBase()
	cfg.HTTP.Admin.CORS.AllowedOrigins = []string{"*"}
	cfg.HTTP.Gateway.CORS.AllowedOrigins = []string{"*"}

	if err := Validate(cfg, ComponentAdmin); err != nil {
		t.Fatalf("dev should allow CORS wildcard, got: %v", err)
	}
}

// Scenario: 生产环境 CORS 为具体域名 → 通过。
func TestValidate_ProductionAllowsSpecificOrigins(t *testing.T) {
	cfg := validBase()
	cfg.App.Env = "production"
	cfg.HTTP.Admin.CORS.AllowedOrigins = []string{"https://pheromoneai.example.com"}
	cfg.HTTP.Gateway.CORS.AllowedOrigins = []string{"https://api.pheromoneai.example.com"}

	if err := Validate(cfg, ComponentGateway); err != nil {
		t.Fatalf("production should allow specific origins, got: %v", err)
	}
}

// Scenario: admin/gateway 缺 jwt.secret → secret_missing。
func TestValidate_AdminRequiresJWTSecret(t *testing.T) {
	cfg := validBase()
	cfg.JWT.Secret = ""

	err := Validate(cfg, ComponentAdmin)
	if err == nil {
		t.Fatal("expected secret_missing for empty jwt.secret on admin, got nil")
	}
	if !errors.Is(err, ErrSecretMissing) {
		t.Errorf("error should wrap ErrSecretMissing, got: %v", err)
	}
	if !strings.Contains(err.Error(), "jwt.secret") {
		t.Errorf("error %q should mention jwt.secret", err.Error())
	}
}

// Scenario: worker 缺加密密钥 → secret_missing（worker 不需要 jwt.secret）。
func TestValidate_WorkerRequiresEncryptionKey(t *testing.T) {
	cfg := validBase()
	cfg.Crypto.EncryptionKey = ""
	// worker 不强制 jwt.secret，清空也应通过那部分
	cfg.JWT.Secret = ""

	err := Validate(cfg, ComponentWorker)
	if err == nil {
		t.Fatal("expected secret_missing for empty crypto.encryption_key on worker, got nil")
	}
	if !errors.Is(err, ErrSecretMissing) {
		t.Errorf("error should wrap ErrSecretMissing, got: %v", err)
	}
	if !strings.Contains(err.Error(), "crypto.encryption_key") {
		t.Errorf("error %q should mention crypto.encryption_key", err.Error())
	}
}

// Scenario: worker 不需要 jwt.secret（清空 jwt.secret 但保留加密密钥 → 通过）。
func TestValidate_WorkerDoesNotRequireJWTSecret(t *testing.T) {
	cfg := validBase()
	cfg.JWT.Secret = ""

	if err := Validate(cfg, ComponentWorker); err != nil {
		t.Fatalf("worker should not require jwt.secret, got: %v", err)
	}
}

// Scenario: cronjobs 不需要任何 crypto secret → 通过。
func TestValidate_CronjobsDoesNotRequireCryptoSecrets(t *testing.T) {
	cfg := validBase()
	cfg.Crypto.EncryptionKey = ""
	cfg.JWT.Secret = ""

	if err := Validate(cfg, ComponentCronjobs); err != nil {
		t.Fatalf("cronjobs should not require crypto secrets, got: %v", err)
	}
}

// Scenario: jwt.secret < 32 字符 → weak_jwt_secret。
func TestValidate_WeakJWTSecret(t *testing.T) {
	cfg := validBase()
	cfg.JWT.Secret = "short"

	err := Validate(cfg, ComponentGateway)
	if err == nil {
		t.Fatal("expected weak_jwt_secret error, got nil")
	}
	if !errors.Is(err, ErrWeakJWTSecret) {
		t.Errorf("error should wrap ErrWeakJWTSecret, got: %v", err)
	}
}

// Scenario: 加密密钥非合法 base64 → bad_encryption_key。
func TestValidate_BadEncryptionKeyNotBase64(t *testing.T) {
	cfg := validBase()
	cfg.Crypto.EncryptionKey = "!!!not-base64!!!"

	err := Validate(cfg, ComponentGateway)
	if err == nil {
		t.Fatal("expected bad_encryption_key error, got nil")
	}
	if !errors.Is(err, ErrBadEncryptionKey) {
		t.Errorf("error should wrap ErrBadEncryptionKey, got: %v", err)
	}
}

// Scenario: 加密密钥 base64 解码后 != 32 字节 → bad_encryption_key。
func TestValidate_BadEncryptionKeyWrongLength(t *testing.T) {
	cfg := validBase()
	cfg.Crypto.EncryptionKey = base64.StdEncoding.EncodeToString(make([]byte, 16)) // 16 bytes, not 32

	err := Validate(cfg, ComponentGateway)
	if err == nil {
		t.Fatal("expected bad_encryption_key error for 16-byte key, got nil")
	}
	if !errors.Is(err, ErrBadEncryptionKey) {
		t.Errorf("error should wrap ErrBadEncryptionKey, got: %v", err)
	}
}

// Scenario: 生产环境使用占位符 jwt.secret → weak_crypto_secret。
func TestValidate_ProductionForbidsPlaceholderJWTSecret(t *testing.T) {
	cfg := validBase()
	cfg.App.Env = "production"
	cfg.JWT.Secret = "change-me-in-production-0123456789" // 34 字符占位符，长度足够但仍被占位符规则拦

	err := Validate(cfg, ComponentAdmin)
	if err == nil {
		t.Fatal("expected weak_crypto_secret for placeholder jwt.secret in production, got nil")
	}
	if !errors.Is(err, ErrWeakCryptoSecret) {
		t.Errorf("error should wrap ErrWeakCryptoSecret, got: %v", err)
	}
}

// Scenario: 生产环境使用合法随机加密密钥 → 通过（占位符禁令不影响随机密钥）。
func TestValidate_ProductionAllowsRandomEncryptionKey(t *testing.T) {
	cfg := validBase()
	cfg.App.Env = "production"
	// testEncryptionKey 是 base64(32 zero bytes)，非占位符，生产应放行。
	cfg.Crypto.EncryptionKey = testEncryptionKey

	if err := Validate(cfg, ComponentGateway); err != nil {
		t.Fatalf("production should allow a random 32-byte encryption key, got: %v", err)
	}
}

// Scenario: dev 环境允许占位符密钥（仅生产禁）。
func TestValidate_DevAllowsPlaceholderSecrets(t *testing.T) {
	cfg := validBase()
	cfg.App.Env = "dev"
	cfg.JWT.Secret = "change-me-in-production-0123456789" // 占位符但 dev 允许

	if err := Validate(cfg, ComponentAdmin); err != nil {
		t.Fatalf("dev should allow placeholder jwt.secret, got: %v", err)
	}
}

// Scenario: admin 缺 OIDC client_id → oidc_not_configured。
func TestValidate_AdminRequiresOIDC(t *testing.T) {
	cases := []struct {
		name  string
		field string
		mut   func(*Config)
	}{
		{"client_id", "auth.oidc.client_id", func(c *Config) { c.Auth.OIDC.ClientID = "" }},
		{"client_secret", "auth.oidc.client_secret", func(c *Config) { c.Auth.OIDC.ClientSecret = "" }},
		{"redirect_url", "auth.oidc.redirect_url", func(c *Config) { c.Auth.OIDC.RedirectURL = "" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validBase()
			tc.mut(cfg)
			err := Validate(cfg, ComponentAdmin)
			if err == nil {
				t.Fatalf("expected oidc_not_configured for missing %s, got nil", tc.field)
			}
			if !errors.Is(err, ErrOIDCNotConfigured) {
				t.Errorf("error should wrap ErrOIDCNotConfigured, got: %v", err)
			}
			if !strings.Contains(err.Error(), tc.field) {
				t.Errorf("error %q should mention %s", err.Error(), tc.field)
			}
		})
	}
}

// Scenario: 非 admin 组件不强制 OIDC（gateway/worker/cronjobs 无 OIDC 也能过）。
func TestValidate_NonAdminDoesNotRequireOIDC(t *testing.T) {
	for _, c := range []Component{ComponentGateway, ComponentWorker, ComponentCronjobs} {
		cfg := validBase()
		cfg.Auth.OIDC = OIDCConfig{} // 完全清空
		if err := Validate(cfg, c); err != nil {
			t.Errorf("component %s should not require OIDC, got: %v", c, err)
		}
	}
}

// Scenario: OIDC 半配置（client_id 有但 secret/redirect 缺）→ 失败。
func TestValidate_HalfConfiguredOIDCFails(t *testing.T) {
	cfg := validBase()
	cfg.Auth.OIDC.ClientSecret = "" // client_id 还在，secret 缺

	// 即使是非 admin 组件，半配置也应被拒（防 typo）
	err := Validate(cfg, ComponentGateway)
	if err == nil {
		t.Fatal("half-configured OIDC should fail even for non-admin, got nil")
	}
	if !strings.Contains(err.Error(), "client_secret") {
		t.Errorf("error %q should mention client_secret", err.Error())
	}
}

// Scenario: admin/worker 缺 object_store 连接配置 → secret_missing；gateway/cronjobs 不要求。
func TestValidate_ObjectStore(t *testing.T) {
	// admin/worker reject a missing endpoint.
	for _, c := range []Component{ComponentAdmin, ComponentWorker} {
		cfg := validBase()
		cfg.ObjectStore.Endpoint = ""
		err := Validate(cfg, c)
		if err == nil {
			t.Fatalf("component %s should require object_store.endpoint, got nil", c)
		}
		if !errors.Is(err, ErrSecretMissing) {
			t.Errorf("component %s: error should wrap ErrSecretMissing, got: %v", c, err)
		}
		if !strings.Contains(err.Error(), "object_store.endpoint") {
			t.Errorf("component %s: error %q should mention object_store.endpoint", c, err.Error())
		}
	}

	// gateway/cronjobs do NOT require object_store.
	for _, c := range []Component{ComponentGateway, ComponentCronjobs} {
		cfg := validBase()
		cfg.ObjectStore = ObjectStoreConfig{} // fully cleared
		if err := Validate(cfg, c); err != nil {
			t.Errorf("component %s should not require object_store, got: %v", c, err)
		}
	}

	// A fully configured store passes for admin.
	cfg := validBase()
	if err := Validate(cfg, ComponentAdmin); err != nil {
		t.Fatalf("admin with full object_store should pass, got: %v", err)
	}

	// UploadsBucket 单独为空（其他字段保持有效）→ secret_missing，消息含
	// object_store.uploads_bucket。admin/worker 都要求该 bucket（admin 上传
	// 头像、worker 经 SetDefault 填满后不会进入此分支，但校验本身要拦）。
	for _, c := range []Component{ComponentAdmin, ComponentWorker} {
		cfg := validBase()
		cfg.ObjectStore.UploadsBucket = ""
		err := Validate(cfg, c)
		if err == nil {
			t.Fatalf("component %s should require object_store.uploads_bucket, got nil", c)
		}
		if !errors.Is(err, ErrSecretMissing) {
			t.Errorf("component %s: error should wrap ErrSecretMissing, got: %v", c, err)
		}
		if !strings.Contains(err.Error(), "object_store.uploads_bucket") {
			t.Errorf("component %s: error %q should mention object_store.uploads_bucket", c, err.Error())
		}
	}
}

// Scenario: StreamBridge 默认值通过校验（viper 填充默认 → 20/1000/...）。
func TestValidate_StreamBridgeDefaults(t *testing.T) {
	cfg := validBase()
	cfg.StreamBridge = validStreamBridge()
	if err := Validate(cfg, ComponentWorker); err != nil {
		t.Fatalf("default StreamBridge should pass, got: %v", err)
	}
}

// Scenario: StreamBridge 段全零（用户未设且无 viper 默认）→ 启动期拒绝
// （window_ms=0 非法），防裸结构体误用。
func TestValidate_StreamBridgeZeroFails(t *testing.T) {
	cfg := validBase()
	cfg.StreamBridge = StreamBridgeConfig{} // 全零 → window_ms=0 非法
	err := Validate(cfg, ComponentWorker)
	if err == nil {
		t.Fatal("zero StreamBridge (window_ms=0) should be rejected")
	}
	if !strings.Contains(err.Error(), "stream_bridge") {
		t.Errorf("error %q should mention stream_bridge", err.Error())
	}
}

// validStreamBridge returns a StreamBridgeConfig whose values are exactly the
// spec defaults; range tests mutate one field off this baseline.
func validStreamBridge() StreamBridgeConfig {
	return StreamBridgeConfig{
		Backend:   "redis",
		Reconnect: StreamBridgeReconnectCfg{MaxAttempts: 10, BaseDelayMS: 500, MaxDelayMS: 8000},
		Batch:     StreamBridgeBatchCfg{WindowMS: 20, MaxBuffer: 1000},
		Stream:    StreamBridgeStreamCfg{MaxLen: 5000, TTLSeconds: 3600},
	}
}

// Scenario: window_ms 越界（0 或 >200）→ 启动期拒绝。
func TestValidate_StreamBridgeWindowRange(t *testing.T) {
	for _, ms := range []int{0, 201, 5000} {
		cfg := validBase()
		cfg.StreamBridge = validStreamBridge()
		cfg.StreamBridge.Batch.WindowMS = ms
		err := Validate(cfg, ComponentWorker)
		if err == nil {
			t.Errorf("window_ms=%d should be rejected, got nil", ms)
		}
		if !strings.Contains(err.Error(), "stream_bridge") {
			t.Errorf("window_ms=%d error %q should mention stream_bridge", ms, err.Error())
		}
	}
	// 边界值合法：1 和 200。
	for _, ms := range []int{1, 200} {
		cfg := validBase()
		cfg.StreamBridge = validStreamBridge()
		cfg.StreamBridge.Batch.WindowMS = ms
		if err := Validate(cfg, ComponentWorker); err != nil {
			t.Errorf("window_ms=%d should pass, got: %v", ms, err)
		}
	}
}

// Scenario: max_buffer 越界（<10 或 >10000）→ 拒绝。
func TestValidate_StreamBridgeMaxBufferRange(t *testing.T) {
	for _, n := range []int{9, 10001} {
		cfg := validBase()
		cfg.StreamBridge = validStreamBridge()
		cfg.StreamBridge.Batch.MaxBuffer = n
		if err := Validate(cfg, ComponentWorker); err == nil {
			t.Errorf("max_buffer=%d should be rejected, got nil", n)
		}
	}
	for _, n := range []int{10, 10000} {
		cfg := validBase()
		cfg.StreamBridge = validStreamBridge()
		cfg.StreamBridge.Batch.MaxBuffer = n
		if err := Validate(cfg, ComponentWorker); err != nil {
			t.Errorf("max_buffer=%d should pass, got: %v", n, err)
		}
	}
}

// Scenario: gateway.sse.heartbeat_interval_seconds 越界（<1 或 >300）→ 拒绝。
func TestValidate_GatewaySSEHeartbeatRange(t *testing.T) {
	for _, n := range []int{0, 301} {
		cfg := validBase()
		cfg.Gateway.SSE.HeartbeatIntervalSeconds = n
		if err := Validate(cfg, ComponentGateway); err == nil {
			t.Errorf("heartbeat=%d should be rejected, got nil", n)
		}
	}
	for _, n := range []int{1, 300} {
		cfg := validBase()
		cfg.Gateway.SSE.HeartbeatIntervalSeconds = n
		if err := Validate(cfg, ComponentGateway); err != nil {
			t.Errorf("heartbeat=%d should pass, got: %v", n, err)
		}
	}
}

// Scenario: gateway.sse.wait_timeout_seconds 越界 → 拒绝。
func TestValidate_GatewaySSEWaitTimeoutRange(t *testing.T) {
	for _, n := range []int{0, 3601} {
		cfg := validBase()
		cfg.Gateway.SSE.WaitTimeoutSeconds = n
		if err := Validate(cfg, ComponentGateway); err == nil {
			t.Errorf("wait_timeout=%d should be rejected, got nil", n)
		}
	}
}
