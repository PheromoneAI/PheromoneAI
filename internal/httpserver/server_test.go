package httpserver

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/config"
)

// freeAddr returns ":0"-bound listener's address then closes it, yielding a
// likely-free port for a test server. There is a small race window between
// close and rebind, acceptable for tests.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

func testInstanceCfg(addr string) config.HTTPInstanceConfig {
	return config.HTTPInstanceConfig{
		Addr:            addr,
		ReadTimeout:     5 * time.Second,
		WriteTimeout:    5 * time.Second,
		IdleTimeout:     5 * time.Second,
		ShutdownTimeout: 2 * time.Second,
		MaxHeaderBytes:  1 << 20,
		MaxBodyBytes:    1 << 20,
		CORS: config.CORSConfig{
			AllowedOrigins: []string{"*"},
			AllowedMethods: []string{"GET", "POST", "OPTIONS"},
			AllowedHeaders: []string{"Content-Type"},
		},
	}
}

// Scenario: Server 启动后 /health 可达，ctx 取消后优雅退出。
func TestServer_LifecycleAndHealth(t *testing.T) {
	addr := freeAddr(t)
	s := New(Admin, testInstanceCfg(addr), "dev", Deps{}, nil)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()

	// Wait until the server is accepting connections.
	if !waitReady(addr, 2*time.Second) {
		cancel()
		t.Fatalf("server did not become ready on %s", addr)
	}

	if code := getStatus(t, fmt.Sprintf("http://%s/health", addr)); code != http.StatusOK {
		cancel()
		t.Errorf("/health status = %d, want 200", code)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server did not shut down within 3s")
	}
}

// Scenario: admin 与 gateway 各起一个 server，端口隔离，业务路由各自可挂。
func TestServer_AdminGatewayIsolation(t *testing.T) {
	adminAddr := freeAddr(t)
	gwAddr := freeAddr(t)

	var adminHits, gwHits atomic.Int32
	adminSrv := New(Admin, testInstanceCfg(adminAddr), "dev", Deps{}, func(s *Server, g *gin.RouterGroup) {
		g.GET("/api/admin-only", func(c *gin.Context) { adminHits.Add(1); c.Status(200) })
	})
	gwSrv := New(Gateway, testInstanceCfg(gwAddr), "dev", Deps{}, func(s *Server, g *gin.RouterGroup) {
		g.GET("/api/v1/gateway-only", func(c *gin.Context) { gwHits.Add(1); c.Status(200) })
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go adminSrv.Run(ctx)
	go gwSrv.Run(ctx)

	if !waitReady(adminAddr, 2*time.Second) || !waitReady(gwAddr, 2*time.Second) {
		t.Fatal("servers did not become ready")
	}

	// admin route reachable on admin, NOT on gateway.
	mustGet(t, fmt.Sprintf("http://%s/api/admin-only", adminAddr))
	if got := adminHits.Load(); got != 1 {
		t.Errorf("admin hits = %d, want 1", got)
	}
	if code := get(t, fmt.Sprintf("http://%s/api/admin-only", gwAddr)); code != http.StatusNotFound {
		t.Errorf("admin route on gateway = %d, want 404 (isolation)", code)
	}

	// gateway route reachable on gateway, NOT on admin.
	mustGet(t, fmt.Sprintf("http://%s/api/v1/gateway-only", gwAddr))
	if got := gwHits.Load(); got != 1 {
		t.Errorf("gateway hits = %d, want 1", got)
	}
	if code := get(t, fmt.Sprintf("http://%s/api/v1/gateway-only", adminAddr)); code != http.StatusNotFound {
		t.Errorf("gateway route on admin = %d, want 404 (isolation)", code)
	}
}

// Scenario: mount=nil → 仅有通用路由，业务路由 404。
func TestServer_NilMountOnlyCommonRoutes(t *testing.T) {
	addr := freeAddr(t)
	s := New(Gateway, testInstanceCfg(addr), "dev", Deps{}, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	if !waitReady(addr, 2*time.Second) {
		t.Fatal("server did not become ready")
	}

	if code := get(t, fmt.Sprintf("http://%s/health", addr)); code != http.StatusOK {
		t.Errorf("/health = %d, want 200", code)
	}
	if code := get(t, fmt.Sprintf("http://%s/api/v1/anything", addr)); code != http.StatusNotFound {
		t.Errorf("business route = %d, want 404 (no mount)", code)
	}
}

// waitReady polls addr until a TCP connection succeeds or deadline elapses.
func waitReady(addr string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	dialer := net.Dialer{Timeout: 100 * time.Millisecond}
	for time.Now().Before(deadline) {
		conn, err := dialer.DialContext(context.Background(), "tcp", addr)
		if err == nil {
			_ = conn.Close()
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func mustGet(t *testing.T, url string) {
	t.Helper()
	code := getStatus(t, url)
	if code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200", url, code)
	}
}

func get(t *testing.T, url string) int {
	t.Helper()
	return getStatus(t, url)
}

// getStatus issues a context-aware GET and returns the response status.
func getStatus(t *testing.T, url string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("new request %s: %v", url, err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	resp.Body.Close()
	return resp.StatusCode
}
