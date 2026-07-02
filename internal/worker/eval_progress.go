package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/PheromoneAI/pheromoneai/internal/eval"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
)

// progressEnvelope is the JSON shape published to the
// eval:{eval_run_id}:progress Redis Pub/Sub channel. The Gateway SSE forwarder
// subscribes, decodes the envelope, and emits one SSE frame per event (event
// → SSE event name, data → SSE payload). Keeping event + data in one envelope
// (instead of prefixing the channel or the message) lets the Gateway route by
// evalRunID alone and still distinguish event types.
type progressEnvelope struct {
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data"`
}

// marshalProgress builds the Pub/Sub message for one progress event: a JSON
// envelope of {event, data}. Pure function so it is unit-testable without Redis.
func marshalProgress(eventType string, data []byte) []byte {
	env := progressEnvelope{Event: eventType, Data: json.RawMessage(data)}
	b, err := json.Marshal(env)
	if err != nil {
		// data is already JSON from the Engine (json.Marshal of a map); the only
		// failure path is a marshalling bug, in which case fall back to an empty
		// data envelope so the event type still reaches subscribers.
		fallback, _ := json.Marshal(progressEnvelope{Event: eventType})
		return fallback
	}
	return b
}

// publishFn is the minimal Redis PUBLISH surface the publisher needs. Production
// wires a closure over *redisstore.Client.Publish; tests inject a recorder. A nil
// publishFn makes PublishProgress a no-op (best-effort progress: tests and
// dry-runs don't need a live Redis).
type publishFn func(ctx context.Context, channel, message string) error

// redisProgressPublisher implements eval.ProgressPublisher by publishing each
// progress event as a marshalProgress envelope to the
// eval:{eval_run_id}:progress channel. It is fire-and-forget: a publish failure
// is returned to the Engine (which logs WARN and continues — eval results land
// in the DB regardless of progress delivery).
type redisProgressPublisher struct {
	publishFn publishFn
	logger    *slog.Logger
}

// NewRedisProgressPublisher wires the publisher against a real Redis client. The
// client may be nil (no-op publisher) so the Worker can boot in configurations
// where eval progress forwarding is disabled.
func NewRedisProgressPublisher(rdb *redisstore.Client, logger *slog.Logger) eval.ProgressPublisher {
	p := &redisProgressPublisher{logger: logger}
	if rdb != nil {
		p.publishFn = func(ctx context.Context, channel, message string) error {
			return rdb.Publish(ctx, channel, message).Err()
		}
	}
	return p
}

// PublishProgress implements eval.ProgressPublisher.
func (p *redisProgressPublisher) PublishProgress(ctx context.Context, evalRunID, eventType string, data []byte) error {
	if p == nil || p.publishFn == nil {
		return nil
	}
	channel := evalProgressChannel(evalRunID)
	msg := marshalProgress(eventType, data)
	if err := p.publishFn(ctx, channel, string(msg)); err != nil {
		if p.logger != nil {
			p.logger.Warn("eval_progress_publish_failed", "eval_run_id", evalRunID, "event", eventType, "error", err)
		}
		return err
	}
	return nil
}

// evalProgressChannel is the Pub/Sub channel name for one eval run's progress.
// Centralized so the publisher + the Gateway subscriber agree on the format.
func evalProgressChannel(evalRunID string) string {
	return fmt.Sprintf("eval:%s:progress", evalRunID)
}

// Compile-time: redisProgressPublisher satisfies eval.ProgressPublisher.
var _ eval.ProgressPublisher = (*redisProgressPublisher)(nil)
