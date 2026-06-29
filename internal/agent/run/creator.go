package run

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/agentmesh/agentmesh/internal/crypto"
)

// runIDRandomBytes is the CSPRNG length for the run_id body (base62 → ~16 chars).
// The same length is used for the auto-generated thread_id body.
const runIDRandomBytes = 12

// Creator resolves a CreateRunInput into a persisted pending run: it generates
// run_id, generates thread_id when none was supplied, serializes input +
// metadata_json, then delegates the INSERT to the Store. ID generation is
// injectable for tests.
type Creator struct {
	store Store
	idGen func() (string, error)
}

// CreatorOption configures a Creator (test injection).
type CreatorOption func(*Creator)

// WithIDGen overrides the default run_id/body generator.
func WithIDGen(fn func() (string, error)) CreatorOption {
	return func(c *Creator) { c.idGen = fn }
}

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
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return RunResult{}, fmt.Errorf("marshal metadata: %w", err)
	}
	in.MetadataJSON = metaJSON

	return c.store.CreateRun(ctx, in)
}
