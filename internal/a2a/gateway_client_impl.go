package a2a

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	redislib "github.com/redis/go-redis/v9"
)

// GatewayClient is the production A2AGateway: it calls the Gateway's /a2a/*
// HTTP endpoints (with the per-run Service Token) and SUBSCRIBEs to Redis
// run:{task_id}:status for the synchronous wait. The Worker constructs one per
// process (shared across runs) with the gateway base URL + the shared Redis
// client + an injectable *http.Client (tests substitute a mock transport).
type GatewayClient struct {
	baseURL    string // gateway external base, e.g. "http://gateway:8081"
	redis      *redislib.Client
	httpc      *http.Client
	statusWait func(ctx context.Context, taskID string, timeout time.Duration) (string, error) // injectable for tests
}

// GatewayClientConfig carries the GatewayClient's dependencies.
type GatewayClientConfig struct {
	BaseURL string
	Redis   *redislib.Client
	// HTTPClient defaults to http.DefaultClient. Tests inject one with a mock
	// transport to avoid real network calls.
	HTTPClient *http.Client
}

// NewGatewayClient builds a production A2AGateway. baseURL is the gateway's
// external base (no trailing slash). redis is the shared go-redis client (the
// same one streambridge uses) for the synchronous wait SUBSCRIBE.
func NewGatewayClient(cfg GatewayClientConfig) *GatewayClient {
	g := &GatewayClient{
		baseURL: trimTrailingSlash(cfg.BaseURL),
		redis:   cfg.Redis,
		httpc:   cfg.HTTPClient,
	}
	if g.httpc == nil {
		g.httpc = http.DefaultClient
	}
	g.statusWait = g.defaultWaitStatus
	return g
}

// SendTask POSTs /a2a/tasks/send with the X-Service-Token header.
func (g *GatewayClient) SendTask(ctx context.Context, req SendTaskRequest) (SendTaskResponse, error) {
	body := map[string]any{
		"agent_id":  req.TargetAgentID,
		"message":   req.Message,
		"wait_mode": req.WaitMode,
	}
	if req.SessionID != "" {
		body["session_id"] = req.SessionID
	}
	if req.WebhookURL != "" {
		body["webhook_url"] = req.WebhookURL
	}
	if req.CallerRunID != "" {
		body["caller_run_id"] = req.CallerRunID
	}
	var resp SendTaskResponse
	if err := g.doJSON(ctx, http.MethodPost, "/a2a/tasks/send", req.ServiceToken, body, &resp); err != nil {
		return SendTaskResponse{}, err
	}
	return resp, nil
}

// GetTask POSTs /a2a/tasks/get to read a task's final status + output/error.
func (g *GatewayClient) GetTask(ctx context.Context, taskID string) (A2ATask, error) {
	var raw struct {
		TaskID  string          `json:"task_id"`
		Status  string          `json:"status"`
		AgentID string          `json:"agent_id"`
		Output  json.RawMessage `json:"result"`
		Error   string          `json:"error"`
	}
	if err := g.doJSON(ctx, http.MethodPost, "/a2a/tasks/get", "", map[string]any{"task_id": taskID}, &raw); err != nil {
		return A2ATask{}, err
	}
	return A2ATask{
		RunID:        raw.TaskID,
		Status:       raw.Status,
		Output:       raw.Output,
		ErrorMessage: raw.Error,
		AgentID:      raw.AgentID,
	}, nil
}

// CancelTask POSTs /a2a/tasks/cancel (best-effort).
func (g *GatewayClient) CancelTask(ctx context.Context, taskID string) error {
	return g.doJSON(ctx, http.MethodPost, "/a2a/tasks/cancel", "", map[string]any{"task_id": taskID}, nil)
}

// WaitStatus first polls the run status (catches a run that already finished
// before the SUBSCRIBE), then SUBSCRIBEs to run:{task_id}:status. Returns the
// terminal status, or ErrWaitTimeout on timeout.
func (g *GatewayClient) WaitStatus(ctx context.Context, taskID string, timeout time.Duration) (string, error) {
	if g.statusWait != nil {
		return g.statusWait(ctx, taskID, timeout)
	}
	return g.defaultWaitStatus(ctx, taskID, timeout)
}

