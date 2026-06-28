// Command admin is the entry point of the agentmesh admin binary.
//
// admin serves the B-side backoffice API (JWT domain): Team / Agent / Skill /
// MCP / credential management / evaluation / sandbox / platform administration.
// It is the high-frequency release track that follows the Web frontend.
package main

import (
	"os"

	"github.com/agentmesh/agentmesh/internal/bootstrap"
	"github.com/agentmesh/agentmesh/internal/config"
)

func main() {
	bootstrap.Run(config.ComponentAdmin, os.Args[1:], nil)
	// HTTP server wiring lands in bootstrap-http-server.
}
