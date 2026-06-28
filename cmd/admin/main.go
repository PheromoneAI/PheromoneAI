// Command admin is the entry point of the agentmesh admin binary.
//
// admin serves the B-side backoffice API (JWT domain): Team / Agent / Skill /
// MCP / credential management / evaluation / sandbox / platform administration.
// It is the high-frequency release track that follows the Web frontend.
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
		fmt.Println(version.String("agentmesh-admin"))
		return
	}

	fmt.Printf("agentmesh-admin version %s\n", version.Version)
}
