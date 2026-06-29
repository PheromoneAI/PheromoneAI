package memory

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// QueueKey is the Redis Sorted Set that schedules memory extraction. member =
// "{uid}:{agent_id}", score = the earliest time the member may be processed
// (now + debounce). ZADD's update-members semantics coalesce repeated enqueues
// of the same (uid, agent_id) within the debounce window.
const QueueKey = "memory:queue"

// QueueMember is one claimed (uid, agent_id) pair parsed from a Sorted Set
// member.
type QueueMember struct {
	UID     string
	AgentID string
}

// ErrQueueMemberMalformed signals a member string that did not split into
// "uid:agent_id". The extractor logs and skips it (it cannot be processed).
var ErrQueueMemberMalformed = errors.New("memory: malformed queue member")

// Queue is the distributed debounce queue surface. Implementations:
// RedisQueue (prod, multi-Pod via ZREM atomicity).
type Queue interface {
	// Enqueue schedules (uid, agent_id) for extraction after debounceSec. Repeated
	// enqueues within the window reset the score (debounce coalescing).
	Enqueue(ctx context.Context, uid, agentID string, debounceSec int) error
	// Claim returns up to batchSize members whose score is <= now, atomically
	// removing each from the set (ZREM returns 1 = claimed, 0 = lost the race).
	Claim(ctx context.Context, batchSize int) ([]QueueMember, error)
	// Size returns the current member count (ZCARD) for the queue_size gauge.
	Size(ctx context.Context) (int, error)
}

// RedisQueue implements Queue with a Redis Sorted Set. It uses ZRANGEBYSCORE to
// find due members and ZREM to atomically claim them — no Lua script (ZREM is
// already atomic; multi-Pod races resolve to one winner per member).
type RedisQueue struct {
	rdb *redis.Client
	now func() time.Time
}

// NewRedisQueue builds a RedisQueue. now is injectable for deterministic tests
// (production uses time.Now).
func NewRedisQueue(rdb *redis.Client) *RedisQueue {
	return &RedisQueue{rdb: rdb, now: time.Now}
}

// SetNow overrides the clock (tests only) so score/claim assertions are
// deterministic without sleeping.
func (q *RedisQueue) SetNow(now func() time.Time) { q.now = now }

// Enqueue ZADDs the member with score = now + debounce. ZADD's default GT/LT
// behavior updates an existing member's score, so a second enqueue within the
// window resets the timer (debounce coalescing per the spec scenario).
func (q *RedisQueue) Enqueue(ctx context.Context, uid, agentID string, debounceSec int) error {
	member := memberKey(uid, agentID)
	score := float64(q.now().Unix()) + float64(debounceSec)
	if err := q.rdb.ZAdd(ctx, QueueKey, redis.Z{Score: score, Member: member}).Err(); err != nil {
		return fmt.Errorf("zadd memory queue: %w", err)
	}
	return nil
}

// Claim returns due members (score <= now) and atomically removes each. ZREM
// returning 0 means another Pod claimed it first — that member is skipped. This
// is the spec's multi-Pod mutual-exclusion mechanism.
func (q *RedisQueue) Claim(ctx context.Context, batchSize int) ([]QueueMember, error) {
	now := float64(q.now().Unix())
	members, err := q.rdb.ZRangeArgs(ctx, redis.ZRangeArgs{
		Key:     QueueKey,
		Start:   "-inf",
		Stop:    strconv.FormatFloat(now, 'f', -1, 64),
		ByScore: true,
		Count:   int64(batchSize),
	}).Result()
	if err != nil {
		return nil, fmt.Errorf("zrange memory queue: %w", err)
	}
	claimed := make([]QueueMember, 0, len(members))
	for _, m := range members {
		// ZREM returns the number of elements removed (1 = this Pod won the race).
		removed, err := q.rdb.ZRem(ctx, QueueKey, m).Result()
		if err != nil {
			return claimed, fmt.Errorf("zrem memory queue: %w", err)
		}
		if removed == 0 {
			continue // another Pod claimed it first
		}
		mem, err := parseMember(m)
		if err != nil {
			// A malformed member should not block the queue; drop it (already ZREM'd).
			continue
		}
		claimed = append(claimed, mem)
	}
	return claimed, nil
}

// Size returns ZCARD (the queue_size gauge source).
func (q *RedisQueue) Size(ctx context.Context) (int, error) {
	n, err := q.rdb.ZCard(ctx, QueueKey).Result()
	if err != nil {
		return 0, fmt.Errorf("zcard memory queue: %w", err)
	}
	return int(n), nil
}

// memberKey formats the Sorted Set member as "{uid}:{agent_id}".
func memberKey(uid, agentID string) string {
	return uid + ":" + agentID
}

// parseMember splits "{uid}:{agent_id}". A member with no colon, or an empty
// uid/agent_id, is malformed.
func parseMember(member string) (QueueMember, error) {
	idx := strings.Index(member, ":")
	if idx <= 0 || idx == len(member)-1 {
		return QueueMember{}, fmt.Errorf("%w: %q", ErrQueueMemberMalformed, member)
	}
	return QueueMember{UID: member[:idx], AgentID: member[idx+1:]}, nil
}
