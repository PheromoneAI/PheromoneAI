package eval

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(&discardWriter{}, &slog.HandlerOptions{Level: slog.LevelWarn}))
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

func TestResetMockMCPServers_AllSucceed(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/reset" || r.Method != http.MethodPost {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	errs := ResetMockMCPServers(context.Background(), []string{srv.URL, srv.URL}, testLogger())
	if len(errs) != 0 {
		t.Fatalf("expected no errors, got %v", errs)
	}
	if hits != 2 {
		t.Fatalf("expected 2 resets, got %d", hits)
	}
}

func TestResetMockMCPServers_PartialFailureContinues(t *testing.T) {
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer good.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer bad.Close()

	errs := ResetMockMCPServers(context.Background(), []string{bad.URL, good.URL}, testLogger())
	if len(errs) != 1 {
		t.Fatalf("expected 1 error (bad server), got %d: %v", len(errs), errs)
	}
}

func TestResetMockMCPServers_EmptyListSkips(t *testing.T) {
	errs := ResetMockMCPServers(context.Background(), nil, testLogger())
	if len(errs) != 0 {
		t.Fatalf("nil list should skip with no errors, got %v", errs)
	}
	errs = ResetMockMCPServers(context.Background(), []string{}, testLogger())
	if len(errs) != 0 {
		t.Fatalf("empty list should skip with no errors, got %v", errs)
	}
}

func TestResetMockMCPServers_RunsConcurrently(t *testing.T) {
	// Each server sleeps 100ms; 3 of them in parallel must finish well under
	// 3*100ms (serial would be ~300ms).
	var started int32
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&started, 1)
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer slow.Close()

	start := time.Now()
	errs := ResetMockMCPServers(context.Background(), []string{slow.URL, slow.URL, slow.URL}, testLogger())
	elapsed := time.Since(start)
	if len(errs) != 0 {
		t.Fatalf("expected no errors, got %v", errs)
	}
	if elapsed >= 250*time.Millisecond {
		t.Fatalf("resets were not concurrent: took %v (expected ~100ms)", elapsed)
	}
}

func TestResetMockMCPServers_UnreachableServerIsError(t *testing.T) {
	// Use a port that's almost certainly closed.
	errs := ResetMockMCPServers(context.Background(), []string{"http://127.0.0.1:1"}, testLogger())
	if len(errs) == 0 {
		t.Fatal("expected an error for unreachable server")
	}
}

func TestResetMockMCPServers_HeadersSent(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	errs := ResetMockMCPServersWithConfig(context.Background(),
		[]MockMCPServer{{URL: srv.URL, Headers: map[string]string{"Authorization": "Bearer x"}}},
		testLogger())
	if len(errs) != 0 {
		t.Fatalf("expected no errors, got %v", errs)
	}
	if gotAuth != "Bearer x" {
		t.Fatalf("header not forwarded: got %q", gotAuth)
	}
}

func TestResetMockMCPServers_RespectsContextCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	errs := ResetMockMCPServers(ctx, []string{srv.URL}, testLogger())
	if len(errs) == 0 {
		t.Fatal("expected error on cancelled context")
	}
}
