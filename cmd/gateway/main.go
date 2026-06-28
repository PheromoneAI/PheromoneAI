// Command gateway is the entry point of the agentmesh gateway binary.
//
// gateway is the external entry point (Bearer/HMAC domain): /api/v1/* runs,
// /a2a/* protocol, /share/* public reports, and /api/v1/callbacks/mcp/* async
// callbacks. It is the low-frequency, stable release track for external clients.
package main

import (
	"flag"
	"fmt"

	"github.com/agentmesh/agentmesh/pkg/version"
)

func main() {
	showVersion := flag.Bool("version", false, "print version information and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version.String("agentmesh-gateway"))
		return
	}

	fmt.Printf("agentmesh-gateway version %s\n", version.Version)
}
