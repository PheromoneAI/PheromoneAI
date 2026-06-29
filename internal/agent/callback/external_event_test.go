package callback

import (
	"encoding/json"
	"strings"
	"testing"
)

// Scenario: 完整消息字符串 — role=system，XML tag 含三字段 + body。
func TestBuildExternalEventMessage_Full(t *testing.T) {
	msg := BuildExternalEventMessage("tc-1", "audit_publish", "audit-svc", json.RawMessage(`{"approved":true}`))
	if msg.Role != "system" {
		t.Errorf("role = %q, want system", msg.Role)
	}
	want := `<external_event tool_call_id="tc-1" tool_name="audit_publish" server="audit-svc">
{"approved":true}
</external_event>`
	if msg.Content != want {
		t.Errorf("content = %q, want %q", msg.Content, want)
	}
}

// Scenario: 空/nil resultJSON → body 退化为 null（不空 tag）。
func TestBuildExternalEventMessage_EmptyBody(t *testing.T) {
	for _, in := range []json.RawMessage{nil, json.RawMessage("")} {
		msg := BuildExternalEventMessage("tc", "tn", "srv", in)
		if !strings.Contains(msg.Content, "\nnull\n") {
			t.Errorf("empty body should yield null inside tag, got: %q", msg.Content)
		}
	}
}

// Scenario: 复杂嵌套 JSON body 原样保留。
func TestBuildExternalEventMessage_NestedJSON(t *testing.T) {
	body := json.RawMessage(`{"task_id":"x","items":[{"id":1}],"meta":{"ok":true}}`)
	msg := BuildExternalEventMessage("tc", "tn", "srv", body)
	if !strings.Contains(msg.Content, string(body)) {
		t.Errorf("body should be embedded verbatim, got: %q", msg.Content)
	}
}
