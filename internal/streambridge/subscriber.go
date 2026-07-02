package streambridge

import (
	"context"
	"errors"
	"log/slog"
	"time"

	redislib "github.com/redis/go-redis/v9"

	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
)

// SubscriberConfig tunes the RedisSubscriber. Values come from
// config.StreamBridgeConfig.
type SubscriberConfig struct {
	ReconnectMaxAttempts int           // 10 default
	ReconnectBaseDelay   time.Duration // 500ms default
	ReconnectMaxDelay    time.Duration // 8000ms default
	PGFallbackInterval   time.Duration // 60s default; PG status probe cadence
	XReadCount           int64         // 100 default; XREAD COUNT
}

// RedisSubscriber implements Subscriber over Redis Pub/Sub + Stream. Each
// Subscribe call spawns a goroutine that:
//  1. SUBSCRIBEs run:{runID}:notify (the wake-up channel),
//  2. XREADs the stream from lastEventID to drain anything already buffered,
//  3. idles on the Pub/Sub channel, XREADing on each wake-up,
//  4. closes the returned channel on an end event, ctx cancel, or reconnect
//     exhaustion.
//
// SUBSCRIBE-before-XREAD + XREAD-from-lastEventID guarantees no event is lost
// even if a PUBLISH raced ahead of the SUBSCRIBE. On Redis disconnect the loop
// backs off (500ms→8s, 10 attempts) and resumes XREAD from the last entry id.
type RedisSubscriber struct {
	rdb         *redisstore.Client
	cfg         SubscriberConfig
	status      RunStatusChecker // nil → PG fallback disabled
	metrics     *Metrics
	logger      *slog.Logger
	now         func() time.Time
	healthCheck func(ctx context.Context) bool // defaults to redisHealthy; injectable for tests
}

// compile-time check.
var _ Subscriber = (*RedisSubscriber)(nil)

// NewRedisSubscriber builds a Subscriber. status may be nil (PG fallback
// disabled — used in tests that don't care about it). metrics may be nil.
func NewRedisSubscriber(rdb *redisstore.Client, cfg SubscriberConfig, status RunStatusChecker, metrics *Metrics) (*RedisSubscriber, error) {
	if cfg.ReconnectMaxAttempts <= 0 {
		cfg.ReconnectMaxAttempts = 10
	}
	if cfg.ReconnectBaseDelay <= 0 {
		cfg.ReconnectBaseDelay = 500 * time.Millisecond
	}
	if cfg.ReconnectMaxDelay <= 0 {
		cfg.ReconnectMaxDelay = 8 * time.Second
	}
	if cfg.PGFallbackInterval <= 0 {
		cfg.PGFallbackInterval = 60 * time.Second
	}
	if cfg.XReadCount <= 0 {
		cfg.XReadCount = 100
	}
	return &RedisSubscriber{
		rdb: rdb, cfg: cfg, status: status, metrics: metrics,
		logger:      slog.Default(),
		now:         time.Now,
		healthCheck: nil, // set lazily so NewRedisSubscriber can reference s.redisHealthy
	}, nil
}

// WithHealthCheck overrides the Redis-health gate (used by tests to force the
// PG-fallback path against a live Redis). Production code does not call this.
func (s *RedisSubscriber) WithHealthCheck(f func(ctx context.Context) bool) *RedisSubscriber {
	s.healthCheck = f
	return s
}

// Subscribe returns a channel that receives the run's events in order. An empty
// lastEventID resumes from "0-0" (the stream's start). The channel closes when
// the run ends (end event / PG-fallback terminal status), ctx is cancelled, or
// reconnect attempts are exhausted.
func (s *RedisSubscriber) Subscribe(ctx context.Context, runID, lastEventID string) (<-chan StreamEvent, error) {
	if lastEventID == "" {
		lastEventID = "0-0"
	} else if err := s.checkNotExpired(ctx, runID); err != nil {
		// A non-empty lastEventID is a resume point; if the Stream key is gone
		// (TTL expired) the resume target no longer exists. Surface this
		// synchronously so the gateway returns 410 before upgrading to SSE,
		// rather than hanging on an XREAD that will never deliver.
		return nil, err
	}
	ch := make(chan StreamEvent, 100)
	go s.run(ctx, runID, lastEventID, ch)
	return ch, nil
}

