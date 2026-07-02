package streambridge

import (
	"log/slog"
	"os"
	"time"

	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
)

// BackendRedis / BackendMemory are the supported stream_bridge.backend values.
const (
	BackendRedis  = "redis"
	BackendMemory = "memory"
)

// PublisherOptions is the config-shaped input the cmd mains pass to
// NewPublisher. It mirrors config.StreamBridgeConfig but holds parsed
// time.Durations so the streambridge package does not import config.
type PublisherOptions struct {
	Backend   string
	Window    time.Duration
	MaxBuffer int
	MaxLen    int64
	TTL       time.Duration
	Reconnect ReconnectOptions
	Metrics   *Metrics
	Memory    *MemoryBackend // required when Backend=="memory" (shared with Subscriber)
}

// ReconnectOptions is the Subscriber backoff tuning, parsed from ms.
type ReconnectOptions struct {
	MaxAttempts int
	BaseDelay   time.Duration
	MaxDelay    time.Duration
}

// SubscriberOptions is the config-shaped input for NewSubscriber.
type SubscriberOptions struct {
	Backend         string
	Reconnect       ReconnectOptions
	PGFallbackEvery time.Duration
	Status          RunStatusChecker
	Metrics         *Metrics
	Memory          *MemoryBackend // required when Backend=="memory"
}

// NewPublisher builds a Publisher from options, selecting the memory or redis
// backend. For memory, the same MemoryBackend instance MUST be shared with the
// Subscriber (caller passes it via options.Memory) so events cross within the
// process.
func NewPublisher(rdb *redisstore.Client, opts PublisherOptions) (Publisher, error) {
	switch opts.Backend {
	case BackendMemory:
		warnMemoryInCluster()
		mb := opts.Memory
		if mb == nil {
			mb = NewMemoryBackend()
		}
		return mb, nil
	default:
		return NewRedisPublisher(rdb, PublisherConfig{
			Window: opts.Window, MaxBuffer: opts.MaxBuffer, MaxLen: opts.MaxLen, TTL: opts.TTL,
		}, opts.Metrics)
	}
}

// NewSubscriber builds a Subscriber from options. For memory, it returns the
// shared MemoryBackend (which implements Subscriber); caller must pass the same
// instance the Publisher uses.
func NewSubscriber(rdb *redisstore.Client, opts SubscriberOptions) (Subscriber, error) {
	switch opts.Backend {
	case BackendMemory:
		warnMemoryInCluster()
		mb := opts.Memory
		if mb == nil {
			mb = NewMemoryBackend()
		}
		return mb, nil
	default:
		return NewRedisSubscriber(rdb, SubscriberConfig{
			ReconnectMaxAttempts: opts.Reconnect.MaxAttempts,
			ReconnectBaseDelay:   opts.Reconnect.BaseDelay,
			ReconnectMaxDelay:    opts.Reconnect.MaxDelay,
			PGFallbackInterval:   opts.PGFallbackEvery,
		}, opts.Status, opts.Metrics)
	}
}

// warnMemoryInCluster logs a WARN when the memory backend is loaded inside a K8s
// pod — events will not cross to other pods. It does not block startup (a dev
// box with K8s env vars set should not crash).
func warnMemoryInCluster() {
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		slog.Warn("streambridge_memory_in_cluster",
			"events lost across pods", true)
	}
}
