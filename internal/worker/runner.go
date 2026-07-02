package worker

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/PheromoneAI/pheromoneai/internal/a2a"
	a2atools "github.com/PheromoneAI/pheromoneai/internal/a2a/tools"
	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/agent/callback"
	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/memory"
	"github.com/PheromoneAI/pheromoneai/internal/model"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
	"github.com/PheromoneAI/pheromoneai/internal/ratelimit"
	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
)

// a2aDiscoverStore is the catalog-read surface the a2a discover_agents tool
// needs (a subset of a2a.DiscoverStore). Declared here so the runner does not
// import the a2a tools package for the interface; the cmd main adapts the
// pg.AgentStore.
type a2aDiscoverStore = a2a.DiscoverStore

// AgentStore is the agent-read surface the runner needs (a subset of
// agent.Store). Declared here so a test can inject a fake without implementing
// the full store.
type AgentStore interface {
	GetAgentByID(ctx context.Context, agentID string) (agent.AgentRow, error)
}

// ModelLoader is the eino-model load surface (a subset of model.Loader).
type ModelLoader interface {
	LoadEinoModel(ctx context.Context, teamModelID string) (model.EinoChatModel, string, error)
}

// PluginLoader is the capability-load surface (a subset of plugin.Loader).
type PluginLoader interface {
	LoadCapabilities(ctx context.Context, agentID string) (*plugin.AgentCapabilities, error)
}

// Publisher is the streambridge Publisher surface (emit run events).
type Publisher interface {
	Publish(ctx context.Context, runID, eventType string, data []byte) error
	PublishEnd(ctx context.Context, runID string, endData []byte) error
	PublishStatus(ctx context.Context, runID, status string) error
}

// RunnerConfig tunes the runner. Retry configures eino's ModelRetryConfig
// (5xx/network backoff); MaxIterations caps the ReAct loop; StreamTimeout bounds
// a stuck run (the pool's ctx is the hard limit).
type RunnerConfig struct {
	MaxIterations int
	Retry         RetryConfig
}

// RetryConfig tunes eino's ModelRetryConfig (the spec's "5xx → 500ms/1s/2s × 3"
// is delegated to eino's built-in retry, not a hand-rolled wrapper).
type RetryConfig struct {
	MaxRetries int
	Backoffs   []time.Duration // 500ms / 1s / 2s
}

// DefaultRunnerConfig is the spec's retry policy: 3 retries at 500ms/1s/2s.
func DefaultRunnerConfig() RunnerConfig {
	return RunnerConfig{
		MaxIterations: 20,
		Retry: RetryConfig{
			MaxRetries: 3,
			Backoffs:   []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second},
		},
	}
}

// Runner builds an eino agent per run and streams its events through the
// streambridge Publisher, persisting the terminal state + run_events audit. It
// implements Pool's Runner interface.
type Runner struct {
	agents   AgentStore
	models   ModelLoader
	plugins  PluginLoader
	pub      Publisher
	sub      CancelSubscriber
	cpStore  adk.CheckPointStore
	store    WorkerStore
	registry *CancelRegistry // nil → cancel fallback disabled (main channel only)
	metrics  *Metrics
	cfg      RunnerConfig
	logger   *slog.Logger
	now      func() time.Time
	// callbackSigner signs async-MCP ref_tokens; callbackBaseURL is the gateway
	// URL the Worker hands callback-enabled MCP tools. Both are nil/empty until
	// the eino MCP client lands (a later proposal); today buildTools only
	// exposes builtin ToolGroup tools and does not consume them. The pure
	// helpers live in mcp_callback.go and are unit-tested.
	callbackSigner  *callback.RefTokenSigner
	callbackBaseURL string
	// a2a: the A2A tools (a2a_call + discover_agents) are injected into every
	// Agent regardless of tool_groups. a2aDiscover is the catalog store;
	// a2aGateway is the Gateway-call surface (HTTP + Redis wait); a2aSigner mints
	// the per-run Service Token. All nil → A2A tools disabled (pre-A2A worker or
	// tests). a2aMetrics records the A2A Prometheus instruments.
	a2aDiscover a2aDiscoverStore
	a2aGateway  a2a.A2AGateway
	a2aSigner   *a2a.ServiceTokenSigner
	a2aMetrics  a2a.Metrics
	// a2aAsyncBack is the async-callback inject surface: FindCallerRun resolves
	// the caller's thread/agent, InsertInjectRun writes the a2a_result inject run
	// back into the caller's thread. a2aCreator generates the inject run_id. All
	// nil → async A2A callback disabled (the run still finishes; the caller just
	// does not receive an external_event). The cmd main wires the shared RunStore
	// (which implements both a2a.A2ARunStore and run.CallbackStore) + a Creator.
	a2aAsyncBack a2a.A2ARunStore
	a2aInject    run.CallbackStore
	a2aCreator   *run.Creator
	// agentBuilder is overridable in tests to skip the real eino agent build
	// (which needs a live LLM). Production leaves it nil → buildEinoAgent.
	agentBuilder func(ctx context.Context, ag agent.AgentRow, cm model.EinoChatModel, tools []tool.BaseTool) (adkAgent, error)
	// evalEngine, when set, takes over a runs row whose metadata_json carries
	// an eval_run_id (the Worker's dispatch hook in Execute). nil → eval runs
	// fall through to the default eino runner (back-compat for older binaries).
	// Declared as a consumer-side interface so tests can mock it without the
	// concrete *eval.Engine (and to avoid a worker→eval import cycle at the
	// field type level — the eval package is imported only by eval_executor.go).
	evalEngine evalEngine
	// memoryRetriever injects cross-session memories into the agent SOUL at run
	// start; memoryMiddleware enqueues the dialogue for extraction on run success.
	// Both are nil when memory is disabled (no-op). Wired via SetMemoryDeps.
	memoryRetriever  memory.Retriever
	memoryMiddleware memory.Middleware
	// quotaReconciler, when set, corrects the Gateway's token pre-allocation
	// against the real run usage after a run reaches a terminal state. nil →
	// no reconciliation (older binary / tests). Declared as a consumer-side
	// interface so tests can mock it without the concrete *ratelimit.Reconciler.
	quotaReconciler quotaReconciler
}

