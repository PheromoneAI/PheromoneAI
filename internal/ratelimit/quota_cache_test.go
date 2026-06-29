package ratelimit

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestQuotaCache_HitAvoidsStore(t *testing.T) {
	store := &fakeStore{cfg: QuotaConfig{AgentID: "a1", Enabled: true, RPMLimit: 5}}
	c := newQuotaCache(store, 8, time.Hour, func() time.Time { return fixedNow })

	for i := 0; i < 3; i++ {
		got, err := c.Get(context.Background(), "a1")
		if err != nil {
			t.Fatalf("Get err = %v", err)
		}
		if got.RPMLimit != 5 {
			t.Errorf("RPMLimit = %d, want 5", got.RPMLimit)
		}
	}
	if store.gots != 1 {
		t.Errorf("store.Get called %d times, want 1 (cache hit)", store.gots)
	}
}

func TestQuotaCache_TTLExpiryReloads(t *testing.T) {
	store := &fakeStore{cfg: QuotaConfig{AgentID: "a1", Enabled: true, RPMLimit: 5}}
	now := fixedNow
	c := newQuotaCache(store, 8, 30*time.Second, func() time.Time { return now })

	if _, err := c.Get(context.Background(), "a1"); err != nil {
		t.Fatal(err)
	}
	// Within TTL — no reload.
	if _, err := c.Get(context.Background(), "a1"); err != nil {
		t.Fatal(err)
	}
	if store.gots != 1 {
		t.Errorf("gots = %d, want 1", store.gots)
	}
	// Advance past TTL → reload.
	now = now.Add(31 * time.Second)
	if _, err := c.Get(context.Background(), "a1"); err != nil {
		t.Fatal(err)
	}
	if store.gots != 2 {
		t.Errorf("gots = %d, want 2 after TTL expiry", store.gots)
	}
}

func TestQuotaCache_Invalidate(t *testing.T) {
	store := &fakeStore{cfg: QuotaConfig{AgentID: "a1", Enabled: true, RPMLimit: 5}}
	c := newQuotaCache(store, 8, time.Hour, func() time.Time { return fixedNow })

	if _, err := c.Get(context.Background(), "a1"); err != nil {
		t.Fatal(err)
	}
	c.Invalidate("a1")
	if _, err := c.Get(context.Background(), "a1"); err != nil {
		t.Fatal(err)
	}
	if store.gots != 2 {
		t.Errorf("gots = %d, want 2 (invalidate forced reload)", store.gots)
	}
}

func TestQuotaCache_StoreErrorPropagates(t *testing.T) {
	store := &fakeStore{err: errors.New("pg down")}
	c := newQuotaCache(store, 8, time.Hour, func() time.Time { return fixedNow })
	if _, err := c.Get(context.Background(), "a1"); err == nil {
		t.Error("err = nil, want pg down")
	}
}