// defaultWaitStatus implements the poll-then-subscribe wait. It needs a status
// reader (GetTask) + a Redis SUBSCRIBE. When redis is nil (tests that inject
// statusWait), this is unreachable.
func (g *GatewayClient) defaultWaitStatus(ctx context.Context, taskID string, timeout time.Duration) (string, error) {
	// 1. Pre-poll: the run may have already finished before we SUBSCRIBE.
	if status, ok := g.pollTerminal(ctx, taskID); ok {
		return status, nil
	}

	if g.redis == nil {
		// No Redis: poll GetTask every 200ms until terminal or timeout. This is
		// the single-process / no-Redis fallback (tests can use it).
		return g.pollUntilTimeout(ctx, taskID, timeout)
	}

	// 2. SUBSCRIBE run:{task_id}:status (fire-and-forget Pub/Sub).
	sub := g.redis.Subscribe(ctx, statusChannelKey(taskID))
	defer func() { _ = sub.Close() }()

	// Re-poll once after subscribing to close the SUBSCRIBE-vs-publish race
	// (the run could have finished between the pre-poll and the SUBSCRIBE).
	if status, ok := g.pollTerminal(ctx, taskID); ok {
		return status, nil
	}

	msgCh := sub.Channel()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-timer.C:
			return "", ErrWaitTimeout
		case msg := <-msgCh:
			if isTerminalStatus(msg.Payload) {
				return msg.Payload, nil
			}
		}
	}
}

// pollTerminal reads the run status once and returns (status, true) if it is
// already terminal. Returns ("", false) on a non-terminal status or a read
// error (the caller retries via SUBSCRIBE / poll loop).
func (g *GatewayClient) pollTerminal(ctx context.Context, taskID string) (string, bool) {
	task, err := g.GetTask(ctx, taskID)
	if err == nil && isTerminalStatus(task.Status) {
		return task.Status, true
	}
	return "", false
}

// pollUntilTimeout polls GetTask every 200ms until terminal or timeout (the
// no-Redis fallback). Returns ErrWaitTimeout on timeout.
func (g *GatewayClient) pollUntilTimeout(ctx context.Context, taskID string, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
		if status, ok := g.pollTerminal(ctx, taskID); ok {
			return status, nil
		}
	}
	return "", ErrWaitTimeout
}

// doJSON sends a JSON body to the gateway path, attaches the X-Service-Token
// header when token is non-empty, and decodes the JSON response into out (nil
// out → discard). A non-2xx response is returned as an error wrapping the body.
func (g *GatewayClient) doJSON(ctx context.Context, method, path, token string, body any, out any) error {
	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("a2a: marshal body: %w", err)
		}
		bodyReader = bytes.NewReader(b)
	}
	reqURL := g.baseURL + path
	req, err := http.NewRequestWithContext(ctx, method, reqURL, bodyReader)
	if err != nil {
		return fmt.Errorf("a2a: new request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("X-Service-Token", token)
	}
	resp, err := g.httpc.Do(req)
	if err != nil {
		return fmt.Errorf("a2a: http: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("a2a: %s %s: status %d: %s", method, path, resp.StatusCode, string(respBody))
	}
	if out != nil {
		if err := json.Unmarshal(respBody, out); err != nil {
			return fmt.Errorf("a2a: decode response: %w", err)
		}
	}
	return nil
}

// statusChannelKey is the Redis Pub/Sub channel for a run's terminal status.
// Mirrors streambridge.statusChannel (kept local to avoid importing streambridge
// into the a2a package — the a2a tools are a Worker-side concern and
// streambridge already owns the publisher side).
func statusChannelKey(runID string) string { return "run:" + runID + ":status" }

// trimTrailingSlash removes a single trailing slash from a URL base.
func trimTrailingSlash(s string) string {
	if len(s) > 0 && s[len(s)-1] == '/' {
		return s[:len(s)-1]
	}
	return s
}

// Ensure strconv import retained (future timeout parsing may use it).
var _ = strconv.Atoi