// evalEngine is the Worker-side surface of eval.Engine. The real *eval.Engine
// satisfies it structurally (Run(ctx, evalRunID) error). Declared here (not
// imported from eval) so the Runner can hold/mock it without every runner_test
// pulling in the eval package; eval_executor.go wires the concrete type.
type evalEngine interface {
	Run(ctx context.Context, evalRunID string) error
}

// quotaReconciler is the Worker-side surface of ratelimit.Reconciler. The real
// *ratelimit.Reconciler satisfies it structurally. Declared here so the Runner
// can hold/mock it without pulling the ratelimit package into every test.
type quotaReconciler interface {
	Reconcile(ctx context.Context, in ratelimit.ReconcileInput)
}

// adkAgent is the eino agent surface the runner drives. It is an alias of
// adk.TypedAgent[*schema.Message] so the real *adk.ChatModelAgent satisfies it
// AND it can be passed to adk.NewRunner. A test substitutes a scripted
// implementation (Name/Description/Run) without a live LLM.
type adkAgent = adk.TypedAgent[*schema.Message]

// NewRunner builds a Runner. metrics may be nil (no-op). The CheckPointStore
// may be nil (no resume — a fresh run every time, cancel-with-checkpoint
// disabled).
func NewRunner(
	agents AgentStore, models ModelLoader, plugins PluginLoader,
	pub Publisher, sub CancelSubscriber, cpStore adk.CheckPointStore,
	store WorkerStore, metrics *Metrics, cfg RunnerConfig,
) *Runner {
	if metrics == nil {
		metrics = noopMetrics()
	}
	return &Runner{
		agents:  agents,
		models:  models,
		plugins: plugins,
		pub:     pub,
		sub:     sub,
		cpStore: cpStore,
		store:   store,
		metrics: metrics,
		cfg:     cfg,
		logger:  slog.Default(),
		now:     time.Now,
	}
}

