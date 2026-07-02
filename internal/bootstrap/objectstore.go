package bootstrap

import (
	"context"
	"fmt"

	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/storage"
)

// BuildObjectStore opens the S3/MinIO object store against cfg and verifies
// (or creates) the configured bucket. It returns an error rather than exiting
// so it is unit-testable; OpenObjectStore wraps it with fail-fast exit(2).
//
// admin (Skill upload) and worker (LoadCapabilities fetch) both call this after
// Run + Validate have confirmed the connection secrets are present.
func BuildObjectStore(ctx context.Context, cfg *config.Config) (*storage.MinIOStore, error) {
	s, err := storage.NewMinIOStore(ctx, cfg.ObjectStore)
	if err != nil {
		return nil, fmt.Errorf("open object store: %w", err)
	}
	return s, nil
}

// OpenObjectStore is the fail-fast wrapper around BuildObjectStore used by cmd
// mains. A failure here is a startup-config or connectivity failure (bucket
// missing with auto_create=false, unreachable endpoint), so it exits with code
// 2 to match the fail-fast contract.
func OpenObjectStore(ctx context.Context, cfg *config.Config) *storage.MinIOStore {
	s, err := BuildObjectStore(ctx, cfg)
	if err != nil {
		exit2("%v", err)
	}
	return s
}
