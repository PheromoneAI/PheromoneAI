//go:build integration

package memory_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/PheromoneAI/pheromoneai/internal/memory"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
)

// recordingQueue captures Enqueue calls for assertion.
type recordingQueue struct {
	enqueued []memory.QueueMember
	debounce []int
	err      error
}

func (q *recordingQueue) Enqueue(ctx context.Context, uid, agentID string, debounceSec int) error {
	if q.err != nil {
		return q.err
	}
	q.enqueued = append(q.enqueued, memory.QueueMember{UID: uid, AgentID: agentID})
	q.debounce = append(q.debounce, debounceSec)
	return nil
}
func (q *recordingQueue) Claim(ctx context.Context, batchSize int) ([]memory.QueueMember, error) {
	return nil, nil
}
func (q *recordingQueue) Size(ctx context.Context) (int, error) { return 0, nil }

func newMiddleware(t *testing.T) (*memory.RedisQueue, *recordingQueue, memory.Middleware, *redisstore.Client) {
	t.Helper()
	rdb := newRedisClient(t)
	q := memory.NewRedisQueue(rdb.Client)
	rq := &recordingQueue{}
	mw := memory.NewMiddleware(rq, rdb.Client, memory.MiddlewareConfig{
		ContextTTLSeconds: 300, DebounceSeconds: 30,
	}, nil)
	return q, rq, mw, rdb
}

// Scenario: success run + uid 非空 → SET memory:ctx + ZADD 入队。
func TestMiddleware_OnRunEndEnqueues(t *testing.T) {
	_, rq, mw, rdb := newMiddleware(t)
	ctx := context.Background()

	mw.OnRunEnd(ctx, memory.OnRunEndParams{
		UID: "u1", AgentID: "agent-A", ThreadID: "thread-1",
		Output: "I can help",
		InputMessages: []memory.Message{
			{Role: "user", Content: "hello"},
		},
	})

	require.Len(t, rq.enqueued, 1, "should enqueue once")
	require.Equal(t, "u1", rq.enqueued[0].UID)
	require.Equal(t, 30, rq.debounce[0])

	// The context key was SET (verify via the SAME redis the middleware wrote to).
	data, err := rdb.Client.Get(ctx, "memory:ctx:u1:agent-A:thread-1").Bytes()
	require.NoError(t, err)
	require.Contains(t, string(data), "hello")
	require.Contains(t, string(data), "I can help")
}

// Scenario: uid 缺失 → 不入队（Debug 日志）。
func TestMiddleware_OnRunEndSkipsNoUID(t *testing.T) {
	_, rq, mw, _ := newMiddleware(t)
	mw.OnRunEnd(context.Background(), memory.OnRunEndParams{
		UID: "", AgentID: "agent-A", ThreadID: "thread-1",
		InputMessages: []memory.Message{{Role: "user", Content: "x"}},
	})
	require.Empty(t, rq.enqueued, "no uid → no enqueue")
}

// Scenario: eval thread_id 前缀 → 不入队。
func TestMiddleware_OnRunEndSkipsEval(t *testing.T) {
	_, rq, mw, _ := newMiddleware(t)
	mw.OnRunEnd(context.Background(), memory.OnRunEndParams{
		UID: "u1", AgentID: "agent-A", ThreadID: "eval-scenario-1",
		InputMessages: []memory.Message{{Role: "user", Content: "x"}},
	})
	require.Empty(t, rq.enqueued, "eval thread → no enqueue")
}

// Scenario: 空对话 → 不入队。
func TestMiddleware_OnRunEndSkipsEmptyDialogue(t *testing.T) {
	_, rq, mw, _ := newMiddleware(t)
	mw.OnRunEnd(context.Background(), memory.OnRunEndParams{
		UID: "u1", AgentID: "agent-A", ThreadID: "thread-1",
		InputMessages: nil,
		Output:        "",
	})
	require.Empty(t, rq.enqueued, "empty dialogue → no enqueue")
}
