// Command cronjobs is the entry point of the agentmesh cronjobs binary.
//
// cronjobs is triggered by Kubernetes CronJob with args=[-task=<name>] to run
// scheduled maintenance tasks (agent_purge, heartbeat_timeout, etc.). It runs
// the task, pushes metrics to Pushgateway, then exits.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/agentmesh/agentmesh/pkg/version"
)

func main() {
	task := flag.String("task", "", "name of the scheduled task to run (e.g. agent_purge, heartbeat_timeout)")
	showVersion := flag.Bool("version", false, "print version information and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version.String("agentmesh-cronjobs"))
		return
	}

	fmt.Printf("agentmesh-cronjobs version %s\n", version.Version)
	if *task == "" {
		fmt.Fprintln(os.Stderr, "error: -task flag is required")
		os.Exit(2)
	}
	fmt.Printf("task=%s not yet implemented\n", *task)
}