// Execute runs one claimed task end-to-end. The load order is fixed by the
// spec: Agent → status check → Model → Capabilities → eino agent → cancel
// subscription → Run/Resume → event forward → terminal update + run_events.
// A load failure short-circuits to a failed terminal write + PublishEnd(failed).
func (r *Runner) Execute(ctx context.Context, task Run) error {
	start := r.now()

	// Eval dispatch: a runs row carrying metadata_json.eval_run_id is an eval
	// trigger run. Hand it to the eval Engine (which writes eval_runs, NOT the
	// runs table), then mark the trigger run terminal. The trigger run is NOT
	// run through the default eino agent (spec: "SHALL NOT 走默认 Agent
	// runner.Execute"), does NOT PublishEnd (eval progress rides a separate
	// Pub/Sub channel), and does NOT flush run_events — its only job was to
	// surface the eval run to a worker.
	if evalRunID := readEvalRunID(task.MetadataJSON); evalRunID != "" && r.evalEngine != nil {
		err := r.evalEngine.Run(ctx, evalRunID)
		r.finalizeEvalTriggerRun(ctx, task, start, err)
		return nil
	}

	// Per-run ctx: cancelled by the cancel monitor OR the pool's ctx. The eino
	// runner observes this ctx and exits on cancel.
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Collect events for the run_events terminal flush + emit them via the
	// Publisher in real time. The converter owns the seq counter.
	var (
		collected []RunEventRecord
		colMu     sync.Mutex
	)
	conv := newEventConverter(func(eventType string, data []byte) {
		colMu.Lock()
		collected = append(collected, RunEventRecord{Seq: parseSeq(data), EventType: eventType, Payload: data})
		colMu.Unlock()
		if err := r.pub.Publish(runCtx, task.RunID, eventType, data); err != nil {
			r.logger.Warn("publish_failed", "run_id", task.RunID, "event_type", eventType, "error", err)
		}
	})

	// 1. Load Agent.
	ag, err := r.agents.GetAgentByID(runCtx, task.AgentID)
	if err != nil {
		r.failRun(ctx, task, start, conv, "agent_load_failed: "+err.Error(), nil)
		return nil
	}

	// 2. Status check (sandbox skips it).
	if !isSandbox(task) && ag.Status != agent.StatusPublished {
		r.failRun(ctx, task, start, conv, "agent_not_published", nil)
		return nil
	}

	// 3. Load model.
	if ag.ModelName == "" {
		r.failRun(ctx, task, start, conv, "model_unavailable: agent has no model", nil)
		return nil
	}
	cm, provider, err := r.models.LoadEinoModel(runCtx, ag.ModelName)
	if err != nil {
		r.failRun(ctx, task, start, conv, "model_unavailable: "+err.Error(), nil)
		return nil
	}

	// 4. Load capabilities → eino tools.
	caps, err := r.plugins.LoadCapabilities(runCtx, task.AgentID)
	if err != nil {
		r.failRun(ctx, task, start, conv, "capabilities_load_failed: "+err.Error(), nil)
		return nil
	}
	// Inject the A2A caller identity + per-run Service Token into runCtx so the
	// a2a_call / discover_agents tools can scope their queries + authenticate to
	// the Gateway. The Service Token is minted here (1h TTL, covers the run) and
	// read by a2a_call via a2a.ServiceTokenFromContext. caller_run_id lets an
	// async a2a_call's result be injected back into THIS run's thread.
	if r.a2aSigner != nil {
		runCtx = a2a.WithCaller(runCtx, ag.AgentID, ag.TeamID)
		runCtx = a2a.WithCallerRunID(runCtx, task.RunID)
		if tok, terr := r.a2aSigner.Sign(ag.AgentID, ag.TeamID, a2a.ServiceTokenTTL); terr == nil {
			runCtx = a2a.WithServiceToken(runCtx, tok)
		} else {
			r.logger.Warn("a2a_service_token_sign_failed", "run_id", task.RunID, "error", terr)
		}
	}
	tools := r.buildTools(caps)

	// 4.5 Memory injection (add-memory-system): when memory is enabled and this
	// is a production run (not sandbox/eval) with a uid, retrieve cross-session
	// memories and append them to the SOUL. A retrieval error degrades to the
	// raw SOUL (the run must still succeed). v0.1 retrieves every run (session
	// snapshot caching is deferred — tasks 8.3 simplification).
	ag = r.injectMemory(runCtx, ag, task)

	// 5. Build eino agent.
	eAgent, err := r.buildAgent(runCtx, ag, cm, tools)
	if err != nil {
		r.failRun(ctx, task, start, conv, "agent_build_failed: "+err.Error(), nil)
		return nil
	}

	// 6. Cancel subscription: cancel runCtx on signal. Register the run's cancel
	// fn with the registry so the heartbeat fallback channel can cancel it by
	// run_id if the main XREAD channel misses the signal.
	if r.registry != nil {
		r.registry.Register(task.RunID, cancel)
		defer r.registry.Unregister(task.RunID)
	}
	monitor := NewCancelMonitor(r.sub, task.RunID, r.metrics)
	go monitor.Watch(runCtx, cancel)

	// 7. Build eino runner (with checkpoint store for Resume) and Run/Resume.
	adkRunner := adk.NewRunner(runCtx, adk.RunnerConfig{
		Agent:           eAgent,
		EnableStreaming: true,
		CheckPointStore: r.cpStore,
	})

	messages, err := decodeInput(task.Input)
	if err != nil {
		r.failRun(ctx, task, start, conv, "invalid_input: "+err.Error(), nil)
		return nil
	}

	// 8. Drive the event iterator.
	opts := []adk.AgentRunOption{adk.WithCheckPointID(task.ThreadID)}
	iter := adkRunner.Run(runCtx, messages, opts...)
	output, usage, runErr := r.drainIterator(iter, conv, provider)

	duration := r.now().Sub(start).Milliseconds()

	// 9. Terminal state + PublishEnd + run_events flush.
	r.finishRun(ctx, task, start, conv, collected, output, usage, runErr, duration, runCtx.Err() != nil)
	return nil
}

// drainIterator consumes the eino AsyncIterator, forwarding each AgentEvent
// through the converter. It returns the final assistant output text, the token
// usage, and any terminal error (iterator event Err or ctx cancel).
func (r *Runner) drainIterator(iter *adk.AsyncIterator[*adk.AgentEvent], conv *eventConverter, provider string) (string, usage, error) {
	var (
		output  string
		u       usage
		termErr error
	)
	for {
		ev, ok := iter.Next()
		if !ok {
			break
		}
		conv.convert(ev)
		if ev.Err != nil {
			termErr = ev.Err
		}
		if ev.Action != nil && ev.Action.Interrupted != nil {
			// HITL interrupt: run pauses; treat as a non-terminal pause. For v0.1
			// (no HITL endpoint yet) we surface it and end — the resume path lands
			// with add-run-cancel-mechanism.
			termErr = errInterrupted
		}
		// Capture the latest assistant text + usage from message metadata.
		if ev.Output != nil && ev.Output.MessageOutput != nil {
			if content, _ := getMessageContent(ev.Output.MessageOutput); content != "" {
				if ev.Output.MessageOutput.Role == schema.Assistant {
					output = content
				}
			}
			if ev.Output.MessageOutput.Message != nil {
				u = extractUsage(ev.Output.MessageOutput.Message, provider, r.metrics)
			}
		}
	}
	return output, u, termErr
}

