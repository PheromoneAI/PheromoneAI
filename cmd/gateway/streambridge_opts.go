package main

import (
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
)

// subscriberOptions maps config.StreamBridgeConfig (ms/s integers) to the
// Duration-based SubscriberOptions. The SSE handler (add-gateway-sse-and-sandbox)
// calls subscriber.Subscribe per SSE connection.
func subscriberOptions(cfg *config.Config) streambridge.SubscriberOptions {
	sb := cfg.StreamBridge
	return streambridge.SubscriberOptions{
		Backend:         backendOrDefault(sb.Backend),
		Reconnect:       reconnectOptions(sb),
		PGFallbackEvery: time.Minute, // spec: 60s PG-fallback cadence
	}
}

// publisherOptions maps config.StreamBridgeConfig to PublisherOptions. The
// gateway uses the Publisher solely for PublishCancel (XADD the cancel signal to
// run:{rid}:cancel) — the event stream is published by the Worker, not the
// gateway. The batch tuning is therefore idle but required by the constructor.
func publisherOptions(cfg *config.Config) streambridge.PublisherOptions {
	sb := cfg.StreamBridge
	return streambridge.PublisherOptions{
		Backend:   backendOrDefault(sb.Backend),
		Window:    time.Duration(sb.Batch.WindowMS) * time.Millisecond,
		MaxBuffer: sb.Batch.MaxBuffer,
		MaxLen:    int64(sb.Stream.MaxLen),
		TTL:       time.Duration(sb.Stream.TTLSeconds) * time.Second,
		Reconnect: reconnectOptions(sb),
	}
}

func reconnectOptions(sb config.StreamBridgeConfig) streambridge.ReconnectOptions {
	return streambridge.ReconnectOptions{
		MaxAttempts: sb.Reconnect.MaxAttempts,
		BaseDelay:   time.Duration(sb.Reconnect.BaseDelayMS) * time.Millisecond,
		MaxDelay:    time.Duration(sb.Reconnect.MaxDelayMS) * time.Millisecond,
	}
}

// backendOrDefault treats an empty backend as "redis" (the production default).
func backendOrDefault(b string) string {
	if b == "" {
		return streambridge.BackendRedis
	}
	return b
}
