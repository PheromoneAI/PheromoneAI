//go:build integration

package worker_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/model"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
	"github.com/PheromoneAI/pheromoneai/internal/worker"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// e2eFixture wires a real PG + Redis + streambridge + runner with a scripted
// eino agent (no live LLM). The pool claims a pending run, the runner streams
// events, the terminal state lands in runs, and run_events is flushed.
type e2eFixture struct {
	pgClient *pg.Client
	rdb      *redisstore.Client
	store    *pg.WorkerStore
	agents   *pg.AgentStore
	pub      streambridge.Publisher
	sub      streambridge.Subscriber
}

func newE2E(t *testing.T) *e2eFixture {
	t.Helper()
	ctx := context.Background()
	hp := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, hp.ConnString)
	c, err := pg.Open(ctx, pgConfigFromConn(t, hp.ConnString))
	if err != nil {
		t.Fatalf("pg.Open: %v", err)
	}
	t.Cleanup(c.Close)

	hr := dbtest.NewRedis(ctx, t)
	rdb, err := redisstore.Open(ctx, redisstore.Config{URL: hr.URL})
	if err != nil {
		t.Fatalf("redis open: %v", err)
	}
	t.Cleanup(func() { _ = rdb.Close() })

	pub, err := streambridge.NewPublisher(rdb, streambridge.PublisherOptions{
		Backend: streambridge.BackendRedis,
		Window:  20 * time.Millisecond, MaxBuffer: 1000, MaxLen: 5000, TTL: time.Hour,
	})
	if err != nil {
		t.Fatalf("publisher: %v", err)
	}
	t.Cleanup(func() { _ = pub.Close() })
	sub, err := streambridge.NewSubscriber(rdb, streambridge.SubscriberOptions{Backend: streambridge.BackendRedis})
	if err != nil {
		t.Fatalf("subscriber: %v", err)
	}
	t.Cleanup(func() { _ = sub.Close() })

	// Seed a team + user + a team_models row (agents.model_name FK ->
	// team_models.id) + a published agent.
	if _, err := c.Pool.Exec(ctx, `
		INSERT INTO users (user_id) VALUES ('u1') ON CONFLICT DO NOTHING;
		INSERT INTO teams (team_id, name, created_by) VALUES ('t1','T','u1') ON CONFLICT DO NOTHING;
		INSERT INTO team_models (id, team_id, name, provider, model_name, api_key_encrypted, created_by)
		VALUES ('tm-1','t1','m','openai','gpt-4o','enc','u1') ON CONFLICT DO NOTHING;
		INSERT INTO agents (agent_id, name, team_id, status, model_name, soul, created_by)
		VALUES ('a1','n','t1','published','tm-1','be helpful','u1') ON CONFLICT DO NOTHING;`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	return &e2eFixture{
		pgClient: c, rdb: rdb,
		store:  pg.NewWorkerStore(c.Pool),
		agents: pg.NewAgentStore(c.Pool),
		pub:    pub, sub: sub,
	}
}

// seedPendingRun inserts a pending run for the e2e agent.
func (f *e2eFixture) seedPendingRun(t *testing.T, runID string) {
	t.Helper()
	in, _ := json.Marshal([]map[string]string{{"role": "user", "content": "hi"}})
	_, err := f.pgClient.Pool.Exec(context.Background(), `
		INSERT INTO runs (run_id, thread_id, assistant_id, source, input, status)
		VALUES ($1, $2, 'a1', 'api', $3::jsonb, 'pending')`,
		runID, "th-"+runID, string(in))
	if err != nil {
		t.Fatalf("seed run: %v", err)
	}
}

func runStatusE2E(t *testing.T, f *e2eFixture, runID string) string {
	t.Helper()
	var status string
	if err := f.pgClient.Pool.QueryRow(context.Background(),
		`SELECT status FROM runs WHERE run_id=$1`, runID).Scan(&status); err != nil {
		t.Fatalf("read run %s: %v", runID, err)
	}
	return status
}

