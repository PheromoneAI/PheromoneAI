package config

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/afero"
)

// writeYAML writes a YAML file into fsys at path.
func writeYAML(t *testing.T, fsys afero.Fs, path, content string) {
	t.Helper()
	if err := fsys.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := afero.WriteFile(fsys, path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

const defaultYAML = `
app:
  name: PheromoneAI
  env: dev
http:
  admin:
    addr: ":8080"
  gateway:
    addr: ":8081"
logging:
  level: info
  format: json
  output: stdout
worker:
  concurrency: 4
  probe_addr: ":8090"
`

const productionYAML = `
app:
  env: production
http:
  gateway:
    addr: ":8081"
logging:
  level: info
`

func newMemFS(t *testing.T) afero.Fs {
	t.Helper()
	fsys := afero.NewMemMapFs()
	writeYAML(t, fsys, "configs/default.yaml", defaultYAML)
	return fsys
}

// Scenario: 默认加载 — 未指定 --config 且 PHEROMONEAI_ENV 未设，加载 default.yaml。
func TestLoad_DefaultOnly(t *testing.T) {
	t.Setenv(EnvEnvVar, "")
	fsys := newMemFS(t)

	cfg, err := Load(ComponentGateway, "", fsys)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.App.Name != "PheromoneAI" {
		t.Errorf("app.name = %q, want PheromoneAI", cfg.App.Name)
	}
	if cfg.Logging.Level != "info" {
		t.Errorf("logging.level = %q, want info", cfg.Logging.Level)
	}
	if cfg.App.Component != "gateway" {
		t.Errorf("app.component = %q, want gateway", cfg.App.Component)
	}
}

// Scenario: 按环境覆盖 — PHEROMONEAI_ENV=production 先 default 再 production 合并。
func TestLoad_EnvOverlay(t *testing.T) {
	t.Setenv(EnvEnvVar, "production")
	fsys := newMemFS(t)
	writeYAML(t, fsys, "configs/production.yaml", productionYAML)

	cfg, err := Load(ComponentGateway, "", fsys)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	// Overlaid value wins.
	if cfg.HTTP.Gateway.Addr != ":8081" {
		t.Errorf("http.gateway.addr = %q, want :8081 (from production.yaml)", cfg.HTTP.Gateway.Addr)
	}
	// Non-overlaid default survives.
	if cfg.Logging.Format != "json" {
		t.Errorf("logging.format = %q, want json (from default.yaml)", cfg.Logging.Format)
	}
	if cfg.App.Env != "production" {
		t.Errorf("app.env = %q, want production", cfg.App.Env)
	}
}

// Scenario: env overlay 文件不存在 → 错误消息含期望路径。
func TestLoad_EnvOverlayMissing(t *testing.T) {
	t.Setenv(EnvEnvVar, "staging")
	fsys := newMemFS(t)

	_, err := Load(ComponentGateway, "", fsys)
	if err == nil {
		t.Fatal("expected error for missing staging.yaml, got nil")
	}
	if !strings.Contains(err.Error(), "staging.yaml") {
		t.Errorf("error %q should mention staging.yaml", err.Error())
	}
}

// Scenario: StreamBridge 默认值由 viper setDefaults 填充（default.yaml 不含该段）。
func TestLoad_StreamBridgeDefaults(t *testing.T) {
	t.Setenv(EnvEnvVar, "")
	fsys := newMemFS(t)

	cfg, err := Load(ComponentGateway, "", fsys)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.StreamBridge.Backend != "redis" {
		t.Errorf("stream_bridge.backend = %q, want redis", cfg.StreamBridge.Backend)
	}
	if cfg.StreamBridge.Batch.WindowMS != 20 {
		t.Errorf("stream_bridge.batch.window_ms = %d, want 20", cfg.StreamBridge.Batch.WindowMS)
	}
	if cfg.StreamBridge.Batch.MaxBuffer != 1000 {
		t.Errorf("stream_bridge.batch.max_buffer = %d, want 1000", cfg.StreamBridge.Batch.MaxBuffer)
	}
	if cfg.StreamBridge.Stream.MaxLen != 5000 {
		t.Errorf("stream_bridge.stream.maxlen = %d, want 5000", cfg.StreamBridge.Stream.MaxLen)
	}
	if cfg.StreamBridge.Stream.TTLSeconds != 3600 {
		t.Errorf("stream_bridge.stream.ttl_seconds = %d, want 3600", cfg.StreamBridge.Stream.TTLSeconds)
	}
}

// Scenario: env vars 覆盖 — PHEROMONEAI_DATABASE_HOST 覆盖 YAML。
func TestLoad_EnvVarOverride(t *testing.T) {
	t.Setenv(EnvEnvVar, "")
	t.Setenv("PHEROMONEAI_DATABASE_HOST", "db.example.com")
	fsys := newMemFS(t)

	cfg, err := Load(ComponentGateway, "", fsys)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Database.Host != "db.example.com" {
		t.Errorf("database.host = %q, want db.example.com", cfg.Database.Host)
	}
}

// Scenario: uploads_bucket 默认值由 viper setDefaults 填充（default.yaml 不含
// object_store 段时也生效），且可被 env PHEROMONEAI_OBJECT_STORE_UPLOADS_BUCKET 覆盖。
func TestLoad_UploadsBucketDefaultAndEnv(t *testing.T) {
	t.Setenv(EnvEnvVar, "")
	fsys := newMemFS(t)

	// 默认值：pheromoneai-uploads。
	cfg, err := Load(ComponentGateway, "", fsys)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ObjectStore.Bucket != "pheromoneai-skills" {
		t.Errorf("object_store.bucket = %q, want pheromoneai-skills", cfg.ObjectStore.Bucket)
	}
	if cfg.ObjectStore.UploadsBucket != "pheromoneai-uploads" {
		t.Errorf("object_store.uploads_bucket = %q, want pheromoneai-uploads", cfg.ObjectStore.UploadsBucket)
	}

	// Env 覆盖。
	t.Setenv("PHEROMONEAI_OBJECT_STORE_UPLOADS_BUCKET", "custom-uploads")
	cfg2, err := Load(ComponentGateway, "", fsys)
	if err != nil {
		t.Fatalf("Load with env: %v", err)
	}
	if cfg2.ObjectStore.UploadsBucket != "custom-uploads" {
		t.Errorf("object_store.uploads_bucket = %q, want custom-uploads (from env)", cfg2.ObjectStore.UploadsBucket)
	}
}

// Scenario: CLI flag 最高优先级 — --config 替换 YAML base，env 仍可叠加。
func TestLoad_CLIConfigPath(t *testing.T) {
	t.Setenv(EnvEnvVar, "")
	t.Setenv("PHEROMONEAI_DATABASE_HOST", "from-env")
	fsys := newMemFS(t)
	writeYAML(t, fsys, "/etc/pheromoneai/gw.yaml", `
app:
  name: from-cli
http:
  gateway:
    addr: ":9999"
logging:
  level: debug
  format: text
`)

	cfg, err := Load(ComponentGateway, "/etc/pheromoneai/gw.yaml", fsys)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	// CLI file is the base.
	if cfg.App.Name != "from-cli" {
		t.Errorf("app.name = %q, want from-cli", cfg.App.Name)
	}
	if cfg.HTTP.Gateway.Addr != ":9999" {
		t.Errorf("http.gateway.addr = %q, want :9999", cfg.HTTP.Gateway.Addr)
	}
	// Env var still overlays on top of the CLI file.
	if cfg.Database.Host != "from-env" {
		t.Errorf("database.host = %q, want from-env", cfg.Database.Host)
	}
}

// Scenario: default.yaml 不存在 → 错误消息含期望路径。
func TestLoad_DefaultMissing(t *testing.T) {
	t.Setenv(EnvEnvVar, "")
	fsys := afero.NewMemMapFs() // empty

	_, err := Load(ComponentGateway, "", fsys)
	if err == nil {
		t.Fatal("expected error for missing default.yaml, got nil")
	}
	if !strings.Contains(err.Error(), "default.yaml") {
		t.Errorf("error %q should mention default.yaml", err.Error())
	}
}

// Scenario: YAML 中误写敏感字段 → 不阻止启动（这里仅验证不报错；WARN 走 stderr）。
func TestLoad_YAMLSecretDoesNotBlock(t *testing.T) {
	t.Setenv(EnvEnvVar, "")
	fsys := afero.NewMemMapFs()
	writeYAML(t, fsys, "configs/default.yaml", `
app:
  name: PheromoneAI
http:
  admin:
    addr: ":8080"
logging:
  level: info
  format: json
database:
  password: "should-not-block"
`)

	cfg, err := Load(ComponentGateway, "", fsys)
	if err != nil {
		t.Fatalf("Load should not fail on YAML secret, got: %v", err)
	}
	// The value is still decoded (we warn, we don't strip).
	if cfg.Database.Password != "should-not-block" {
		t.Errorf("database.password = %q, want should-not-block", cfg.Database.Password)
	}
}

func TestIsSecretKey(t *testing.T) {
	cases := map[string]bool{
		"password":          true,
		"db_password":       true,
		"api_key":           true,
		"apikey":            true,
		"access_token":      true,
		"refresh_token":     true,
		"jwt_secret":        true,
		"host":              false,
		"port":              false,
		"user":              false,
		"tokenization_mode": true, // substring match
	}
	for key, want := range cases {
		if got := isSecretKey(key); got != want {
			t.Errorf("isSecretKey(%q) = %v, want %v", key, got, want)
		}
	}
}