// failRun is the short-circuit terminal write for a load/build failure. It
// writes failed status, emits an error + end event, and flushes run_events.
func (r *Runner) failRun(ctx context.Context, task Run, start time.Time, conv *eventConverter, reason string, collected []RunEventRecord) {
	conv.emit(streambridge.EventTypeError, map[string]any{"error": reason})
	duration := r.now().Sub(start).Milliseconds()
	r.finishRun(ctx, task, start, conv, collected, "", usage{}, errors.New(reason), duration, false)
}

// finishRun writes the terminal run row, emits the end event, flushes run_events,
// and records metrics. The write path depends on HOW the run ended:
//   - A user-initiated cancel (abort_action set in metadata, status already
//     'interrupted' on the row) uses MarkRunFinalState (WHERE status='interrupted')
//     to move to cancelled (interrupt) or failed (rollback). The eino rollback
//     API does not exist yet, so rollback is a placeholder: failed + a reason.
//   - Any other end (success / model error / ctx cancel without abort_action,
//     e.g. pool shutdown) uses UpdateRunStatus (WHERE status='running'); a
//     cancelled run still gets CancelRunningRun as the 0-row fallback.
func (r *Runner) finishRun(
	ctx context.Context, task Run, _ time.Time, _ *eventConverter,
	collected []RunEventRecord, output string, u usage, runErr error, durationMs int64, cancelled bool,
) {
	status := StatusSuccess
	errMsg := (*string)(nil)
	var outputBytes []byte
	if runErr != nil {
		errMsg = strPtr(runErr.Error())
		if cancelled || errors.Is(runErr, context.Canceled) {
			status = StatusCancelled
		} else if errors.Is(runErr, errInterrupted) {
			status = StatusFailed // v0.1: interrupt ends as failed (no HITL resume yet)
		} else {
			status = StatusFailed
		}
	}
	if output != "" {
		outputBytes, _ = json.Marshal(map[string]any{"content": output})
	}

	// A user-initiated cancel carries abort_action in metadata (the gateway's
	// MarkRunInterrupted wrote it). The row is already 'interrupted', so the
	// status='running' UpdateRunStatus would hit 0 rows — use MarkRunFinalState
	// (WHERE status='interrupted') instead. rollback → failed (eino rollback API
	// not yet available; placeholder), interrupt → cancelled.
	if abortAction := readAbortAction(task.MetadataJSON); abortAction != "" && (cancelled || errors.Is(runErr, context.Canceled)) {
		if abortAction == run.ActionRollback {
			status = StatusFailed
			msg := rollbackPlaceholderMsg
			errMsg = &msg
			r.logger.Warn("rollback_placeholder", "run_id", task.RunID)
		} else {
			status = StatusCancelled
			errMsg = nil
		}
		_, _ = r.store.MarkRunFinalState(ctx, task.RunID, string(status), errMsg)
	} else {
		rows, _ := r.store.UpdateRunStatus(ctx, UpdateRunStatusParams{
			RunID:        task.RunID,
			Status:       status,
			Output:       outputBytes,
			ErrorMessage: errMsg,
			InputTokens:  u.input,
			OutputTokens: u.output,
			TotalTokens:  u.total,
			DurationMs:   durationMs,
		})
		_ = rows
		// Cancel fallback: if the run was cancelled (but NOT via the abort_action
		// path above), ensure the row is cancelled even if UpdateRunStatus raced
		// (0 rows because a cancel already landed).
		if status == StatusCancelled {
			_ = r.store.CancelRunningRun(ctx, task.RunID)
		}
	}

	endData, _ := json.Marshal(map[string]any{
		"status":        string(status),
		"output":        output,
		"duration_ms":   durationMs,
		"input_tokens":  u.input,
		"output_tokens": u.output,
		"total_tokens":  u.total,
	})
	_ = r.pub.PublishEnd(ctx, task.RunID, endData)
	// PUBLISH the terminal status to run:{runID}:status so any a2a_call
	// synchronous waiter (SUBSCRIBEd to that Pub/Sub channel) wakes immediately.
	// Best-effort: a missed message is covered by the waiter's pre-SUBSCRIBE
	// status poll. Skipped when the publisher is nil (tests).
	if r.pub != nil {
		if serr := r.pub.PublishStatus(ctx, task.RunID, string(status)); serr != nil {
			r.logger.Warn("a2a_status_publish_failed", "run_id", task.RunID, "error", serr)
		}
	}

	// Flush the run's events to run_events for audit/replay (Stream keeps its
	// 1h TTL for reconnect; run_events is the long-term record).
	threadID := task.ThreadID
	collected = appendQuotaWarnEvent(collected, task.MetadataJSON)
	if err := r.store.BatchInsertRunEvents(ctx, task.RunID, threadID, collected); err != nil {
		r.logger.Warn("run_events_flush_failed", "run_id", task.RunID, "error", err)
	}

	// Async A2A callback: when an async A2A call (a2a_wait_mode=false) finishes,
	// inject the result back into the caller's thread as an external_event so the
	// caller Agent (paused on eino Resume) picks it up. Skipped for synchronous
	// a2a calls (the caller's a2a_call tool is already waiting on the status
	// channel) and for non-A2A runs.
	r.maybeA2ACallback(ctx, task, string(status), outputBytes, errMsg)

	// Memory enqueue (add-memory-system): on a successful production run, hand
	// the dialogue to the MemoryMiddleware. Best-effort; see enqueueMemory.
	r.enqueueMemory(ctx, task, status, output)

	// Token-quota reconciliation: correct the Gateway's pre-allocation against
	// the real usage (delta on success, full refund on failure). Best-effort;
	// the Reconciler logs + metric's its own Redis errors and never blocks here.
	if r.quotaReconciler != nil {
		r.quotaReconciler.Reconcile(ctx, ratelimit.ReconcileInput{
			AgentID:      task.AgentID,
			Status:       string(status),
			TotalTokens:  int64(u.total),
			MetadataJSON: task.MetadataJSON,
		})
	}

	r.metrics.TaskCompleted(string(status), durationMs)
}