// Scenario: 端到端——pool 抢 pending → scripted agent 推 token → runs success +
// run_events 落库 + Redis stream 有事件。
func TestE2E_PoolRunnerSuccess(t *testing.T) {
	f := newE2E(t)
	f.seedPendingRun(t, "r-e2e-1")
	events := []*adk.AgentEvent{
		{Output: &adk.AgentOutput{MessageOutput: &adk.MessageVariant{
			Role: schema.Assistant,
			Message: &schema.Message{
				Role:         schema.Assistant,
				Content:      "hello world",
				ResponseMeta: &schema.ResponseMeta{Usage: &schema.TokenUsage{PromptTokens: 5, CompletionTokens: 3, TotalTokens: 8}},
			},
		}}},
	}

	runner := worker.NewRunner(
		f.agents, &e2eModelLoader{}, &e2ePluginLoader{}, f.pub, f.sub, nil, f.store, nil, worker.DefaultRunnerConfig(),
	)
	runner.SetAgentBuilder(func(_ context.Context, _ agent.AgentRow, _ model.EinoChatModel, _ []tool.BaseTool) (adk.TypedAgent[*schema.Message], error) {
		return &scriptedAgent{events: events}, nil
	})
	pool := worker.NewPool(worker.PoolConfig{Concurrency: 1, FetchIdleSleep: 5 * time.Millisecond, ShutdownTimeout: time.Second}, "w-e2e", f.store, runner)

	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = pool.Run(ctx) }()

	// Wait for the run to reach success.
	waitForStatus(t, f, "r-e2e-1", "success", 5*time.Second)
	cancel()

	var n int
	if err := f.pgClient.Pool.QueryRow(context.Background(),
		`SELECT count(*) FROM run_events WHERE run_id='r-e2e-1'`).Scan(&n); err != nil {
		t.Fatalf("count run_events: %v", err)
	}
	if n == 0 {
		t.Fatal("run_events not flushed")
	}
	streamLen, err := f.rdb.XLen(context.Background(), "run:r-e2e-1:stream").Result()
	if err != nil {
		t.Fatalf("XLen: %v", err)
	}
	if streamLen == 0 {
		t.Fatal("Redis stream empty — events not published")
	}
}

// Scenario: cancel——发 PubSub cancel → run 变 cancelled。
func TestE2E_Cancel(t *testing.T) {
	f := newE2E(t)
	f.seedPendingRun(t, "r-e2e-2")

	runner := worker.NewRunner(
		f.agents, &e2eModelLoader{}, &e2ePluginLoader{}, f.pub, f.sub, nil, f.store, nil, worker.DefaultRunnerConfig(),
	)
	started := make(chan struct{})
	runner.SetAgentBuilder(func(_ context.Context, _ agent.AgentRow, _ model.EinoChatModel, _ []tool.BaseTool) (adk.TypedAgent[*schema.Message], error) {
		return &cancelBlockAgent{started: started}, nil
	})
	pool := worker.NewPool(worker.PoolConfig{Concurrency: 1, FetchIdleSleep: 5 * time.Millisecond, ShutdownTimeout: time.Second}, "w-e2e", f.store, runner)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = pool.Run(ctx) }()

	<-started
	// Give the watchCancel goroutine a moment to start its XREAD before
	// publishing. The cancel Stream is durable and XREAD starts from "0", so a
	// cancel sent before the read lands is still delivered — the sleep just
	// keeps the test deterministic rather than racing the goroutine startup.
	time.Sleep(150 * time.Millisecond)
	go func() { _ = f.pub.PublishCancel(context.Background(), "r-e2e-2") }()
	waitForStatus(t, f, "r-e2e-2", "cancelled", 5*time.Second)
}

