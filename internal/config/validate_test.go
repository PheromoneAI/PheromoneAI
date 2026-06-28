package config

import (
	"errors"
	"strings"
	"testing"
)

func validBase() *Config {
	return &Config{
		App:     AppConfig{Name: "agentmesh", Env: "dev"},
		Logging: LoggingConfig{Level: "info", Format: "json"},
		HTTP: HTTPConfig{
			Admin:   HTTPInstanceConfig{Addr: ":8080"},
			Gateway: HTTPInstanceConfig{Addr: ":8081"},
		},
		Worker: WorkerConfig{Concurrency: 4, ProbeAddr: ":8090"},
		Database: DatabaseConfig{
			Host:    "localhost",
			Port:    5432,
			Name:    "agentmesh",
			User:    "agentmesh",
			SSLMode: "prefer",
		},
		Redis: RedisConfig{URL: "redis://localhost:6379/0"},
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
	cfg.HTTP.Admin.CORS.AllowedOrigins = []string{"https://agentmesh.example.com"}
	cfg.HTTP.Gateway.CORS.AllowedOrigins = []string{"https://api.agentmesh.example.com"}

	if err := Validate(cfg, ComponentGateway); err != nil {
		t.Fatalf("production should allow specific origins, got: %v", err)
	}
}
