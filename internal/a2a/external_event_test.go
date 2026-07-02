package a2a

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
)

func TestBuildA2AResultMessage_Success(t *testing.T) {
	result := json.RawMessage(`{"content":"translated text"}`)
	msg := BuildA2AResultMessage("run-target", "agent-B", "success", result, "", "a2a-session-1")
	if msg.Role != "system" {
		t.Errorf("Role = %q, want system", msg.Role)
	}
	body := msg.Content
	if !strings.Contains(body, `<external_event type="a2a_result"`) {
		t.Errorf("missing tag: %s", body)
	}
	if !strings.Contains(body, "run-target") {
		t.Errorf("missing task_id: %s", body)
	}
	if !strings.Contains(body, "agent-B") {
		t.Errorf("missing agent_id: %s", body)
	}
	if !strings.Contains(body, `"status":"success"`) && !strings.Contains(body, "success") {
		t.Errorf("missing status: %s", body)
	}
	if !strings.Contains(body, "translated text") {
		t.Errorf("missing result body: %s", body)
	}
	if !strings.Contains(body, "a2a-session-1") {
		t.Errorf("missing session_id: %s", body)
	}
}

func TestBuildA2AResultMessage_Failed(t *testing.T) {
	msg := BuildA2AResultMessage("run-target", "agent-B", "failed", nil, "model error", "a2a-session-1")
	body := msg.Content
	if !strings.Contains(body, "failed") {
		t.Errorf("missing status: %s", body)
	}
	if !strings.Contains(body, "model error") {
		t.Errorf("missing error: %s", body)
	}
}

func TestBuildA2AResultMessage_EmptyResult(t *testing.T) {
	// An empty result body should not break the message (the target may return
	// no content for a fire-and-forget task).
	msg := BuildA2AResultMessage("run-target", "agent-B", "success", nil, "", "a2a-session-1")
	if msg.Role != "system" {
		t.Errorf("Role = %q", msg.Role)
	}
	if !strings.Contains(msg.Content, "external_event") {
		t.Errorf("body = %s", msg.Content)
	}
}

func TestA2AResultPayload_JSON(t *testing.T) {
	// The payload inside the tag is valid JSON with the binding fields.
	result := json.RawMessage(`{"content":"x"}`)
	msg := BuildA2AResultMessage("run-1", "agent-B", "success", result, "", "s1")
	// Extract the JSON between the tags.
	open := strings.Index(msg.Content, ">")
	close := strings.LastIndex(msg.Content, "</")
	if open < 0 || close < 0 {
		t.Fatalf("cannot locate tag body: %s", msg.Content)
	}
	payloadStr := strings.TrimSpace(msg.Content[open+1 : close])
	var payload map[string]any
	if err := json.Unmarshal([]byte(payloadStr), &payload); err != nil {
		t.Fatalf("payload not valid JSON: %v (%s)", err, payloadStr)
	}
	if payload["task_id"] != "run-1" || payload["agent_id"] != "agent-B" {
		t.Errorf("payload = %v", payload)
	}
	if payload["status"] != "success" {
		t.Errorf("status = %v", payload["status"])
	}
	if payload["session_id"] != "s1" {
		t.Errorf("session_id = %v", payload["session_id"])
	}
	_ = fmt.Sprintf // keep fmt import if unused after edits
	_ = run.Message{}
}
