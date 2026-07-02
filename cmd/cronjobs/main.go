// Command cronjobs is the entry point of the pheromoneai cronjobs binary.
//
// cronjobs is triggered by Kubernetes CronJob with args=[-task=<name>] to run
// one scheduled maintenance task (worker_heartbeat_timeout, agent_purge,
// team_purge, memory_retention, memory_vector_dedup, eval_share_cleanup,
// a2a_session_gc), or [-all] to run every task sequentially (local dev). Each
// task runs under a PG advisory lock so concurrent replicas cannot both execute
// it. After the task finishes, metrics are pushed to Pushgateway (the process
// exits before Prometheus could scrape it); a push failure is WARN-only. The
// process exits 0 on success/skip, 1 on task error (K8s sees a failed Job), 2
// on config/flag error.
package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/push"

	"github.com/PheromoneAI/pheromoneai/internal/bootstrap"
	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/cronjobs"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
)

func main() {
	var task string
	var all bool
	res := bootstrap.Run(config.ComponentCronjobs, os.Args[1:], func(fs *flag.FlagSet) {
		fs.StringVar(&task, "task", "", "name of the scheduled task to run (e.g. agent_purge, worker_heartbeat_timeout)")
		fs.BoolVar(&all, "all", false, "run all tasks sequentially (dev)")
	})

	if task == "" && !all {
		fmt.Fprintln(os.Stderr, "error: -task <name> or -all is required")
		os.Exit(2)
	}
	if task != "" && all {
		fmt.Fprintln(os.Stderr, "error: -task and -all are mutually exclusive")
		os.Exit(2)
	}

	stores := bootstrap.OpenStores(res.Cfg)
	defer stores.Shutdown()

	reg := prometheus.NewRegistry()
	metrics := cronjobs.NewMetrics(reg)
	runner := cronjobs.NewRunner(stores.PG.Pool, res.Cfg.Cronjobs, metrics)
	runner.SetStore(pg.NewCronjobStore(stores.PG.Pool))

	ctx, stop := bootstrap.SignalContext()
	defer stop()

	var err error
	if all {
		err = runner.RunAll(ctx)
	} else {
		err = runner.Run(ctx, task)
	}

	// Push metrics to Pushgateway (best-effort). cronjobs is a short-lived
	// process; Prometheus's scrape window may miss it, so we push once on
	// completion. A push failure is a monitoring concern, not a business
	// failure — log WARN and do not alter the exit code.
	if url := res.Cfg.Cronjobs.PushgatewayURL; url != "" {
		if perr := push.New(url, "pheromoneai-cronjobs").Gatherer(reg).Push(); perr != nil {
			slog.Warn("pushgateway push failed", "error", perr)
		}
	}

	if err != nil {
		slog.Error("cronjob failed", "task", task, "all", all, "error", err)
		os.Exit(1)
	}
	os.Exit(0)
}
