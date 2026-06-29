package main

import (
	"time"

	"github.com/agentmesh/agentmesh/internal/config"
	"github.com/agentmesh/agentmesh/internal/streambridge"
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

func backendOrDefault(b string) string {
	if b == "" {
		return streambridge.BackendRedis
	}
	return b
}