func waitForStatus(t *testing.T, f *e2eFixture, runID, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if runStatusE2E(t, f, runID) == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("run %s never reached %s (status=%s)", runID, want, runStatusE2E(t, f, runID))
}

// --- e2e fakes (worker_test package; the internal-test fakes are not visible) ---

type e2eModelLoader struct{}

func (e2eModelLoader) LoadEinoModel(context.Context, string) (model.EinoChatModel, string, error) {
	return nil, "openai", nil
}

type e2ePluginLoader struct{}

func (e2ePluginLoader) LoadCapabilities(context.Context, string) (*plugin.AgentCapabilities, error) {
	return &plugin.AgentCapabilities{}, nil
}

type scriptedAgent struct{ events []*adk.AgentEvent }

func (a *scriptedAgent) Name(context.Context) string        { return "scripted" }
func (a *scriptedAgent) Description(context.Context) string { return "scripted" }
func (a *scriptedAgent) Run(_ context.Context, _ *adk.AgentInput, _ ...adk.AgentRunOption) *adk.AsyncIterator[*adk.AgentEvent] {
	iter, gen := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	go func() {
		for _, e := range a.events {
			gen.Send(e)
		}
		gen.Close()
	}()
	return iter
}

type cancelBlockAgent struct{ started chan struct{} }

func (a *cancelBlockAgent) Name(context.Context) string        { return "cb" }
func (a *cancelBlockAgent) Description(context.Context) string { return "cb" }
func (a *cancelBlockAgent) Run(ctx context.Context, _ *adk.AgentInput, _ ...adk.AgentRunOption) *adk.AsyncIterator[*adk.AgentEvent] {
	close(a.started)
	iter, gen := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	go func() {
		<-ctx.Done()
		gen.Send(&adk.AgentEvent{Err: context.Canceled})
		gen.Close()
	}()
	return iter
}

// pgConfigFromConn parses a postgres:// URL into a pg.Config. Kept local because
// the pg package's configFromConnString helper lives in its own _test package.
func pgConfigFromConn(t *testing.T, connStr string) pg.Config {
	t.Helper()
	u, p, host, port, db, ok := parsePgURL(connStr)
	if !ok {
		t.Fatalf("parse pg url %q", connStr)
	}
	return pg.Config{
		User: u, Password: p, Host: host, Port: port, Name: db,
		SSLMode: "disable", MaxConns: 5, MinConns: 1, StatementTimeout: 30 * time.Second,
	}
}

// parsePgURL splits postgres://user:pass@host:port/db into parts.
func parsePgURL(s string) (user, pass, host string, port int, db string, ok bool) {
	const pref = "postgres://"
	if len(s) <= len(pref) || s[:len(pref)] != pref {
		return
	}
	rest := s[len(pref):]
	at := -1
	for i := 0; i < len(rest); i++ {
		if rest[i] == '@' {
			at = i
			break
		}
	}
	if at < 0 {
		return
	}
	creds := rest[:at]
	hostpart := rest[at+1:]
	user = creds
	for i := 0; i < len(creds); i++ {
		if creds[i] == ':' {
			user, pass = creds[:i], creds[i+1:]
			break
		}
	}
	slash := -1
	for i := 0; i < len(hostpart); i++ {
		if hostpart[i] == '/' {
			slash = i
			break
		}
	}
	hp := hostpart
	if slash >= 0 {
		hp = hostpart[:slash]
		db = hostpart[slash+1:]
	}
	// Strip any query string (e.g. "?sslmode=disable") from db.
	for i := 0; i < len(db); i++ {
		if db[i] == '?' {
			db = db[:i]
			break
		}
	}
	for i := 0; i < len(hp); i++ {
		if hp[i] == ':' {
			host = hp[:i]
			port = atoi(hp[i+1:])
			ok = true
			return
		}
	}
	host = hp
	ok = true
	return
}

func atoi(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			break
		}
		n = n*10 + int(s[i]-'0')
	}
	return n
}
