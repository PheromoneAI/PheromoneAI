package web

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Scenario: 目标是 127.0.0.1（loopback）→ fetch_url_blocked。
func TestFetchURL_BlocksLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("internal"))
	}))
	defer srv.Close()

	tool := &fetchTool{}
	_, err := tool.Invoke(context.Background(), map[string]any{"url": srv.URL})
	if !errors.Is(err, ErrFetchURLBlocked) {
		t.Fatalf("err = %v, want ErrFetchURLBlocked for loopback", err)
	}
}

// Scenario: 非 http(s) URL → ErrFetchURLInvalid。
func TestFetchURL_InvalidScheme(t *testing.T) {
	tool := &fetchTool{}
	_, err := tool.Invoke(context.Background(), map[string]any{"url": "ftp://example.com"})
	if !errors.Is(err, ErrFetchURLInvalid) {
		t.Fatalf("err = %v, want ErrFetchURLInvalid", err)
	}
	_, err = tool.Invoke(context.Background(), map[string]any{"url": "not a url"})
	if !errors.Is(err, ErrFetchURLInvalid) {
		t.Fatalf("err = %v, want ErrFetchURLInvalid for garbage", err)
	}
}

// Scenario: isAllowedIP 拒绝私有/loopback/link-local/metadata。
func TestIsAllowedIP(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1",
		"169.254.169.254", "0.0.0.0", "::1", "fc00::1", "fe80::1",
	}
	for _, ip := range blocked {
		if isAllowedIP(net.ParseIP(ip)) {
			t.Errorf("isAllowedIP(%s) = true, want false", ip)
		}
	}
	allowed := []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111"}
	for _, ip := range allowed {
		if !isAllowedIP(net.ParseIP(ip)) {
			t.Errorf("isAllowedIP(%s) = false, want true", ip)
		}
	}
}

// Scenario: SSRF guard takes precedence over truncation — a loopback URL with a
// max_length cap is blocked, not fetched.
func TestFetchURL_LoopbackBlockedBeforeTruncation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(strings.Repeat("a", 20000)))
	}))
	defer srv.Close()
	tool := &fetchTool{}
	_, err := tool.Invoke(context.Background(), map[string]any{"url": srv.URL, "max_length": 100})
	if !errors.Is(err, ErrFetchURLBlocked) {
		t.Fatalf("err = %v, want ErrFetchURLBlocked (loopback takes precedence)", err)
	}
}

// Scenario: safeDialContext rejects a hostname that resolves only to loopback.
// httptest.Server binds 127.0.0.1, so its URL's host resolves to a blocked IP.
func TestSafeDialContext_BlockedHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()
	host := srv.Listener.Addr().String()
	_, err := safeDialContext(context.Background(), "tcp", host)
	if !errors.Is(err, ErrFetchURLBlocked) {
		t.Fatalf("err = %v, want ErrFetchURLBlocked for loopback host", err)
	}
}