// checkNotExpired returns ErrEventLogExpired when the run's Stream key does not
// exist (TTL expired or never created). A live key — even one whose newest entry
// is older than lastEventID — is NOT expired: the Subscriber will simply block
// on XREAD until new events arrive. Only an absent key means the log is gone.
func (s *RedisSubscriber) checkNotExpired(ctx context.Context, runID string) error {
	n, err := s.rdb.Exists(ctx, streamKey(runID)).Result()
	if err != nil {
		// A Redis error here is transient; treat it as "not expired" and let the
		// subscribe loop's reconnect backoff handle the outage. Returning expired
		// on a transient blip would wrongly 410 a live run.
		s.logger.Warn("streambridge_exists_probe_error", "run_id", runID, "error", err)
		return nil
	}
	if n == 0 {
		return ErrEventLogExpired
	}
	return nil
}

// SubscribeCancel returns a channel that fires once when a cancel entry arrives
// on the run:{runID}:cancel Stream, then closes. Worker uses this to interrupt a
// running agent. ctx cancel also closes the channel (no signal). The internal
// XREAD starts from "0" so a cancel issued before the call is still delivered
// (the Stream is durable).
func (s *RedisSubscriber) SubscribeCancel(ctx context.Context, runID string) (<-chan struct{}, error) {
	out := make(chan struct{}, 1)
	go s.runCancel(ctx, runID, out)
	return out, nil
}

// Close is a no-op for the Redis subscriber (each Subscribe owns its own
// goroutine + PubSub, cleaned up on ctx cancel / end). Present for the
// Subscriber interface symmetry.
func (s *RedisSubscriber) Close() error { return nil }

// run is the per-Subscribe event loop with reconnect backoff.
func (s *RedisSubscriber) run(ctx context.Context, runID, lastEventID string, ch chan<- StreamEvent) {
	defer close(ch)
	s.metrics.IncSubscribeActive()
	defer s.metrics.DecSubscribeActive()

	for attempt := 0; attempt < s.cfg.ReconnectMaxAttempts; attempt++ {
		if ctx.Err() != nil {
			return
		}
		ended, err := s.subscribeLoop(ctx, runID, &lastEventID, ch)
		if ended {
			return // end event delivered, channel closing cleanly
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.logger.Warn("streambridge_subscribe_loop_error",
				"run_id", runID, "attempt", attempt, "error", err)
		}
		// Reconnect backoff: base * 2^attempt, capped at max.
		s.metrics.IncRedisDisconnected()
		backoff := s.backoff(attempt)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
	}
	s.logger.Error("streambridge_reconnect_exhausted", "run_id", runID)
}

// subscribeLoop runs one SUBSCRIBE+XREAD cycle. Returns ended=true if an end
// event was delivered (clean close). Returns a non-nil err when the loop exited
// due to a Redis error (caller backs off and retries).
func (s *RedisSubscriber) subscribeLoop(ctx context.Context, runID string, lastEventID *string, ch chan<- StreamEvent) (ended bool, err error) {
	notify := notifyChannel(runID)
	key := streamKey(runID)

	pubsub := s.rdb.Subscribe(ctx, notify)
	defer func() { _ = pubsub.Close() }()

	// Wait for the SUBSCRIBE to register on the server before XREAD, so a
	// PUBLISH that races ahead of our subscription is still caught by XREAD.
	if err := s.waitForSubscription(ctx, pubsub); err != nil {
		return false, err
	}

	// Drain anything already in the stream (covers the race where the Worker
	// XADDed before we subscribed). Returns ended=true if the end event is here.
	if ended, err := s.drain(ctx, runID, key, lastEventID, ch); ended || err != nil {
		return ended, err
	}

	notifyCh := pubsub.Channel()
	lastEvent := s.now()
	ticker := time.NewTicker(s.cfg.PGFallbackInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case msg, ok := <-notifyCh:
			if !ok {
				// Pub/Sub channel closed — Redis disconnected. Back off + retry.
				return false, errPubSubClosed
			}
			_ = msg
			ended, err := s.drain(ctx, runID, key, lastEventID, ch)
			if ended || err != nil {
				return ended, err
			}
			lastEvent = s.now()
		case <-ticker.C:
			if s.now().Sub(lastEvent) < s.cfg.PGFallbackInterval {
				continue
			}
			// PG fallback: only when Redis is unreachable AND status checker
			// is wired. A healthy Redis means we keep waiting for Pub/Sub.
			if s.effectiveHealthCheck(ctx) {
				s.logger.Debug("streambridge_no_event_60s", "run_id", runID)
				continue
			}
			if s.status == nil {
				continue
			}
			if s.pgFallback(ctx, runID, ch) {
				return true, nil // terminal → synthetic end delivered
			}
			lastEvent = s.now() // reset so the next probe is one interval out
		}
	}
}

