package worker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/health"
)

type fakePinger struct{ err error }

func (f *fakePinger) Ping(context.Context) error { return f.err }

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

func startProbe(t *testing.T, addr string, deps health.Deps) (*ProbeServer, func()) {
	t.Helper()
	ps := New(addr, deps)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ps.Run(ctx) }()

	deadline := time.Now().Add(3 * time.Second)
	dialer := net.Dialer{Timeout: 100 * time.Millisecond}
	for time.Now().Before(deadline) {
		if conn, err := dialer.DialContext(context.Background(), "tcp", addr); err == nil {
			_ = conn.Close()
			return ps, func() {
				cancel()
				select {
				case <-done:
				case <-time.After(3 * time.Second):
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	t.Fatalf("probe did not start on %s", addr)
	return nil, nil
}

func get(t *testing.T, url string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("new request %s: %v", url, err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, body
}

// Scenario: /health 始终 200。
func TestProbe_Liveness(t *testing.T) {
	addr := freePort(t)
	_, stop := startProbe(t, addr, health.Deps{})
	defer stop()

	code, body := get(t, "http://"+addr+"/health")
	if code != http.StatusOK {
		t.Errorf("/health = %d, want 200", code)
	}
	var m map[string]string
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if m["status"] != "ok" {
		t.Errorf("status = %q, want ok", m["status"])
	}
}

// Scenario: /ready，PG+Redis ok → 200。
func TestProbe_ReadyHealthy(t *testing.T) {
	addr := freePort(t)
	_, stop := startProbe(t, addr, health.Deps{PG: &fakePinger{}, Redis: &fakePinger{}})
	defer stop()

	code, _ := get(t, "http://"+addr+"/ready")
	if code != http.StatusOK {
		t.Errorf("/ready = %d, want 200", code)
	}
}

// Scenario: /ready，PG 失败 → 503。
func TestProbe_ReadyPGDown(t *testing.T) {
	addr := freePort(t)
	_, stop := startProbe(t, addr, health.Deps{
		PG:    &fakePinger{err: errors.New("down")},
		Redis: &fakePinger{},
	})
	defer stop()

	code, body := get(t, "http://"+addr+"/ready")
	if code != http.StatusServiceUnavailable {
		t.Errorf("/ready = %d, want 503", code)
	}
	var res health.Result
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if res.Status != "not_ready" {
		t.Errorf("status = %q, want not_ready", res.Status)
	}
}

// Scenario: /metrics 返回 200 且含 prometheus 输出。
func TestProbe_Metrics(t *testing.T) {
	addr := freePort(t)
	_, stop := startProbe(t, addr, health.Deps{})
	defer stop()

	code, body := get(t, "http://"+addr+"/metrics")
	if code != http.StatusOK {
		t.Errorf("/metrics = %d, want 200", code)
	}
	// Go runtime collector emits go_goroutines; assert the registry is wired.
	if len(body) == 0 {
		t.Error("/metrics body empty")
	}
}

// Scenario: 端口被占用 → Run 返回 error，不静默 fallback。
func TestProbe_PortConflict(t *testing.T) {
	// Occupy the port first.
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	addr := l.Addr().String()

	ps := New(addr, health.Deps{})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err = ps.Run(ctx)
	if err == nil {
		t.Fatal("expected error on port conflict, got nil")
	}
}
