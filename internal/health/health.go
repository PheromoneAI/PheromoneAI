// Package health implements the readiness check shared by admin, gateway, and
// worker. It is deliberately free of gin so the worker (which uses a plain
// net/http mux) can reuse the exact same check as the gin-based binaries.
//
// Two probes:
//
//	/health (liveness)   — always OK; never checks dependencies. A flaky DB
//	                       should stop traffic, not restart the pod.
//	/ready  (readiness)  — pings PG and Redis concurrently; 503 if either is
//	                       unreachable. Bounded to 3s so K8s never hangs on it.
package health

import (
	"context"
	"sync"
	"time"
)

// Pinger is the minimal dependency surface a readiness check needs. Both
// internal/store/pg.Client and internal/store/redis.Client satisfy it via their
// Ping(ctx) error methods; declaring it here (consumer-side interface) keeps
// health from importing either store package.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Deps holds the dependencies readiness pings. Either may be nil; a nil dep is
// reported as "skipped" rather than failing the check, so a binary that does
// not use one store (none today, but reserved) still reports readiness.
type Deps struct {
	PG    Pinger
	Redis Pinger
}

// checkTimeout bounds a readiness probe so a hung dependency cannot stall K8s.
// 3s matches the spec; PG/Redis pings are sub-second when healthy.
const checkTimeout = 3 * time.Second

// Result is the JSON body for /ready. Each dependency reports "ok", an error
// string, or "skipped" when the dep was not configured. Ready is true only when
// every configured dep pings successfully.
type Result struct {
	Status   string `json:"status"`
	Postgres string `json:"postgres"`
	Redis    string `json:"redis"`
}

// Ready is the ready body when all deps are healthy.
const Ready = "ready"

// NotReady is the ready body when any dep is unhealthy.
const NotReady = "not_ready"

// Check pings PG and Redis concurrently within a 3s deadline and returns the
// result plus true when every configured dependency is reachable. A nil dep is
// treated as "skipped" (not a failure).
func Check(ctx context.Context, deps Deps) (Result, bool) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()

	var wg sync.WaitGroup
	res := Result{Status: Ready, Postgres: "ok", Redis: "ok"}

	if deps.PG != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := deps.PG.Ping(ctx); err != nil {
				res.Postgres = "error: " + err.Error()
				res.Status = NotReady
			}
		}()
	} else {
		res.Postgres = "skipped"
	}

	if deps.Redis != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := deps.Redis.Ping(ctx); err != nil {
				res.Redis = "error: " + err.Error()
				res.Status = NotReady
			}
		}()
	} else {
		res.Redis = "skipped"
	}

	wg.Wait()
	return res, res.Status == Ready
}
