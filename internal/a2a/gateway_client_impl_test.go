package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGatewayClient_SendTask(t *testing.T) {
	var gotBody map[string]any
	var gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/a2a/tasks/send" {
			t.Errorf("path = %s", r.URL.Path)
		}
		gotToken = r.Header.Get("X-Service-Token")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"task_id":"run-x","status":"pending","session_id":"a2a-session-1"}`))
	}))
	defer srv.Close()

	g := NewGatewayClient(GatewayClientConfig{BaseURL: srv.URL, HTTPClient: srv.Client()})
	resp, err := g.SendTask(context.Background(), SendTaskRequest{
		TargetAgentID: "agent-B",
		Message:       "hi",
		WaitMode:      true,
		ServiceToken:  "svc-token",
		CallerRunID:   "run-caller",
	})
	if err != nil {
		t.Fatalf("SendTask: %v", err)
	}
	if resp.TaskID != "run-x" || resp.SessionID != "a2a-session-1" {
		t.Errorf("resp = %+v", resp)
	}
	if gotToken != "svc-token" {
		t.Errorf("token = %q", gotToken)
	}
	if gotBody["agent_id"] != "agent-B" || gotBody["wait_mode"] != true {
		t.Errorf("body = %v", gotBody)
	}
	if gotBody["caller_run_id"] != "run-caller" {
		t.Errorf("caller_run_id = %v", gotBody["caller_run_id"])
	}
}

func TestGatewayClient_GetTask(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"task_id":"run-x","status":"success","agent_id":"agent-B","result":{"content":"hi"}}`))
	}))
	defer srv.Close()

	g := NewGatewayClient(GatewayClientConfig{BaseURL: srv.URL, HTTPClient: srv.Client()})
	task, err := g.GetTask(context.Background(), "run-x")
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if task.Status != "success" || task.AgentID != "agent-B" {
		t.Errorf("task = %+v", task)
	}
	if string(task.Output) == "" || !strings.Contains(string(task.Output), "hi") {
		t.Errorf("output = %s", task.Output)
	}
}

func TestGatewayClient_CancelTask(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a2a/tasks/cancel" {
			called = true
			w.WriteHeader(202)
		}
	}))
	defer srv.Close()
	g := NewGatewayClient(GatewayClientConfig{BaseURL: srv.URL, HTTPClient: srv.Client()})
	if err := g.CancelTask(context.Background(), "run-x"); err != nil {
		t.Fatalf("CancelTask: %v", err)
	}
	if !called {
		t.Error("cancel not called")
	}
}

func TestGatewayClient_SendTask_Non2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		_, _ = w.Write([]byte(`{"error":"agent_not_visible"}`))
	}))
	defer srv.Close()
	g := NewGatewayClient(GatewayClientConfig{BaseURL: srv.URL, HTTPClient: srv.Client()})
	_, err := g.SendTask(context.Background(), SendTaskRequest{TargetAgentID: "x", Message: "y"})
	if err == nil {
		t.Fatal("want error on 403")
	}
	if !strings.Contains(err.Error(), "403") {
		t.Errorf("err = %v", err)
	}
}

func TestGatewayClient_WaitStatus_PrePollTerminal(t *testing.T) {
	// GetTask returns success immediately → WaitStatus returns without waiting.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"task_id":"run-x","status":"success","agent_id":"agent-B"}`))
	}))
	defer srv.Close()
	g := NewGatewayClient(GatewayClientConfig{BaseURL: srv.URL, HTTPClient: srv.Client()})
	status, err := g.WaitStatus(context.Background(), "run-x", time.Second)
	if err != nil {
		t.Fatalf("WaitStatus: %v", err)
	}
	if status != "success" {
		t.Errorf("status = %q", status)
	}
}

func TestGatewayClient_WaitStatus_Timeout(t *testing.T) {
	// GetTask always returns pending; no Redis → poll loop times out.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"task_id":"run-x","status":"pending","agent_id":"agent-B"}`))
	}))
	defer srv.Close()
	g := NewGatewayClient(GatewayClientConfig{BaseURL: srv.URL, HTTPClient: srv.Client()})
	_, err := g.WaitStatus(context.Background(), "run-x", 300*time.Millisecond)
	if !errors.Is(err, ErrWaitTimeout) {
		t.Errorf("err = %v, want ErrWaitTimeout", err)
	}
}

func TestGatewayClient_WaitStatus_Injected(t *testing.T) {
	// statusWait injection overrides the default (used by the a2a_call tool tests
	// + integration tests that want deterministic status delivery).
	g := NewGatewayClient(GatewayClientConfig{})
	g.statusWait = func(_ context.Context, _ string, _ time.Duration) (string, error) {
		return "failed", nil
	}
	status, err := g.WaitStatus(context.Background(), "run-x", time.Second)
	if err != nil || status != "failed" {
		t.Errorf("status=%q err=%v", status, err)
	}
}
