package worker

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

// Scenario: marshalProgress wraps eventType + data in a JSON envelope so the
// Gateway SSE forwarder can split them back out.
func TestMarshalProgress_EnvelopeShape(t *testing.T) {
	data := []byte(`{"total_test_cases":3}`)
	b := marshalProgress("started", data)

	var env struct {
		Event string          `json:"event"`
		Data  json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(b, &env); err != nil {
		t.Fatalf("envelope not valid JSON: %v (raw=%s)", err, b)
	}
	if env.Event != "started" {
		t.Fatalf("event = %q, want started", env.Event)
	}
	if string(env.Data) != `{"total_test_cases":3}` {
		t.Fatalf("data = %s, want the original payload passthrough", env.Data)
	}
}

// Scenario: redisProgressPublisher.PublishProgress publishes the envelope to the
// eval:{eval_run_id}:progress channel. We assert the channel name + that the
// payload round-trips through the envelope (decode on the receive side).
func TestRedisProgressPublisher_PublishesToEvalChannel(t *testing.T) {
	var (
		gotChannel string
		gotMessage string
	)
	pub := &redisProgressPublisher{
		publishFn: func(_ context.Context, channel, message string) error {
			gotChannel = channel
			gotMessage = message
			return nil
		},
		logger: testLogger(),
	}

	if err := pub.PublishProgress(context.Background(), "er-1", "step_completed", []byte(`{"status":"passed"}`)); err != nil {
		t.Fatalf("PublishProgress err: %v", err)
	}
	wantChannel := "eval:er-1:progress"
	if gotChannel != wantChannel {
		t.Fatalf("channel = %q, want %q", gotChannel, wantChannel)
	}
	// The published message is the envelope; decode and verify fields.
	var env struct {
		Event string          `json:"event"`
		Data  json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(gotMessage), &env); err != nil {
		t.Fatalf("published message not an envelope: %v (raw=%s)", err, gotMessage)
	}
	if env.Event != "step_completed" {
		t.Fatalf("event = %q, want step_completed", env.Event)
	}
	if !strings.Contains(string(env.Data), `"status":"passed"`) {
		t.Fatalf("data lost: %s", env.Data)
	}
}

// Scenario: a nil publishFn is a safe no-op (PublishProgress returns nil) so
// unit tests / dry-runs don't require a live Redis.
func TestRedisProgressPublisher_NilPublishFnIsNoop(t *testing.T) {
	pub := &redisProgressPublisher{logger: testLogger()}
	if err := pub.PublishProgress(context.Background(), "er-1", "started", []byte(`{}`)); err != nil {
		t.Fatalf("nil publishFn PublishProgress err: %v", err)
	}
}

// Scenario: a publish error is returned (the Engine logs it but does not abort
// the eval run — progress is best-effort).
func TestRedisProgressPublisher_ReturnsPublishError(t *testing.T) {
	pub := &redisProgressPublisher{
		publishFn: func(context.Context, string, string) error {
			return errProgressPublishBoom
		},
		logger: testLogger(),
	}
	if err := pub.PublishProgress(context.Background(), "er-1", "started", []byte(`{}`)); err == nil {
		t.Fatal("PublishProgress err = nil, want boom")
	}
}

var errProgressPublishBoom = errors.New("publish boom")

// testLogger returns a discard slog logger for tests that need one.
func testLogger() *slog.Logger { return slog.Default() }
