//go:build integration

package checkpoint_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/worker/checkpoint"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// newPool migrates a fresh pgvector container and returns a pgxpool over it
// (auto-closed). The checkpoint store only needs a pool, not the full pg.Client
// (no pgvector check is relevant here), so we skip pg.Open and parse the DSN
// directly.
func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)
	pool, err := pgxpool.New(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// Scenario: Get 未命中 → (nil, false, nil)（eino 视为"无历史，全新开始"）。
func TestPGStore_GetMiss(t *testing.T) {
	s := checkpoint.NewPGStore(newPool(t))
	data, ok, err := s.Get(context.Background(), "thread-no-such")
	if err != nil {
		t.Fatalf("Get miss returned error: %v", err)
	}
	if ok {
		t.Fatal("ok = true on miss, want false")
	}
	if data != nil {
		t.Fatalf("data = %v, want nil on miss", data)
	}
}

// Scenario: Set + Get 往返——blob 原样存取（eino 的 gob 二进制）。
func TestPGStore_SetGetRoundTrip(t *testing.T) {
	s := checkpoint.NewPGStore(newPool(t))
	ctx := context.Background()
	blob := []byte{0x01, 0x02, 0x03, 0xFF, 0x00, 0xAB}

	if err := s.Set(ctx, "thread-1", blob); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, ok, err := s.Get(ctx, "thread-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !ok {
		t.Fatal("ok = false after Set, want true")
	}
	if string(got) != string(blob) {
		t.Fatalf("blob mismatch: got %v, want %v", got, blob)
	}
}

// Scenario: Set 上覆盖——同一 id 重复 Set 保留最新（ON CONFLICT UPDATE）。
func TestPGStore_SetOverwrites(t *testing.T) {
	s := checkpoint.NewPGStore(newPool(t))
	ctx := context.Background()

	if err := s.Set(ctx, "thread-2", []byte("first")); err != nil {
		t.Fatalf("Set first: %v", err)
	}
	if err := s.Set(ctx, "thread-2", []byte("second")); err != nil {
		t.Fatalf("Set second: %v", err)
	}
	got, ok, err := s.Get(ctx, "thread-2")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !ok || string(got) != "second" {
		t.Fatalf("after overwrite got %q (ok=%v), want second", got, ok)
	}
}

// Scenario: 不同 id 互不干扰。
func TestPGStore_Isolation(t *testing.T) {
	s := checkpoint.NewPGStore(newPool(t))
	ctx := context.Background()
	_ = s.Set(ctx, "a", []byte("A"))
	_ = s.Set(ctx, "b", []byte("B"))

	ga, _, _ := s.Get(ctx, "a")
	gb, _, _ := s.Get(ctx, "b")
	if string(ga) != "A" || string(gb) != "B" {
		t.Fatalf("isolation failed: a=%q b=%q", ga, gb)
	}
}
