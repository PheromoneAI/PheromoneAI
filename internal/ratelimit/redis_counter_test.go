package ratelimit

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// fakeRedis is an in-memory RedisCmds implementing just enough for the counter.
// It records Incr/IncrBy/DecrBy so tests can assert keys + deltas, and honors
// Expire/ExpireAt by storing the deadline and TTL-derived keys. SCAN is faked
// by matching keys against a stored map.
type fakeRedis struct {
	values  map[string]int64     // counter values
	ttls    map[string]time.Time // expireAt deadlines
	expDurs map[string]time.Duration
	scanErr error
	getErr  error
	incrErr error
}

func newFakeRedis() *fakeRedis {
	return &fakeRedis{
		values:  map[string]int64{},
		ttls:    map[string]time.Time{},
		expDurs: map[string]time.Duration{},
	}
}

func (f *fakeRedis) Incr(_ context.Context, key string) *redis.IntCmd {
	cmd := redis.NewIntCmd(ctxBG())
	if f.incrErr != nil {
		cmd.SetErr(f.incrErr)
		return cmd
	}
	f.values[key]++
	cmd.SetVal(f.values[key])
	return cmd
}

func (f *fakeRedis) IncrBy(_ context.Context, key string, v int64) *redis.IntCmd {
	cmd := redis.NewIntCmd(ctxBG())
	if f.incrErr != nil {
		cmd.SetErr(f.incrErr)
		return cmd
	}
	f.values[key] += v
	cmd.SetVal(f.values[key])
	return cmd
}

func (f *fakeRedis) DecrBy(_ context.Context, key string, d int64) *redis.IntCmd {
	cmd := redis.NewIntCmd(ctxBG())
	f.values[key] -= d
	cmd.SetVal(f.values[key])
	return cmd
}

func (f *fakeRedis) Expire(_ context.Context, key string, d time.Duration) *redis.BoolCmd {
	f.expDurs[key] = d
	f.ttls[key] = time.Now().Add(d)
	return redis.NewBoolCmd(ctxBG())
}

func (f *fakeRedis) ExpireAt(_ context.Context, key string, tm time.Time) *redis.BoolCmd {
	f.ttls[key] = tm
	return redis.NewBoolCmd(ctxBG())
}

func (f *fakeRedis) Get(_ context.Context, key string) *redis.StringCmd {
	cmd := redis.NewStringCmd(ctxBG())
	if f.getErr != nil {
		cmd.SetErr(f.getErr)
		return cmd
	}
	v, ok := f.values[key]
	if !ok {
		cmd.SetErr(redis.Nil)
		return cmd
	}
	cmd.SetVal(strconv.FormatInt(v, 10))
	return cmd
}

func (f *fakeRedis) Scan(_ context.Context, cursor uint64, match string, _ int64) *redis.ScanCmd {
	if f.scanErr != nil {
		return redis.NewScanCmdResult(nil, 0, f.scanErr)
	}
	var ks []string
	for k := range f.values {
		// Cheap glob: pattern is "quota:{agent}:user:*:d:{date}".
		if matchesGlob(k, match) {
			ks = append(ks, k)
		}
	}
	sort.Strings(ks)
	return redis.NewScanCmdResult(ks, 0, nil)
}

// ctxBG returns context.Background() — fake cmd constructors need a ctx but the
// value is unused (SetVal overrides the result).
func ctxBG() context.Context { return context.Background() }

// matchesGlob handles only the "*" wildcard patterns the counter emits.
func matchesGlob(s, pat string) bool {
	star := indexByte(pat, '*')
	if star < 0 {
		return s == pat
	}
	prefix, suffix := pat[:star], pat[star+1:]
	return len(s) >= len(prefix)+len(suffix) &&
		s[:len(prefix)] == prefix &&
		s[len(s)-len(suffix):] == suffix
}

func indexByte(s string, b byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == b {
			return i
		}
	}
	return -1
}

func TestRedisCounter_IncrRPM_KeyAndTTL(t *testing.T) {
	f := newFakeRedis()
	c := NewRedisCounter(f)
	now := time.Date(2026, 6, 30, 12, 34, 56, 0, time.UTC)

	cnt, err := c.IncrRPM(context.Background(), "agent-1", now)
	if err != nil {
		t.Fatalf("IncrRPM err = %v", err)
	}
	if cnt != 1 {
		t.Errorf("count = %d, want 1", cnt)
	}
	wantKey := "quota:agent-1:rpm:202606301234"
	if f.values[wantKey] != 1 {
		t.Errorf("value at %s = %d, want 1; full map = %v", wantKey, f.values[wantKey], f.values)
	}
	if d := f.expDurs[wantKey]; d != 65*time.Second {
		t.Errorf("TTL = %v, want 65s", d)
	}
}

