package plugin

import (
	"context"
	"log/slog"
	"strings"

	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
)

// InvalidationChannelPattern is the Redis Pub/Sub pattern the worker subscribes
// to for cross-process capability-cache invalidation. Each agent's channel is
// "agent:{id}:invalidate".
const InvalidationChannelPattern = "agent:*:invalidate"

// InvalidationSubscriber listens on the Redis Pub/Sub invalidation pattern and
// drops the matching agent's cached capabilities. It runs as a goroutine on the
// worker; admin publishes to the channel after every capability write. Pub/Sub
// is fire-and-forget, so a worker that was down when a message was sent relies
// on the 60s cache TTL to eventually refresh.
type InvalidationSubscriber struct {
	loader *Loader
	rdb    *redisstore.Client
	logger *slog.Logger
}

// NewInvalidationSubscriber builds a subscriber wired to the loader and redis
// client. logger defaults to slog.Default().
func NewInvalidationSubscriber(loader *Loader, rdb *redisstore.Client, logger *slog.Logger) *InvalidationSubscriber {
	if logger == nil {
		logger = slog.Default()
	}
	return &InvalidationSubscriber{loader: loader, rdb: rdb, logger: logger}
}

// Run blocks until ctx is cancelled, dropping cache entries as invalidation
// messages arrive. It returns ctx.Err() on cancellation, or an error if the
// subscription cannot be established.
func (s *InvalidationSubscriber) Run(ctx context.Context) error {
	pubsub := s.rdb.PSubscribe(ctx, InvalidationChannelPattern)
	defer func() { _ = pubsub.Close() }()

	ch := pubsub.Channel()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg, ok := <-ch:
			if !ok {
				// Channel closed (redis reconnect/shutdown). Log and exit; the
				// TTL fallback keeps caches fresh until the worker is restarted.
				s.logger.Warn("plugin invalidation channel closed")
				return nil
			}
			agentID := parseAgentIDFromChannel(msg.Channel)
			if agentID == "" {
				continue
			}
			s.loader.Invalidate(agentID)
		}
	}
}

// parseAgentIDFromChannel extracts the agent id from "agent:{id}:invalidate".
func parseAgentIDFromChannel(channel string) string {
	const prefix, suffix = "agent:", ":invalidate"
	if !strings.HasPrefix(channel, prefix) || !strings.HasSuffix(channel, suffix) {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(channel, prefix), suffix)
}
