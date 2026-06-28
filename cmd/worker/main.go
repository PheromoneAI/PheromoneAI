// Command worker is the entry point of the agentmesh worker binary.
//
// worker runs the eino execution engine. It has no business HTTP entry point
// (only /health and /metrics) and consumes the runs table via Advisory Lock.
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
		fmt.Println(version.String("agentmesh-worker"))
		return
	}

	fmt.Printf("agentmesh-worker version %s\n", version.Version)
}
