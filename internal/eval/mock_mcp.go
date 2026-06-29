package eval

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

// MockMCPServer is one configured mock MCP server to reset before an eval run.
type MockMCPServer struct {
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
}

// mockResetTimeout caps a single /reset call so a hung mock server can't stall
// the whole eval run.
const mockResetTimeout = 10 * time.Second

// ResetMockMCPServers concurrently POSTs /reset to each plain-URL mock MCP
// server. A failure on any server is logged WARN and collected; it does NOT
// abort the eval (mock state is the eval's own responsibility). Returns the
// per-server errors (empty if all succeeded or the list was empty).
func ResetMockMCPServers(ctx context.Context, urls []string, logger *slog.Logger) []error {
	servers := make([]MockMCPServer, len(urls))
	for i, u := range urls {
		servers[i] = MockMCPServer{URL: u}
	}
	return ResetMockMCPServersWithConfig(ctx, servers, logger)
}

// ResetMockMCPServersWithConfig is the header-aware variant.
func ResetMockMCPServersWithConfig(ctx context.Context, servers []MockMCPServer, logger *slog.Logger) []error {
	if len(servers) == 0 {
		return nil
	}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for _, s := range servers {
		wg.Add(1)
		go func(srv MockMCPServer) {
			defer wg.Done()
			if err := resetOne(ctx, srv); err != nil {
				logger.Warn("mock_mcp_reset_failed", "url", srv.URL, "error", err)
				mu.Lock()
				errs = append(errs, fmt.Errorf("%s: %w", srv.URL, err))
				mu.Unlock()
			}
		}(s)
	}
	wg.Wait()
	return errs
}

func resetOne(ctx context.Context, srv MockMCPServer) error {
	resetURL := strings.TrimRight(srv.URL, "/") + "/reset"
	reqCtx, cancel := context.WithTimeout(ctx, mockResetTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, resetURL, nil)
	if err != nil {
		return err
	}
	for k, v := range srv.Headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("reset returned status %d", resp.StatusCode)
	}
	return nil
}
