//go:build integration

package memory_test

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/PheromoneAI/pheromoneai/internal/memory"
)

// Scenario: 同一 (uid, agent_id) 多次入队 → Sorted Set 仅一条，score 更新为最新。
func TestRedisQueue_EnqueueCoalesces(t *testing.T) {
	ctx := context.Background()
	rdb := newRedisClient(t)
	q := memory.NewRedisQueue(rdb.Client)

	clock := time.Unix(1000, 0)
	q.SetNow(func() time.Time { return clock })

	require.NoError(t, q.Enqueue(ctx, "u1", "agent-A", 30))
	clock = clock.Add(5 * time.Second) // t=1005
	require.NoError(t, q.Enqueue(ctx, "u1", "agent-A", 30))

	size, err := q.Size(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, size, "repeated enqueue must coalesce to one member")

	// The score is the latest (1005 + 30 = 1035), not the first (1030): a claim
	// before t=1035 must return nothing.
	q.SetNow(func() time.Time { return time.Unix(1034, 0) })
	claimed, err := q.Claim(ctx, 5)
	require.NoError(t, err)
	require.Empty(t, claimed, "member not yet due (debounce reset)")

	q.SetNow(func() time.Time { return time.Unix(1035, 0) })
	claimed, err = q.Claim(ctx, 5)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	require.Equal(t, "u1", claimed[0].UID)
	require.Equal(t, "agent-A", claimed[0].AgentID)
}

// Scenario: 多 Pod 并发 Claim → 每个 member 仅被一个 Pod 认领。
func TestRedisQueue_ConcurrentClaimNoOverlap(t *testing.T) {
	ctx := context.Background()
	rdb := newRedisClient(t)
	q := memory.NewRedisQueue(rdb.Client)

	// Enqueue 20 distinct members, all due now.
	for i := 0; i < 20; i++ {
		require.NoError(t, q.Enqueue(ctx, "u"+strconv.Itoa(i), "agent-X", 0))
	}

	const pods = 4
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		all  []memory.QueueMember
		dups = map[string]int{}
	)
	wg.Add(pods)
	for p := 0; p < pods; p++ {
		go func() {
			defer wg.Done()
			claimed, err := q.Claim(ctx, 20)
			if err != nil {
				return
			}
			mu.Lock()
			all = append(all, claimed...)
			mu.Unlock()
		}()
	}
	wg.Wait()

	// Every claimed member must be unique (ZREM atomicity: a member is removed
	// by exactly one Pod).
	require.Len(t, all, 20, "all 20 members should be claimed exactly once")
	for _, m := range all {
		key := m.UID + ":" + m.AgentID
		dups[key]++
		if dups[key] > 1 {
			t.Errorf("member %s claimed more than once", key)
		}
	}

	size, err := q.Size(ctx)
	require.NoError(t, err)
	require.Zero(t, size, "queue should be empty after all members claimed")
}

// Scenario: Claim 在 batchSize 内限量返回。
func TestRedisQueue_ClaimBatchSize(t *testing.T) {
	ctx := context.Background()
	rdb := newRedisClient(t)
	q := memory.NewRedisQueue(rdb.Client)

	for i := 0; i < 7; i++ {
		require.NoError(t, q.Enqueue(ctx, "u"+strconv.Itoa(i), "agent-X", 0))
	}
	claimed, err := q.Claim(ctx, 5)
	require.NoError(t, err)
	require.Len(t, claimed, 5, "Claim must respect batchSize")

	remaining, err := q.Size(ctx)
	require.NoError(t, err)
	require.Equal(t, 2, remaining)
}