// maybeA2ACallback injects an a2a_result external_event into the caller's thread
// when the just-finished run was an async A2A call (a2a_wait_mode=false with a
// caller_run_id). It is best-effort: a missing caller run or an inject failure
// is WARN'd and does not affect the (already-terminal) run. The inject run
// reuses the caller's thread_id + agent_id so eino Resume lands on the caller's
// checkpoint; metadata.source="a2a_callback" distinguishes it from MCP callbacks.
func (r *Runner) maybeA2ACallback(ctx context.Context, task Run, status string, output []byte, errMsg *string) {
	if r.a2aAsyncBack == nil || r.a2aInject == nil || r.a2aCreator == nil {
		return
	}
	// Only async A2A runs (wait_mode=false) carry a caller to notify. A nil
	// A2AWaitMode or wait_mode=true means no async callback.
	if task.CallerRunID == nil || *task.CallerRunID == "" {
		return
	}
	if task.A2AWaitMode == nil || *task.A2AWaitMode {
		return
	}
	caller, found, err := r.a2aAsyncBack.FindCallerRun(ctx, *task.CallerRunID)
	if err != nil {
		r.logger.Warn("a2a_callback_caller_lookup_failed", "run_id", task.RunID, "caller_run_id", *task.CallerRunID, "error", err)
		return
	}
	if !found {
		r.logger.Warn("a2a_callback_caller_gone", "run_id", task.RunID, "caller_run_id", *task.CallerRunID)
		return
	}
	sessionID := ""
	if task.A2ASessionID != nil {
		sessionID = *task.A2ASessionID
	}
	errMsgStr := ""
	if errMsg != nil {
		errMsgStr = *errMsg
	}
	msg := a2a.BuildA2AResultMessage(task.RunID, task.AgentID, status, output, errMsgStr, sessionID)
	inputJSON, _ := json.Marshal([]run.Message{msg})
	meta := map[string]any{
		"source":     "a2a_callback",
		"a2a_task":   true,
		"task_id":    task.RunID,
		"session_id": sessionID,
	}
	metaJSON, _ := json.Marshal(meta)
	in := run.InjectRunInput{
		ThreadID:     caller.ThreadID,
		AgentID:      caller.AgentID,
		InputJSON:    inputJSON,
		MetadataJSON: metaJSON,
		Priority:     10,
	}
	if _, err := r.a2aCreator.CreateInjectRun(ctx, in); err != nil {
		r.logger.Warn("a2a_callback_inject_failed", "run_id", task.RunID, "caller_run_id", *task.CallerRunID, "error", err)
	}
}

// enqueueMemory hands a successful run's dialogue to the MemoryMiddleware so it
// SETs the context key + ZADDs the debounce queue. It is a no-op unless the run
// is a success AND a production run (not sandbox/eval) with a uid. The guards
// mirror injectMemory so a sandbox/eval/uid-less success never enqueues. Best
// effort: the middleware logs internally and never fails the run.
func (r *Runner) enqueueMemory(ctx context.Context, task Run, status TerminalStatus, output string) {
	if r.memoryMiddleware == nil || status != StatusSuccess {
		return
	}
	if isSandbox(task) || isEvalThread(task.ThreadID) || extractUID(task.MetadataJSON) == "" {
		return
	}
	r.memoryMiddleware.OnRunEnd(ctx, memory.OnRunEndParams{
		UID:           extractUID(task.MetadataJSON),
		AgentID:       task.AgentID,
		ThreadID:      task.ThreadID,
		Output:        output,
		InputMessages: decodeInputToMemory(task.Input),
	})
}

// rollbackPlaceholderMsg is the error_message written when a rollback cancel is
// processed. eino does not yet expose a runner.Rollback API, so the run is
// marked failed with this reason; once eino adds the API, the checkpoint can be
// rolled back for real (spec/error codes stay the same).
const rollbackPlaceholderMsg = "Rolled back by user (rollback API not yet supported)"