// drain XREADs from lastEventID until the stream is empty, forwarding events to
// ch. Returns ended=true if an end event was drained. Advances lastEventID to
// the last consumed entry id so the next drain/resume continues from there.
func (s *RedisSubscriber) drain(ctx context.Context, runID, key string, lastEventID *string, ch chan<- StreamEvent) (bool, error) {
	for {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		res, err := s.rdb.XRead(ctx, &redislib.XReadArgs{
			Streams: []string{key, *lastEventID},
			Count:   s.cfg.XReadCount,
			// Block: -1 → do not send BLOCK; XREAD returns immediately with
			// whatever is buffered (nil when nothing). This is the spec's
			// "non-blocking XREAD" — we drain on each Pub/Sub wake-up rather
			// than long-polling, so one SUBSCRIBE fans out across runs.
			Block: -1,
		}).Result()
		if err != nil {
			if errors.Is(err, redislib.Nil) {
				return false, nil // no more events right now
			}
			return false, err
		}
		if len(res) == 0 || len(res[0].Messages) == 0 {
			return false, nil
		}
		for _, msg := range res[0].Messages {
			ev := streamEventFromMessage(msg)
			*lastEventID = ev.EntryID
			if ev.EventType == EventTypeEnd {
				s.send(ctx, ch, ev)
				return true, nil
			}
			s.send(ctx, ch, ev)
		}
		// Loop: there may be more than Count events buffered.
	}
}

// send pushes an event to ch, respecting ctx cancellation.
func (s *RedisSubscriber) send(ctx context.Context, ch chan<- StreamEvent, ev StreamEvent) {
	select {
	case <-ctx.Done():
	case ch <- ev:
	}
}

// pgFallback queries the run status and, if terminal, emits a synthetic end
// event. Returns true when a terminal status was acted on.
func (s *RedisSubscriber) pgFallback(ctx context.Context, runID string, ch chan<- StreamEvent) bool {
	// RunStatusChecker is scoped by agent; the Subscriber does not know the
	// agent id. Callers that wire the fallback pass a checker that closes over
	// the agent id (see cmd/gateway main). An empty agent id is allowed for
	// checkers that ignore it.
	status, err := s.status.GetRunStatus(ctx, "", runID)
	if err != nil {
		s.logger.Warn("streambridge_pg_fallback_error", "run_id", runID, "error", err)
		return false
	}
	if !isTerminalStatus(status) {
		return false
	}
	s.send(ctx, ch, StreamEvent{EventType: EventTypeEnd, Data: []byte(`{"source":"pg_fallback","status":"` + status + `"}`)})
	return true
}

// redisHealthy pings Redis. Used by the PG-fallback gate (only probe PG when
// Redis is down, per spec).
func (s *RedisSubscriber) redisHealthy(ctx context.Context) bool {
	pingCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return s.rdb.Ping(pingCtx) == nil
}

// effectiveHealthCheck returns the injected health gate (tests) or the real
// Redis ping (production).
func (s *RedisSubscriber) effectiveHealthCheck(ctx context.Context) bool {
	if s.healthCheck != nil {
		return s.healthCheck(ctx)
	}
	return s.redisHealthy(ctx)
}

