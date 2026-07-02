package tools

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/a2a"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
)

// fakeGateway is an in-memory A2AGateway for a2a_call unit tests.
type fakeGateway struct {
	sendResp a2a.SendTaskResponse
	sendErr  error
	sendReq  a2a.SendTaskRequest

	getResp a2a.A2ATask
	getErr  error

	cancelErr error

	// status sequence delivered to WaitStatus (first is the pre-check poll).
	statusSeq []string
	statusErr error
	cancelled string
}

func (f *fakeGateway) SendTask(_ context.Context, req a2a.SendTaskRequest) (a2a.SendTaskResponse, error) {
	f.sendReq = req
	if f.sendErr != nil {
		return a2a.SendTaskResponse{}, f.sendErr
	}
	return f.sendResp, nil
}

func (f *fakeGateway) GetTask(_ context.Context, taskID string) (a2a.A2ATask, error) {
	if f.getErr != nil {
		return a2a.A2ATask{}, f.getErr
	}
	f.getResp.RunID = taskID
	return f.getResp, nil
}

func (f *fakeGateway) CancelTask(_ context.Context, taskID string) error {
	f.cancelled = taskID
	return f.cancelErr
}

func (f *fakeGateway) WaitStatus(_ context.Context, _ string, _ time.Duration) (string, error) {
	if f.statusErr != nil {
		return "", f.statusErr
	}
	if len(f.statusSeq) == 0 {
		return "success", nil
	}
	s := f.statusSeq[0]
	f.statusSeq = f.statusSeq[1:]
	return s, nil
}

func newCallTool(gw a2a.A2AGateway) plugin.Tool {
	return NewCallTool(gw, a2a.NoopMetrics())
}

func TestCallTool_NameAndDescription(t *testing.T) {
	tool := newCallTool(&fakeGateway{})
	if tool.Name() != "a2a_call" {
		t.Errorf("Name = %q, want a2a_call", tool.Name())
	}
	if tool.Description() == "" {
		t.Error("Description empty")
	}
}

func TestCallTool_Sync_Success(t *testing.T) {
	gw := &fakeGateway{
		sendResp: a2a.SendTaskResponse{TaskID: "run-target", SessionID: "a2a-session-1", Status: "pending"},
		// WaitStatus returns "success" then GetTask returns the output.
		statusSeq: []string{"success"},
		getResp:   a2a.A2ATask{Status: "success", Output: json.RawMessage(`{"content":"hello from B"}`), AgentID: "agent-B"},
	}
	tool := newCallTool(gw)
	ctx := a2a.WithCaller(a2a.WithServiceToken(context.Background(), "svc-token"), "agent-A", "team-1")

	out, err := tool.Invoke(ctx, map[string]any{
		"agent_id": "agent-B",
		"message":  "translate hello",
	})
	if err != nil {
		t.Fatalf("Invoke sync: %v", err)
	}
	// The send request carried the service token + caller + wait_mode=true.
	if gw.sendReq.TargetAgentID != "agent-B" {
		t.Errorf("send target = %q", gw.sendReq.TargetAgentID)
	}
	if gw.sendReq.Message != "translate hello" {
		t.Errorf("send message = %q", gw.sendReq.Message)
	}
	if !gw.sendReq.WaitMode {
		t.Error("send WaitMode = false, want true (default sync)")
	}
	if gw.sendReq.ServiceToken != "svc-token" {
		t.Errorf("send token = %q", gw.sendReq.ServiceToken)
	}
	if gw.sendReq.CallerAgentID != "agent-A" {
		t.Errorf("send caller = %q", gw.sendReq.CallerAgentID)
	}
	// Result carries status + result.
	b, _ := json.Marshal(out)
	var res map[string]any
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatalf("result unmarshal: %v (%s)", err, b)
	}
	if res["status"] != "success" {
		t.Errorf("status = %v", res["status"])
	}
	if res["result"] == nil {
		t.Errorf("result missing output: %s", b)
	}
}

func TestCallTool_Sync_TimeoutCancels(t *testing.T) {
	// WaitStatus returns the timeout error; the tool issues a cancel then
	// returns an *a2a.A2ATimeoutError (which the eino adapter surfaces to the LLM).
	gw := &fakeGateway{
		sendResp:  a2a.SendTaskResponse{TaskID: "run-target", SessionID: "s", Status: "pending"},
		statusErr: a2a.ErrWaitTimeout,
	}
	tool := newCallTool(gw)
	ctx := a2a.WithCaller(a2a.WithServiceToken(context.Background(), "t"), "agent-A", "team-1")

	_, err := tool.Invoke(ctx, map[string]any{
		"agent_id":        "agent-B",
		"message":         "x",
		"timeout_seconds": 1,
	})
	var te *a2a.A2ATimeoutError
	if !errors.As(err, &te) {
		t.Fatalf("err = %v, want *a2a.A2ATimeoutError", err)
	}
	if gw.cancelled != "run-target" {
		t.Errorf("cancel not issued on timeout; cancelled = %q", gw.cancelled)
	}
}

func TestCallTool_Async_ImmediateReturn(t *testing.T) {
	gw := &fakeGateway{
		sendResp: a2a.SendTaskResponse{TaskID: "run-target", SessionID: "s", Status: "pending"},
	}
	tool := newCallTool(gw)
	ctx := a2a.WithCaller(a2a.WithServiceToken(context.Background(), "t"), "agent-A", "team-1")

	out, err := tool.Invoke(ctx, map[string]any{
		"agent_id": "agent-B",
		"message":  "x",
		"wait":     false,
	})
	if err != nil {
		t.Fatalf("Invoke async: %v", err)
	}
	if gw.sendReq.WaitMode {
		t.Errorf("async send WaitMode = true, want false")
	}
	b, _ := json.Marshal(out)
	var res map[string]any
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatalf("result: %v (%s)", err, b)
	}
	if res["status"] != "pending" {
		t.Errorf("async status = %v, want pending", res["status"])
	}
	if res["task_id"] != "run-target" {
		t.Errorf("async task_id = %v", res["task_id"])
	}
	// Async must NOT wait on status / call GetTask.
	if len(gw.statusSeq) > 0 || gw.getResp.RunID != "" {
		t.Error("async path touched wait/get")
	}
}

func TestCallTool_Sync_FailedStatus(t *testing.T) {
	gw := &fakeGateway{
		sendResp:  a2a.SendTaskResponse{TaskID: "run-target", SessionID: "s", Status: "pending"},
		statusSeq: []string{"failed"},
		getResp:   a2a.A2ATask{Status: "failed", ErrorMessage: "model error", AgentID: "agent-B"},
	}
	tool := newCallTool(gw)
	ctx := a2a.WithCaller(a2a.WithServiceToken(context.Background(), "t"), "agent-A", "team-1")

	out, err := tool.Invoke(ctx, map[string]any{"agent_id": "agent-B", "message": "x"})
	if err != nil {
		t.Fatalf("Invoke failed-status: %v", err)
	}
	b, _ := json.Marshal(out)
	var res map[string]any
	_ = json.Unmarshal(b, &res)
	if res["status"] != "failed" {
		t.Errorf("status = %v, want failed", res["status"])
	}
	if res["error"] != "model error" {
		t.Errorf("error = %v", res["error"])
	}
}
