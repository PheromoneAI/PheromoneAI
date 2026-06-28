// Command worker is the entry point of the agentmesh worker binary.
//
// worker runs the eino execution engine. It has no business HTTP entry point
// (only /health and /metrics) and consumes the runs table via Advisory Lock.
package main

import (
	"os"

	"github.com/agentmesh/agentmesh/internal/bootstrap"
	"github.com/agentmesh/agentmesh/internal/config"
)

func main() {
	bootstrap.Run(config.ComponentWorker, os.Args[1:], nil)
	// Worker pool + eino runner land in add-worker-with-eino.
}
