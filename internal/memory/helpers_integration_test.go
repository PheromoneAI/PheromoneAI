//go:build integration

package memory

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// newRedisClientInternal opens a redisstore.Client for package-internal
// integration tests (the memory_test package has its own newRedisClient).
func newRedisClientInternal(t *testing.T) *redisstore.Client {
	t.Helper()
	ctx := context.Background()
	rh := dbtest.NewRedis(ctx, t)
	rdb, err := redisstore.Open(ctx, redisstore.Config{URL: rh.URL})
	require.NoError(t, err)
	t.Cleanup(func() { _ = rdb.Close() })
	return rdb
}

// testLogger returns a slog.Default for tests (avoids nil panics).
func testLogger() *slog.Logger { return slog.Default() }

// jsonMarshal is a thin wrapper for test readability.
func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }

// emptyQueue is a Queue that never yields members (RunLoop spins on the timer).
type emptyQueue struct{}

func (emptyQueue) Enqueue(ctx context.Context, uid, agentID string, debounceSec int) error {
	return nil
}
func (emptyQueue) Claim(ctx context.Context, batchSize int) ([]QueueMember, error) {
	return nil, nil
}
func (emptyQueue) Size(ctx context.Context) (int, error) { return 0, nil }

// timeAfterChan returns a channel that fires after d (test helper for select).
func timeAfterChan(d time.Duration) <-chan time.Time { return time.After(d) }
