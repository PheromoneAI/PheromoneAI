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

	"github.com/agentmesh/agentmesh/internal/bootstrap"
	"github.com/agentmesh/agentmesh/internal/config"
)

func main() {
	var task string
	res := bootstrap.Run(config.ComponentCronjobs, os.Args[1:], func(fs *flag.FlagSet) {
		fs.StringVar(&task, "task", "", "name of the scheduled task to run (e.g. agent_purge, heartbeat_timeout)")
	})

	if task == "" {
		fmt.Fprintln(os.Stderr, "error: -task flag is required")
		os.Exit(2)
	}

	_ = res
	fmt.Fprintf(os.Stderr, "task=%s not yet implemented\n", task)
	os.Exit(1)
}
