//go:build integration

package dbtest

import (
	"context"
	"testing"
	"time"

	"github.com/moby/moby/client"
)

// SkipWithoutDocker skips the calling test when the Docker daemon is not
// reachable. Integration tests call this at the top so environments without
// Docker (e.g. CI without a Docker service) skip fast instead of hanging on a
// container start that will never succeed.
func SkipWithoutDocker(t *testing.T) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		t.Skipf("docker client unavailable, skipping integration test: %v", err)
		return
	}
	defer func() { _ = cli.Close() }()

	if _, err := cli.Ping(ctx, client.PingOptions{}); err != nil {
		t.Skipf("docker daemon unreachable, skipping integration test: %v", err)
	}
}
