package main

import (
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
)

// subscriberOptions maps config.StreamBridgeConfig (ms/s integers) to the
// Duration-based SubscriberOptions. admin uses a Subscriber for the sandbox +
// join SSE endpoints (it drains the same Redis Stream the Worker publishes to).
// Mirrors cmd/gateway/streambridge_opts.go.
func subscriberOptions(cfg *config.Config) streambridge.SubscriberOptions {
	sb := cfg.StreamBridge
	return streambridge.SubscriberOptions{
		Backend: backendOrDefault(sb.Backend),
		Reconnect: streambridge.ReconnectOptions{
			MaxAttempts: sb.Reconnect.MaxAttempts,
			BaseDelay:   time.Duration(sb.Reconnect.BaseDelayMS) * time.Millisecond,
			MaxDelay:    time.Duration(sb.Reconnect.MaxDelayMS) * time.Millisecond,
		},
		PGFallbackEvery: time.Minute,
	}
}

// publisherOptions maps config.StreamBridgeConfig to PublisherOptions. admin uses
// the Publisher solely for PublishCancel (the internal cancel endpoint XADDs the
// cancel signal to run:{rid}:cancel). Mirrors cmd/gateway/streambridge_opts.go.
func publisherOptions(cfg *config.Config) streambridge.PublisherOptions {
	sb := cfg.StreamBridge
	return streambridge.PublisherOptions{
		Backend:   backendOrDefault(sb.Backend),
		Window:    time.Duration(sb.Batch.WindowMS) * time.Millisecond,
		MaxBuffer: sb.Batch.MaxBuffer,
		MaxLen:    int64(sb.Stream.MaxLen),
		TTL:       time.Duration(sb.Stream.TTLSeconds) * time.Second,
		Reconnect: streambridge.ReconnectOptions{
			MaxAttempts: sb.Reconnect.MaxAttempts,
			BaseDelay:   time.Duration(sb.Reconnect.BaseDelayMS) * time.Millisecond,
			MaxDelay:    time.Duration(sb.Reconnect.MaxDelayMS) * time.Millisecond,
		},
	}
}

func backendOrDefault(b string) string {
	if b == "" {
		return streambridge.BackendRedis
	}
	return b
}