// readAbortAction extracts metadata_json.abort_action (written by the gateway's
// MarkRunInterrupted). Empty when the run was not cancelled via the cancel
// endpoint (e.g. a pool-shutdown ctx cancel). A malformed metadata_json yields
// empty — the run is treated as a non-cancel end.
func readAbortAction(metadataJSON []byte) string {
	if len(metadataJSON) == 0 {
		return ""
	}
	var meta map[string]any
	if err := json.Unmarshal(metadataJSON, &meta); err != nil {
		return ""
	}
	v, _ := meta["abort_action"].(string)
	return v
}

// readEvalRunID extracts metadata_json.eval_run_id. A runs row carrying it is an
// eval trigger run: the Worker hands it to eval.Engine instead of the default
// eino runner. Empty/malformed/non-string → "" (treated as a normal run).
func readEvalRunID(metadataJSON []byte) string {
	if len(metadataJSON) == 0 {
		return ""
	}
	var meta map[string]any
	if err := json.Unmarshal(metadataJSON, &meta); err != nil {
		return ""
	}
	v, _ := meta["eval_run_id"].(string)
	return v
}

// finalizeEvalTriggerRun marks the eval trigger run (the runs-table row that
// surfaced the eval run to this worker) terminal after eval.Engine.Run returns.
// It writes status only (WHERE status='running', so a cancel that already moved
// the row is a 0-row no-op) — it does NOT PublishEnd (eval progress rides the
// eval:{eval_run_id}:progress channel) and does NOT flush run_events (the
// trigger run produced no agent events). A nil Engine error → success; an
// Engine error → failed with the error as the message. Engine.Run returns nil
// even when the eval run itself was cancelled/failed (it records that in
// eval_runs), so the trigger run is almost always completed.
func (r *Runner) finalizeEvalTriggerRun(ctx context.Context, task Run, start time.Time, runErr error) {
	status := StatusSuccess
	var errMsg *string
	if runErr != nil {
		status = StatusFailed
		m := runErr.Error()
		errMsg = &m
	}
	_, _ = r.store.UpdateRunStatus(ctx, UpdateRunStatusParams{
		RunID:        task.RunID,
		Status:       status,
		ErrorMessage: errMsg,
		DurationMs:   r.now().Sub(start).Milliseconds(),
	})
	r.metrics.TaskCompleted(string(status), r.now().Sub(start).Milliseconds())
}

// usage is the token accounting extracted from the final assistant message's
// ResponseMeta. eino populates ResponseMeta.Usage on the terminal message.
type usage struct {
	input  int32
	output int32
	total  int32
}

// extractUsage reads token counts from a message's ResponseMeta and records
// llm_tokens_total. eino's schema.Message.ResponseMeta carries Usage.
func extractUsage(msg *schema.Message, provider string, m *Metrics) usage {
	u := usage{}
	if msg == nil || msg.ResponseMeta == nil {
		return u
	}
	tu := msg.ResponseMeta.Usage
	if tu == nil {
		return u
	}
	u.input = clampInt32(tu.PromptTokens)
	u.output = clampInt32(tu.CompletionTokens)
	u.total = clampInt32(tu.TotalTokens)
	m.LLMTokens(provider, "input", int64(u.input))
	m.LLMTokens(provider, "output", int64(u.output))
	return u
}

// clampInt32 converts an int token count to int32 without overflow (gosec
// G115). Token counts are bounded by model context windows (well under int32),
// so clamping to MaxInt32 is a safe no-op in practice.
func clampInt32(n int) int32 {
	if n > 2147483647 {
		return 2147483647
	}
	if n < -2147483648 {
		return -2147483648
	}
	return int32(n)
}

// buildTools flattens an Agent's tool groups into eino InvokableTools, then
// appends the A2A tools (a2a_call + discover_agents) which are always injected
// regardless of tool_groups (A2A is a platform-core capability, not a
// configurable ToolGroup — spec: A2A 工具不可关闭). Skills and MCP are not yet
// wired as eino tools (Skills are prompt-injected; MCP client integration lands
// with a later proposal) — only the built-in ToolGroup tools are exposed, via
// the plugin.NewEinoTool adapter.
//
// The A2A tools read the caller identity (agent_id + team_id) + Service Token
// from the context the Worker injects in Execute (a2a.WithCaller /
// a2a.WithServiceToken). eino's adk runner propagates the Run ctx to InvokableRun.
//
// TODO(later-proposal): when the eino MCP client (eino-ext/components/tool/mcp)
// lands, enumerate caps.MCPServers into eino tools here. For each server whose
// MCPServerCfg.CallbackEnabled is true, wrap its tool so the invocation injects
// a callback URL (BuildCallbackURL + InjectCallbackArg + SignRefToken in
// mcp_callback.go) bound to the current run. The pure helpers are unit-tested
// today; the runner holds the signer + base URL via SetCallbackConfig.
func (r *Runner) buildTools(caps *plugin.AgentCapabilities) []tool.BaseTool {
	var ts []plugin.Tool
	if caps != nil {
		for _, g := range caps.ToolGroups {
			ts = append(ts, g.Tools...)
		}
	}
	out := plugin.NewEinoTools(ts)
	// Always inject the A2A tools (even when caps is nil / tool_groups is empty).
	if r.a2aDiscover != nil || r.a2aGateway != nil {
		if r.a2aDiscover != nil {
			out = append(out, plugin.NewEinoTool(a2atools.NewDiscoverTool(r.a2aDiscover, r.a2aMetrics)))
		}
		if r.a2aGateway != nil {
			out = append(out, plugin.NewEinoTool(a2atools.NewCallTool(r.a2aGateway, r.a2aMetrics)))
		}
	}
	return out
}

