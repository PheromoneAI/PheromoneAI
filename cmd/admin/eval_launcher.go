package main

import (
	"context"
	"encoding/json"

	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
)

// evalRunLauncher implements evalhandler.RunLauncher by writing the trigger
// runs row that the Worker claims and dispatches to eval.Engine. The row carries
// metadata.eval_run_id (the Worker's Runner.Execute detects it and calls
// eval.Engine.Run instead of the default agent runner) + metadata.eval=true
// (production/eval isolation: ix_runs_eval partial index + memory/quota skip).
// source is "eval" (runs.source CHECK allows it). thread_id uses an eval- prefix
// so the run is bucketed as non-production.
type evalRunLauncher struct {
	store *pg.RunStore
}

func (l *evalRunLauncher) LaunchEvalRun(ctx context.Context, agentID, evalRunID, createdBy string) (string, error) {
	meta, _ := json.Marshal(map[string]any{
		"eval":        true,
		"eval_run_id": evalRunID,
		"source":      "eval",
	})
	res, err := l.store.CreateRun(ctx, run.CreateRunInput{
		AgentID:      agentID,
		Source:       "eval",
		ThreadID:     "eval-trigger-" + evalRunID,
		Input:        []run.Message{},
		MetadataJSON: meta,
	})
	if err != nil {
		return "", err
	}
	return res.RunID, nil
}
