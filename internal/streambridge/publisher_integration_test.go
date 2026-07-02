//go:build integration

package streambridge_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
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

func TestRedisPublisher_CancelWritesCancelStreamOnly(t *testing.T) {
	ctx := context.Background()
	rdb := newRedisClient(t)

	pub, err := streambridge.NewRedisPublisher(rdb, streambridge.PublisherConfig{
		Window: 10 * time.Millisecond, MaxBuffer: 1000, MaxLen: 5000, TTL: time.Hour,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = pub.Close() })

	const runID = "run-pub-cancel"
	require.NoError(t, pub.PublishCancel(ctx, runID))

	// Cancel writes the cancel Stream (run:{rid}:cancel) with action=interrupt.
	cancelLen, err := rdb.XLen(ctx, "run:"+runID+":cancel").Result()
	require.NoError(t, err)
	require.Equal(t, int64(1), cancelLen, "cancel must XADD one entry to the cancel stream")
	msgs, err := rdb.XRange(ctx, "run:"+runID+":cancel", "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	require.Equal(t, "interrupt", msgs[0].Values["action"], "cancel entry action must be interrupt")
	// The cancel Stream carries a TTL (1h) so it self-cleans after the run.
	cancelTTL, err := rdb.TTL(ctx, "run:"+runID+":cancel").Result()
	require.NoError(t, err)
	require.Greater(t, int64(cancelTTL), int64(0), "cancel stream must have a TTL")

	// Cancel MUST NOT XADD to the event stream (run:{rid}:stream).
	n, err := rdb.XLen(ctx, "run:"+runID+":stream").Result()
	require.NoError(t, err)
	require.Equal(t, int64(0), n, "cancel must not write to the event stream")

	// Cancel MUST NOT write the status key.
	exists, err := rdb.Exists(ctx, "run:"+runID+":status").Result()
	require.NoError(t, err)
	require.Equal(t, int64(0), exists, "cancel must not write the status key")
}