func TestRedisCounter_IncrUserDaily_KeyAndTTL(t *testing.T) {
	f := newFakeRedis()
	c := NewRedisCounter(f)
	now := time.Date(2026, 6, 30, 23, 59, 0, 0, time.UTC)

	if _, err := c.IncrUserDaily(context.Background(), "agent-1", "token:abc", now); err != nil {
		t.Fatalf("err = %v", err)
	}
	wantKey := "quota:agent-1:user:token:abc:d:20260630"
	if f.values[wantKey] != 1 {
		t.Errorf("value at %s = %d, want 1", wantKey, f.values[wantKey])
	}
	if d := f.expDurs[wantKey]; d != 25*time.Hour {
		t.Errorf("TTL = %v, want 25h", d)
	}
}

func TestRedisCounter_IncrUserHourly_KeyAndTTL(t *testing.T) {
	f := newFakeRedis()
	c := NewRedisCounter(f)
	now := time.Date(2026, 6, 30, 12, 34, 56, 0, time.UTC)

	if _, err := c.IncrUserHourly(context.Background(), "agent-1", "user:u1", now); err != nil {
		t.Fatalf("err = %v", err)
	}
	wantKey := "quota:agent-1:user:user:u1:h:2026063012"
	if f.values[wantKey] != 1 {
		t.Errorf("value at %s = %d, want 1", wantKey, f.values[wantKey])
	}
	if d := f.expDurs[wantKey]; d != 65*time.Minute {
		t.Errorf("TTL = %v, want 65min", d)
	}
}

func TestRedisCounter_IncrTokens_DeltaAndExpireAt(t *testing.T) {
	f := newFakeRedis()
	c := NewRedisCounter(f)
	now := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)

	// Pre-allocate 1000 on the month window.
	cnt, err := c.IncrTokens(context.Background(), "agent-1", WindowMonth, 1000, now)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if cnt != 1000 {
		t.Errorf("count = %d, want 1000", cnt)
	}
	wantKey := "quota:agent-1:tokens:month"
	if f.values[wantKey] != 1000 {
		t.Errorf("value = %d, want 1000", f.values[wantKey])
	}
	// EXPIREAT = first of next month 00:00:00 UTC.
	wantBoundary := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	if got := f.ttls[wantKey]; !got.Equal(wantBoundary) {
		t.Errorf("ExpireAt = %v, want %v", got, wantBoundary)
	}

	// Negative delta (reconcile correction) decrements.
	if _, err := c.IncrTokens(context.Background(), "agent-1", WindowMonth, -200, now); err != nil {
		t.Fatalf("err = %v", err)
	}
	if f.values[wantKey] != 800 {
		t.Errorf("after -200 value = %d, want 800", f.values[wantKey])
	}
}

func TestRedisCounter_DecrTokens(t *testing.T) {
	f := newFakeRedis()
	f.values["quota:agent-1:tokens:day"] = 1000
	c := NewRedisCounter(f)

	if err := c.DecrTokens(context.Background(), "agent-1", WindowDay, 1000); err != nil {
		t.Fatalf("err = %v", err)
	}
	if f.values["quota:agent-1:tokens:day"] != 0 {
		t.Errorf("value = %d, want 0", f.values["quota:agent-1:tokens:day"])
	}
}

func TestRedisCounter_RedisError(t *testing.T) {
	f := newFakeRedis()
	f.incrErr = errors.New("redis down")
	c := NewRedisCounter(f)

	if _, err := c.IncrRPM(context.Background(), "agent-1", time.Now()); err == nil {
		t.Error("IncrRPM err = nil, want error")
	}
}

