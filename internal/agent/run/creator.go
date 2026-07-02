package run

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// runIDRandomBytes is the CSPRNG length for the run_id body (base62 → ~16 chars).
// The same length is used for the auto-generated thread_id body.
const runIDRandomBytes = 12

// Creator resolves a CreateRunInput into a persisted pending run: it generates
// run_id, generates thread_id when none was supplied, serializes input +
// metadata_json, then delegates the INSERT to the Store. ID generation is
// injectable for tests.
//
// CreateInjectRun reuses the same ID generator for the async-callback inject
// run path; it delegates to the CallbackStore (wired via WithCallbackStore,
// nil when the caller does not serve callbacks).
type Creator struct {
	store         Store
	callbackStore CallbackStore
	idGen         func() (string, error)
}

// CreatorOption configures a Creator (test injection).
type CreatorOption func(*Creator)

// WithIDGen overrides the default run_id/body generator.
func WithIDGen(fn func() (string, error)) CreatorOption {
	return func(c *Creator) { c.idGen = fn }
}

// WithCallbackStore wires the async-callback inject-run write path. The store
// must also satisfy Store (pg.RunStore does); passing the same instance is the
// norm. Without this option CreateInjectRun returns ErrCallbackStoreNotConfigured.
func WithCallbackStore(s CallbackStore) CreatorOption {
	return func(c *Creator) { c.callbackStore = s }
}

// ErrCallbackStoreNotConfigured is returned by CreateInjectRun when the Creator
// was built without WithCallbackStore (the gateway main always wires one).
var ErrCallbackStoreNotConfigured = fmt.Errorf("callback store not configured on Creator")

// NewCreator builds a Creator over the given Store.
func NewCreator(store Store, opts ...CreatorOption) *Creator {
	c := &Creator{store: store, idGen: defaultIDGen}
	for _, o := range opts {
		o(c)
	}
	return c
}

func defaultIDGen() (string, error) {
	return crypto.RandomBase62(runIDRandomBytes)
}

// CreateRun generates identifiers + JSONB payloads and inserts the pending run.
// It does NOT validate input/thread_id — the handler validates before calling.
// On success it returns the Store's RunResult (status=pending).
func (c *Creator) CreateRun(ctx context.Context, in CreateRunInput) (RunResult, error) {
	body, err := c.idGen()
	if err != nil {
		return RunResult{}, fmt.Errorf("generate run id: %w", err)
	}
	in.RunID = "run-" + body

	if in.ThreadID == "" {
		tBody, err := c.idGen()
		if err != nil {
			return RunResult{}, fmt.Errorf("generate thread id: %w", err)
		}
		in.ThreadID = "external-" + in.AgentID + "-" + tBody
	}

	inputJSON, err := json.Marshal(in.Input)
	if err != nil {
		return RunResult{}, fmt.Errorf("marshal input: %w", err)
	}
	in.InputJSON = inputJSON

	meta := metadataJSON{
		Source:         in.Source,
		Sandbox:        in.Sandbox,
		OperatorUserID: in.OperatorUserID,
		ClientIP:       in.ClientIP,
		ClientUA:       in.ClientUA,
		AuthMethod:     in.AuthMethod,
	}
	if in.Sandbox {
		// The Worker keys its published-state bypass on metadata.sandbox; the
		// source value mirrors it for SQL/Loki bucketing. An explicit source
		// from the caller wins (only the sandbox handler sets Sandbox=true and
		// it leaves Source empty).
		if meta.Source == "" {
			meta.Source = SourceSandbox
		}
	}
	// Quota pre-allocation (gateway QuotaMiddleware). Left zero/nil when the
	// route bypassed QuotaMiddleware (sandbox/join) or the middleware fail-open'd.
	meta.TokenPreallocated = in.TokenPreallocated
	meta.QuotaWindow = in.QuotaWindow
	meta.QuotaCaller = in.QuotaCaller
	meta.QuotaWarnDimensions = in.QuotaWarnDimensions
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return RunResult{}, fmt.Errorf("marshal metadata: %w", err)
	}
	in.MetadataJSON = metaJSON

	return c.store.CreateRun(ctx, in)
}

// CreateInjectRun generates a run_id for an async-callback inject run and
// delegates the INSERT to the CallbackStore. It reuses the same "run-" +
// RandomBase62(12) scheme as CreateRun. ThreadID is the ORIGINAL run's thread
// (passed by the caller — it is NOT generated, so eino Resume lands on the
// prior checkpoint). Priority, InputJSON, and MetadataJSON are set by the
// caller (the callback handler). On a concurrent unique-index violation the
// store returns ErrCallbackAlreadyInflight.
func (c *Creator) CreateInjectRun(ctx context.Context, in InjectRunInput) (RunResult, error) {
	if c.callbackStore == nil {
		return RunResult{}, ErrCallbackStoreNotConfigured
	}
	body, err := c.idGen()
	if err != nil {
		return RunResult{}, fmt.Errorf("generate inject run id: %w", err)
	}
	in.RunID = "run-" + body
	return c.callbackStore.InsertInjectRun(ctx, in)
}

// NewRunID generates a fresh run_id ("run-" + RandomBase62(12)) without
// inserting a row. Used by callers that build a custom INSERT (e.g. the A2A
// tasks/send endpoint, which carries caller_agent_id / a2a_session_id columns
// the plain CreateRun does not) but still want the shared id scheme + injection
// in tests.
func (c *Creator) NewRunID() (string, error) {
	body, err := c.idGen()
	if err != nil {
		return "", fmt.Errorf("generate run id: %w", err)
	}
	return "run-" + body, nil
}
