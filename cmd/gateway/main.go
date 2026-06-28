// Command gateway is the entry point of the agentmesh gateway binary.
//
// gateway is the external entry point (Bearer/HMAC domain): /api/v1/* runs,
// /a2a/* protocol, /share/* public reports, and /api/v1/callbacks/mcp/* async
// callbacks. It is the low-frequency, stable release track for external clients.
package main

import (
	"os"

	"github.com/agentmesh/agentmesh/internal/bootstrap"
	"github.com/agentmesh/agentmesh/internal/config"
)

func main() {
	bootstrap.Run(config.ComponentGateway, os.Args[1:], nil)
	// HTTP server wiring lands in bootstrap-http-server.
}
