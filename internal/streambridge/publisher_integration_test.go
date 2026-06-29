//go:build integration

package streambridge_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	redisstore "github.com/agentmesh/agentmesh/internal/store/redis"
	"github.com/agentmesh/agentmesh/internal/streambridge"
	"github.com/agentmesh/agentmesh/test/dbtest"
)

// newRedisClient opens a redisstore.Client against a fresh testcontainers
// Redis, closed via t.Cleanup.
func newRedisClient(t *testing.T) *redisstore.Client {
	t.Helper()
	ctx := context.Background()
	rh := dbtest.NewRedis(ctx, t)
	rdb, err := redisstore.Open(ctx, redisstore.Config{URL: rh.URL})
	require.NoError(t, err)
	t.Cleanup(func() { _ = rdb.Close() })
	return rdb
}

func TestRedisPublisher_BatchAndEnd(t *testing.T) {
	ctx := context.Background()
	rdb := newRedisClient(t)

	pub, err := streambridge.NewRedisPublisher(rdb, streambridge.PublisherConfig{
		Window: 10 * time.Millisecond, MaxBuffer: 1000, MaxLen: 5000, TTL: time.Hour,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = pub.Close() })

	const runID = "run-pub-1"
	for i := 0; i < 5; i++ {
		require.NoError(t, pub.Publish(ctx, runID, "token", []byte("t"+string(rune('0'+i)))))
	}
	// PublishEnd flushes the 5 buffered events + writes the end event.
	require.NoError(t, pub.PublishEnd(ctx, runID, []byte(`{"ok":true}`)))

	// Stream should hold 5 tokens + 1 end = 6 entries.
	require.Eventually(t, func() bool {
		n, err := rdb.XLen(ctx, "run:"+runID+":stream").Result()
		return err == nil && n == 6
	}, time.Second, 5*time.Millisecond)

	// Status key set to "ended" with a TTL.
	val, err := rdb.Get(ctx, "run:"+runID+":status").Result()
	require.NoError(t, err)
	require.Equal(t, "ended", val)
	ttl, err := rdb.TTL(ctx, "run:"+runID+":status").Result()
	require.NoError(t, err)
	require.Greater(t, int64(ttl), int64(0))
}

func TestRedisPublisher_CancelDoesNotTouchStream(t *testing.T) {
	ctx := context.Background()
	rdb := newRedisClient(t)

	pub, err := streambridge.NewRedisPublisher(rdb, streambridge.PublisherConfig{
		Window: 10 * time.Millisecond, MaxBuffer: 1000, MaxLen: 5000, TTL: time.Hour,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = pub.Close() })

	const runID = "run-pub-cancel"
	require.NoError(t, pub.PublishCancel(ctx, runID))

	// Cancel MUST NOT XADD to the stream.
	n, err := rdb.XLen(ctx, "run:"+runID+":stream").Result()
	require.NoError(t, err)
	require.Equal(t, int64(0), n, "cancel must not write to the stream")

	// Cancel MUST NOT write the status key.
	exists, err := rdb.Exists(ctx, "run:"+runID+":status").Result()
	require.NoError(t, err)
	require.Equal(t, int64(0), exists, "cancel must not write the status key")

	// A subscriber on the cancel channel receives the signal.
	ps := rdb.Subscribe(ctx, "run:"+runID+":cancel")
	defer func() { _ = ps.Close() }()
	// Re-subscribe-then-publish to avoid the race where PUBLISH beats SUBSCRIBE.
	require.NoError(t, pub.PublishCancel(ctx, runID))
	select {
	case msg := <-ps.Channel():
		require.Equal(t, "cancel", msg.Payload)
	case <-time.After(time.Second):
		t.Fatal("cancel channel did not deliver within 1s")
	}
}