// waitForSubscription blocks until the SUBSCRIBE is acknowledged by the server
// (or ctx cancels). This closes the race where PUBLISH beats SUBSCRIBE: we do
// not XREAD until the subscription is active, and XREAD-from-lastEventID then
// covers anything we missed.
func (s *RedisSubscriber) waitForSubscription(ctx context.Context, pubsub *redislib.PubSub) error {
	// Receive() blocks for the SUBSCRIBE ack. A short deadline bounds the wait
	// so a hung Redis fails fast rather than stalling the SSE connection.
	ackCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if _, err := pubsub.Receive(ackCtx); err != nil {
		return err
	}
	return nil
}

// backoff returns the reconnect delay for attempt n: base * 2^n, capped at max.
func (s *RedisSubscriber) backoff(attempt int) time.Duration {
	d := s.cfg.ReconnectBaseDelay << attempt
	if d <= 0 || d > s.cfg.ReconnectMaxDelay {
		d = s.cfg.ReconnectMaxDelay
	}
	return d
}

// runCancel is the SubscribeCancel loop. It XREADs the cancel Stream
// (run:{runID}:cancel) starting from "0" (the stream's beginning), blocking up
// to 1s per call. Starting at "0" — not "$" — is deliberate: a cancel issued
// BEFORE the Worker's first XREAD (e.g. the cancel endpoint fired while the
// goroutine was still starting) is still delivered, since the Stream is durable.
// This is the core reliability gain over the old Pub/Sub fire-and-forget, which
// dropped a cancel sent before the SUBSCRIBE landed. Idempotency is preserved
// upstream: the Worker Unregisters the run after handling the first cancel, so a
// replayed/stale entry finds no cancel fn and is a no-op.
//
// On the first entry it fires the out channel once, then closes it and returns.
// ctx cancel also closes the channel (no signal).
func (s *RedisSubscriber) runCancel(ctx context.Context, runID string, out chan<- struct{}) {
	defer close(out)
	key := cancelChannel(runID)
	for {
		if ctx.Err() != nil {
			return
		}
		res, err := s.rdb.XRead(ctx, &redislib.XReadArgs{
			Streams: []string{key, "0"},
			Count:   1,
			// Block 1s so the loop re-checks ctx cancellation promptly without
			// busy-spinning; redislib.Nil (timeout, no entry) is expected.
			Block: time.Second,
		}).Result()
		if err != nil {
			if errors.Is(err, redislib.Nil) {
				continue // blocked 1s with no entry; re-check ctx
			}
			if ctx.Err() != nil {
				return
			}
			s.logger.Warn("streambridge_cancel_xread_failed", "run_id", runID, "error", err)
			// Back off briefly before retrying to avoid a tight error loop on a
			// sustained Redis outage.
			select {
			case <-ctx.Done():
				return
			case <-time.After(500 * time.Millisecond):
			}
			continue
		}
		if len(res) == 0 || len(res[0].Messages) == 0 {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case out <- struct{}{}:
		}
		return
	}
}

// streamEventFromMessage maps a Redis Stream message to a StreamEvent. XADD
// wrote the fields "type" and "data"; both come back as strings.
func streamEventFromMessage(msg redislib.XMessage) StreamEvent {
	ev := StreamEvent{EntryID: msg.ID}
	if v, ok := msg.Values["type"]; ok {
		ev.EventType = toString(v)
	}
	if v, ok := msg.Values["data"]; ok {
		ev.Data = []byte(toString(v))
	}
	return ev
}

// toString coerces a go-redis XMessage value (typically string) to a string.
func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if b, ok := v.([]byte); ok {
		return string(b)
	}
	return ""
}

// errPubSubClosed signals the Pub/Sub channel closed (Redis disconnect) so the
// caller backs off and retries.
var errPubSubClosed = errPubSubClosedSentinel{}

type errPubSubClosedSentinel struct{}

func (errPubSubClosedSentinel) Error() string { return "streambridge: pubsub channel closed" }