// SetAgentBuilder overrides the eino agent construction (production uses
// buildEinoAgent, which needs a live LLM). Tests inject a scripted agent to
// exercise Execute without network calls. The factory receives the loaded
// model + tools but may ignore them.
func (r *Runner) SetAgentBuilder(b func(ctx context.Context, ag agent.AgentRow, cm model.EinoChatModel, tools []tool.BaseTool) (adkAgent, error)) {
	r.agentBuilder = b
}

// SetRegistry wires the CancelRegistry so the heartbeat fallback channel can
// cancel a run by run_id. The cmd main passes the same registry the heartbeat
// holds. nil disables the fallback (the main XREAD channel is the only path);
// Execute is nil-safe on Register/Unregister.
func (r *Runner) SetRegistry(reg *CancelRegistry) { r.registry = reg }

// SetEvalEngine wires the eval Engine. A runs row carrying
// metadata_json.eval_run_id dispatches to it instead of the default eino runner.
// The cmd main constructs the Engine with the Runner as its StepExecutor (the
// Runner satisfies eval.StepExecutor via ExecuteStep in eval_executor.go), then
// injects the Engine back here — the cycle is broken by this setter. nil
// disables eval dispatch (eval trigger runs fall through to the default runner).
func (r *Runner) SetEvalEngine(e evalEngine) { r.evalEngine = e }

// SetReconciler wires the token-quota reconciler. nil disables reconciliation
// (the Gateway's pre-allocation is left uncorrected; safe but less accurate).
func (r *Runner) SetReconciler(rc quotaReconciler) { r.quotaReconciler = rc }

// SetCallbackConfig wires the async-MCP-callback signer + base URL. The Worker
// uses these (via mcp_callback.go helpers) to inject a callback URL into
// callback-enabled MCP tools once the eino MCP client lands. Today buildTools
// only exposes builtin ToolGroup tools and does not consume them, so this is
// dormant; nil/empty is safe. The cmd main passes cfg.JWT.Secret-derived signer
// + cfg.Worker.CallbackBaseURL.
func (r *Runner) SetCallbackConfig(signer *callback.RefTokenSigner, baseURL string) {
	r.callbackSigner = signer
	r.callbackBaseURL = baseURL
}

// SetA2AConfig wires the A2A tools (a2a_call + discover_agents). When set,
// buildTools appends both to every Agent's tool list (A2A is a platform-core
// capability, not a configurable ToolGroup). discover is the catalog store;
// gateway is the Gateway-call surface (HTTP + Redis wait); signer mints the
// per-run Service Token; metrics records the A2A instruments. All nil/empty →
// A2A tools disabled. The cmd main passes pg.AgentStore + a2a.NewGatewayClient
// + a2a.NewServiceTokenSigner + a2a.NewMetrics.
func (r *Runner) SetA2AConfig(discover a2a.DiscoverStore, gateway a2a.A2AGateway, signer *a2a.ServiceTokenSigner, metrics a2a.Metrics) {
	r.a2aDiscover = discover
	r.a2aGateway = gateway
	r.a2aSigner = signer
	r.a2aMetrics = metrics
	if r.a2aMetrics == nil {
		r.a2aMetrics = a2a.NoopMetrics()
	}
}

// SetA2ACallback wires the async-A2A-callback inject path. When an async A2A
// call (a2a_wait_mode=false) finishes, the Worker injects the result back into
// the caller's thread as an external_event inject run. asyncBack resolves the
// caller's thread/agent (FindCallerRun); inject writes the inject run
// (run.CallbackStore, the same RunStore); creator generates the inject run_id.
// All nil → async callback disabled (the run finishes; the caller receives no
// external_event). The cmd main wires the shared RunStore + a Creator.
func (r *Runner) SetA2ACallback(asyncBack a2a.A2ARunStore, inject run.CallbackStore, creator *run.Creator) {
	r.a2aAsyncBack = asyncBack
	r.a2aInject = inject
	r.a2aCreator = creator
}

// SetMemoryDeps wires the cross-session memory retriever + middleware. The
// retriever runs at Execute step 4.5 (after capabilities, before buildAgent) to
// inject memories into the SOUL; the middleware runs in finishRun on success to
// enqueue the dialogue for extraction. Either nil → memory disabled (no-op).
func (r *Runner) SetMemoryDeps(retriever memory.Retriever, middleware memory.Middleware) {
	r.memoryRetriever = retriever
	r.memoryMiddleware = middleware
}