func TestWindowBoundary(t *testing.T) {
	cases := []struct {
		name   string
		window Window
		now    time.Time
		want   time.Time
	}{
		{"day mid-month", WindowDay, time.Date(2026, 6, 15, 10, 30, 0, 0, time.UTC), time.Date(2026, 6, 16, 0, 0, 0, 0, time.UTC)},
		{"month last day", WindowMonth, time.Date(2026, 6, 30, 23, 59, 0, 0, time.UTC), time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)},
		{"month december rollover", WindowMonth, time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"week sunday → next monday", WindowWeek, time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC) /* Sunday */, time.Date(2026, 6, 29, 0, 0, 0, 0, time.UTC)},
		{"week monday → next monday", WindowWeek, time.Date(2026, 6, 29, 0, 0, 0, 0, time.UTC) /* Monday */, time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC)},
		{"week saturday → next monday", WindowWeek, time.Date(2026, 6, 27, 10, 0, 0, 0, time.UTC) /* Saturday */, time.Date(2026, 6, 29, 0, 0, 0, 0, time.UTC)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := windowBoundary(tc.window, tc.now)
			if !got.Equal(tc.want) {
				t.Errorf("windowBoundary(%s, %v) = %v, want %v", tc.window, tc.now, got, tc.want)
			}
		})
	}
}

func TestWindowBoundary_NonUTCInputNormalizes(t *testing.T) {
	// A non-UTC time must be normalized to UTC before computing the boundary.
	// CST(+8) 2026-06-30 22:00 == UTC 2026-06-30 14:00 → next day boundary is
	// 2026-07-01 00:00 UTC (NOT 06-30, which would be in the past).
	local := time.Date(2026, 6, 30, 22, 0, 0, 0, time.FixedZone("CST", 8*3600))
	got := windowBoundary(WindowDay, local)
	want := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestRedisCounter_TopCallers(t *testing.T) {
	f := newFakeRedis()
	now := time.Date(2026, 6, 30, 12, 0, 0, 0, time.UTC)
	c := NewRedisCounter(f)

	// Seed: token:abc=5, user:u1=3, user:u2=10.
	c.IncrUserDaily(context.Background(), "agent-1", "token:abc", now)
	c.IncrUserDaily(context.Background(), "agent-1", "token:abc", now)
	c.IncrUserDaily(context.Background(), "agent-1", "token:abc", now)
	c.IncrUserDaily(context.Background(), "agent-1", "token:abc", now)
	c.IncrUserDaily(context.Background(), "agent-1", "token:abc", now)
	for i := 0; i < 3; i++ {
		c.IncrUserDaily(context.Background(), "agent-1", "user:u1", now)
	}
	for i := 0; i < 10; i++ {
		c.IncrUserDaily(context.Background(), "agent-1", "user:u2", now)
	}
	// A different agent's key must be excluded.
	c.IncrUserDaily(context.Background(), "agent-2", "user:u1", now)

	got, err := c.TopCallers(context.Background(), "agent-1", now, 20)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3; %+v", len(got), got)
	}
	if got[0].Caller != "user:u2" || got[0].Count != 10 {
		t.Errorf("top = %+v, want user:u2/10", got[0])
	}
	if got[1].Caller != "token:abc" || got[1].Count != 5 {
		t.Errorf("#2 = %+v, want token:abc/5", got[1])
	}
	if got[2].Caller != "user:u1" || got[2].Count != 3 {
		t.Errorf("#3 = %+v, want user:u1/3", got[2])
	}
}

func TestRedisCounter_TopCallers_Limit(t *testing.T) {
	f := newFakeRedis()
	now := time.Date(2026, 6, 30, 12, 0, 0, 0, time.UTC)
	c := NewRedisCounter(f)
	for i := 0; i < 5; i++ {
		c.IncrUserDaily(context.Background(), "agent-1", "user:u"+strconv.Itoa(i), now)
	}
	got, err := c.TopCallers(context.Background(), "agent-1", now, 2)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(got) != 2 {
		t.Errorf("len = %d, want 2 (limit)", len(got))
	}
}

func TestCallerFromDailyKey(t *testing.T) {
	cases := []struct {
		key     string
		agentID string
		want    string
	}{
		{"quota:agent-1:user:token:abc:d:20260630", "agent-1", "token:abc"},
		{"quota:agent-1:user:user:u1:d:20260630", "agent-1", "user:u1"},
		{"quota:agent-2:user:token:abc:d:20260630", "agent-1", ""}, // wrong agent
		{"quota:agent-1:rpm:20260630", "agent-1", ""},              // wrong shape
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			got := callerFromDailyKey(tc.key, tc.agentID)
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
