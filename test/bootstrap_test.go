// Package test holds end-to-end integration tests that exercise the compiled
// binaries. These run the actual cmd/* mains against on-disk configs and
// assert the spec's startup contract (banner fields, exit code 2 on bad
// config, env-var override).
package test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// safeBuffer is a concurrency-safe bytes.Buffer. exec writes stdout/stderr to
// it from an internal goroutine while the test polls it from the main goroutine.
type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// buildBinary builds the named cmd into a temp dir and returns its path.
// Skips the test if the build fails.
func buildBinary(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	binPath := filepath.Join(dir, "pheromoneai-"+name)
	cmd := exec.CommandContext(context.Background(), "go", "build", "-o", binPath, "./cmd/"+name)
	cmd.Dir = projectRoot(t)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", name, err, out)
	}
	return binPath
}

func projectRoot(t *testing.T) string {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// test/ lives under the project root.
	return filepath.Dir(root)
}

// startAndCaptureBanner starts cmd, waits up to 2s for the "starting" banner to
// appear on stdout/stderr, then kills the process and returns the captured
// output. The binaries have no HTTP server yet, so they block after the banner;
// we must kill them.
func startAndCaptureBanner(t *testing.T, cmd *exec.Cmd) string {
	t.Helper()
	var out safeBuffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(out.String(), `"msg":"starting"`) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	return out.String()
}

// cryptoEnvExtras are the env vars a JWT-domain binary (admin/gateway) needs to
// clear Validate since add-crypto-and-jwt-utilities: a >=32-char JWT secret and
// a base64(32-byte) AES key. Tests that only assert the startup banner (which
// prints before any PG/Redis dial) still must pass Validate, so they inject
// these. Values are non-secret test fixtures.
var cryptoEnvExtras = []string{
	"PHEROMONEAI_JWT_SECRET=test-jwt-secret-0123456789abcdef0123456789",
	"PHEROMONEAI_CRYPTO_ENCRYPTION_KEY=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", // base64(32 zero bytes)
}

// Scenario: 启动 banner — 正常启动输出含 service/version/env/pid 的 INFO 日志。
func TestStartupBanner(t *testing.T) {
	bin := buildBinary(t, "gateway")

	cmd := exec.CommandContext(context.Background(), bin)
	cmd.Dir = projectRoot(t) // so configs/default.yaml is found
	cmd.Env = append(os.Environ(), cryptoEnvExtras...)
	captured := startAndCaptureBanner(t, cmd)

	line := strings.TrimSpace(captured)
	if line == "" {
		t.Fatal("no banner output")
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		t.Fatalf("banner not JSON: %q: %v", line, err)
	}
	for _, key := range []string{"service", "version", "env", "pid", "msg"} {
		if _, ok := m[key]; !ok {
			t.Errorf("banner missing field %q: %s", key, line)
		}
	}
	if m["service"] != "pheromoneai-gateway" {
		t.Errorf("service = %v, want pheromoneai-gateway", m["service"])
	}
	if m["msg"] != "starting" {
		t.Errorf("msg = %v, want starting", m["msg"])
	}
}

// Scenario: 必填字段缺失 → exit code 2。
func TestExitCodeOnMissingRequired(t *testing.T) {
	bin := buildBinary(t, "gateway")

	cfg := filepath.Join(t.TempDir(), "bad.yaml")
	// app.name omitted on purpose.
	if err := os.WriteFile(cfg, []byte(`
app:
  env: dev
http:
  port: 8080
logging:
  level: info
  format: json
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(context.Background(), bin, "--config", cfg)
	cmd.Dir = projectRoot(t)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected non-zero exit, got nil. output: %s", out)
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if exitErr.ExitCode() != 2 {
			t.Errorf("exit code = %d, want 2", exitErr.ExitCode())
		}
	}
	if !strings.Contains(string(out), "app.name") {
		t.Errorf("output should mention app.name: %s", out)
	}
}

// Scenario: component 差异化校验 — worker 缺 concurrency → exit 2。
// DB/Redis 段补齐以满足 bootstrap-postgres-and-redis 的必填校验，使 Validate
// 能走到 worker.concurrency 这条 component 专属规则。
func TestWorkerRequiresConcurrency(t *testing.T) {
	bin := buildBinary(t, "worker")

	cfg := filepath.Join(t.TempDir(), "no-concurrency.yaml")
	if err := os.WriteFile(cfg, []byte(`
app:
  name: pheromoneai
  env: dev
database:
  host: localhost
  name: pheromoneai
  user: pheromoneai
redis:
  url: redis://localhost:6379/0
logging:
  level: info
  format: json
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(context.Background(), bin, "--config", cfg)
	cmd.Dir = projectRoot(t)
	cmd.Env = append(os.Environ(), "PHEROMONEAI_WORKER_CONCURRENCY=0")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected non-zero exit, got nil. output: %s", out)
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if exitErr.ExitCode() != 2 {
			t.Errorf("exit code = %d, want 2", exitErr.ExitCode())
		}
	}
	if !strings.Contains(string(out), "worker.concurrency") {
		t.Errorf("output should mention worker.concurrency: %s", out)
	}
}

// Scenario: env var 覆盖 — PHEROMONEAI_DATABASE_HOST 注入到加载后的配置。
// 间接验证：用 --config 指定一个文件，env 覆盖 database.host，进程能打印启动
// banner（banner 在 PG/Redis 连接之前输出，故无需真实 DB 即可观测）。
func TestEnvVarOverrideAllowsStartup(t *testing.T) {
	bin := buildBinary(t, "gateway")

	cfg := filepath.Join(t.TempDir(), "minimal.yaml")
	if err := os.WriteFile(cfg, []byte(`
app:
  name: pheromoneai
http:
  port: 8080
database:
  name: pheromoneai
  user: pheromoneai
redis:
  url: redis://localhost:6379/0
logging:
  level: info
  format: json
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(context.Background(), bin, "--config", cfg)
	cmd.Dir = projectRoot(t)
	cmd.Env = append(os.Environ(), append(cryptoEnvExtras, "PHEROMONEAI_DATABASE_HOST=db.from.env")...)
	captured := startAndCaptureBanner(t, cmd)

	if !strings.Contains(captured, `"msg":"starting"`) {
		t.Errorf("expected startup banner, got: %s", captured)
	}
}
