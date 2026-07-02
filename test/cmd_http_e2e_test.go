//go:build integration

package test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// parsePgURL2 extracts host/port/db/user/pass from a postgres:// URL so the
// binary under test can be pointed at the ephemeral container via env vars.
func parsePgURL2(raw string) (host, port, db, user, pass string) {
	u, err := url.Parse(raw)
	if err != nil {
		return
	}
	host = u.Hostname()
	port = u.Port()
	db = strings.TrimPrefix(u.Path, "/")
	if u.User != nil {
		user = u.User.Username()
		pass, _ = u.User.Password()
	}
	return
}

// startBinaryWithStores builds a binary, points it at ephemeral PG/Redis via env
// vars, starts it, and returns its process once the HTTP listener is up. The
// caller kills it (deferred) when done.
func startBinaryWithStores(t *testing.T, name, addr string, env []string) *exec.Cmd {
	t.Helper()
	bin := buildBinary(t, name)

	cmd := exec.CommandContext(context.Background(), bin)
	cmd.Dir = projectRoot(t)
	cmd.Env = append(os.Environ(), env...)
	cmd.Env = append(cmd.Env,
		"PHEROMONEAI_HTTP_GATEWAY_ADDR="+addr,
		"PHEROMONEAI_HTTP_ADMIN_ADDR="+addr,
	)
	// admin/gateway need a JWT secret + AES key to clear Validate and OpenCrypto
	// (add-crypto-and-jwt-utilities). worker only needs the AES key; injecting
	// both is harmless for it.
	cmd.Env = append(cmd.Env, cryptoEnvExtras...)

	var out safeBuffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", name, err)
	}

	deadline := time.Now().Add(20 * time.Second)
	dialer := net.Dialer{Timeout: 100 * time.Millisecond}
	for time.Now().Before(deadline) {
		if conn, err := dialer.DialContext(context.Background(), "tcp", addr); err == nil {
			_ = conn.Close()
			return cmd
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	t.Fatalf("%s did not start listening on %s; output:\n%s", name, addr, out.String())
	return nil
}

// Scenario: gateway binary 连真实 PG/Redis → /ready 与 /health 均返回 200。
// 验证 cmd/gateway main.go 的完整装配链：config → OpenStores → httpserver.New → Run。
func TestGatewayReadyProbeE2E(t *testing.T) {
	ctx := context.Background()
	pgH := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, pgH.ConnString)
	redisH := dbtest.NewRedis(ctx, t)

	host, port, db, user, pass := parsePgURL2(pgH.ConnString)
	addr := freePort(t)
	env := []string{
		"PHEROMONEAI_ENV=development",
		"PHEROMONEAI_DATABASE_HOST=" + host,
		"PHEROMONEAI_DATABASE_PORT=" + port,
		"PHEROMONEAI_DATABASE_NAME=" + db,
		"PHEROMONEAI_DATABASE_USER=" + user,
		"PHEROMONEAI_DATABASE_PASSWORD=" + pass,
		"PHEROMONEAI_DATABASE_SSLMODE=disable",
		"PHEROMONEAI_REDIS_URL=" + redisH.URL,
		"PHEROMONEAI_HTTP_GATEWAY_ADDR=" + addr,
	}

	cmd := startBinaryWithStores(t, "gateway", addr, env)
	defer func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	}()

	base := "http://" + addr
	if code := httpGetStatus(t, base+"/health"); code != http.StatusOK {
		t.Errorf("/health = %d, want 200", code)
	}
	if code := httpGetStatus(t, base+"/ready"); code != http.StatusOK {
		t.Errorf("/ready = %d, want 200 (PG+Redis up)", code)
	}
}

func freePort(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

func httpGetStatus(t *testing.T, url string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("new request %s: %v", url, err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode
}
