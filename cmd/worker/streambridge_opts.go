package main

import (
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
)

// publisherOptions maps the config.StreamBridgeConfig (ms/s integers) to the
// Duration-based PublisherOptions the streambridge package consumes. The eino
// runner (add-worker-with-eino) calls publisher.Publish during a run; the
// metrics wiring lands there too.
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
