package main

import (
	"time"

	"github.com/agentmesh/agentmesh/internal/config"
	"github.com/agentmesh/agentmesh/internal/streambridge"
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