// buildAgent constructs the eino ChatModelAgent (or a test-substituted agent).
func (r *Runner) buildAgent(ctx context.Context, ag agent.AgentRow, cm model.EinoChatModel, tools []tool.BaseTool) (adkAgent, error) {
	if r.agentBuilder != nil {
		return r.agentBuilder(ctx, ag, cm, tools)
	}
	return buildEinoAgent(ctx, ag, cm, tools, r.cfg)
}

// isSandbox reads metadata_json.sandbox. A sandbox run skips the published
// status check (draft/disabled agents can run in the Web sandbox).
func isSandbox(task Run) bool {
	if len(task.MetadataJSON) == 0 {
		return false
	}
	var meta map[string]any
	if err := json.Unmarshal(task.MetadataJSON, &meta); err != nil {
		return false
	}
	v, _ := meta["sandbox"].(bool)
	return v
}

// extractUID reads metadata_json.uid (the C-end user id from user_mappings,
// written by the external API). Empty when the caller did not supply one
// (sandbox/eval runs, or an external caller without a uid) — the memory hooks
// skip in that case.
func extractUID(metadataJSON []byte) string {
	if len(metadataJSON) == 0 {
		return ""
	}
	var meta map[string]any
	if err := json.Unmarshal(metadataJSON, &meta); err != nil {
		return ""
	}
	v, _ := meta["uid"].(string)
	return v
}

// isEvalThread reports whether the run belongs to the eval subsystem by its
// thread_id prefix (spec: eval-). Eval runs must not pollute production memory.
func isEvalThread(threadID string) bool {
	return strings.HasPrefix(threadID, "eval-")
}

// injectMemory retrieves cross-session memories for the run's (uid, agent_id)
// and renders them into the agent SOUL. It returns ag unchanged when memory is
// disabled, the run is sandbox/eval, no uid is present, or retrieval fails
// (degraded — the run proceeds with the raw SOUL). The query text is the first
// user message from the run input.
func (r *Runner) injectMemory(ctx context.Context, ag agent.AgentRow, task Run) agent.AgentRow {
	if r.memoryRetriever == nil {
		return ag
	}
	if isSandbox(task) || isEvalThread(task.ThreadID) {
		return ag
	}
	uid := extractUID(task.MetadataJSON)
	if uid == "" {
		return ag
	}
	query := firstUserMessage(task.Input)
	if query == "" {
		return ag // nothing to retrieve against; context-only would still help, but skip for simplicity
	}
	mem, err := r.memoryRetriever.Retrieve(ctx, uid, task.AgentID, query)
	if err != nil || mem == nil {
		if err != nil {
			r.logger.Warn("memory_retrieve_failed", "run_id", task.RunID, "error", err)
		}
		return ag
	}
	ag.Soul = memory.RenderPrompt(ag.Soul, mem)
	return ag
}

// firstUserMessage decodes the run input and returns the first user-role
// message content (the retrieval query). Empty when there is no user message.
func firstUserMessage(input []byte) string {
	msgs, err := decodeInput(input)
	if err != nil || len(msgs) == 0 {
		return ""
	}
	for _, m := range msgs {
		if m.Role == schema.User {
			return m.Content
		}
	}
	return ""
}

// decodeInputToMemory decodes the run input into memory.Message (the middleware
// filters user+assistant). Returns nil on a decode error (the middleware skips
// on empty dialogue).
func decodeInputToMemory(input []byte) []memory.Message {
	if len(input) == 0 {
		return nil
	}
	var msgs []run.Message
	if err := json.Unmarshal(input, &msgs); err != nil {
		return nil
	}
	out := make([]memory.Message, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, memory.Message{Role: m.Role, Content: m.Content})
	}
	return out
}

// decodeInput parses the runs.input JSONB ([]run.Message) into eino
// schema.Messages. run.Message is the external-API shape (role/content); the
// worker adapts it to eino's schema.Message.
func decodeInput(input []byte) ([]*schema.Message, error) {
	if len(input) == 0 {
		return nil, errors.New("empty input")
	}
	var msgs []run.Message
	if err := json.Unmarshal(input, &msgs); err != nil {
		return nil, err
	}
	if len(msgs) == 0 {
		return nil, errors.New("no messages in input")
	}
	out := make([]*schema.Message, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, &schema.Message{Role: schema.RoleType(m.Role), Content: m.Content})
	}
	return out, nil
}

// errInterrupted marks a HITL-interrupted run (v0.1 treats it as a terminal
// failure since no resume endpoint exists yet).
var errInterrupted = errors.New("run interrupted (HITL)")

// strPtr is a small helper for *string fields.
func strPtr(s string) *string { return &s }

// parseSeq extracts the seq field the converter stamped into the payload, so the
// run_events flush preserves the per-run order. Returns 0 if absent/malformed
// (the converter always sets it, so this is defensive).
func parseSeq(data []byte) int64 {
	var probe struct {
		Seq int64 `json:"seq"`
	}
	if err := json.Unmarshal(data, &probe); err == nil {
		return probe.Seq
	}
	return 0
}
