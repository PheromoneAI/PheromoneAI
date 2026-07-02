// Package bootstrap wires the shared startup sequence common to every
// pheromoneai binary: parse flags, load config, validate, initialize logging,
// emit a startup banner. Each cmd main calls Bootstrap and then proceeds with
// its own component-specific setup.
package bootstrap

import (
	"flag"
	"fmt"
	"log/slog"
	"os"

	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/logging"
	"github.com/PheromoneAI/pheromoneai/pkg/version"
)

// Result holds the loaded configuration after a successful Bootstrap.
type Result struct {
	Cfg       *config.Config
	Component config.Component
}

// Run executes the shared startup sequence for the named component. On any
// failure (config read, validation, logger init) it prints to stderr and exits
// with code 2, matching the spec's fail-fast contract. The returned Result is
// only used when the process continues.
//
// Flags registered: --config (path) and --version. extraFlags, when non-nil,
// is invoked with the FlagSet before parsing so a caller can register its own
// flags (e.g. cronjobs -task) on the same set.
func Run(component config.Component, args []string, extraFlags func(*flag.FlagSet)) Result {
	fs := flag.NewFlagSet(string(component), flag.ContinueOnError)
	if extraFlags != nil {
		extraFlags(fs)
	}
	configPath := fs.String("config", "", "path to config file (overrides env-based discovery)")
	showVersion := fs.Bool("version", false, "print version information and exit")
	if err := fs.Parse(args); err != nil {
		exit2("parse flags: %v", err)
	}

	if *showVersion {
		fmt.Println(version.String(serviceName(component)))
		os.Exit(0)
	}

	cfg, err := config.Load(component, *configPath, nil)
	if err != nil {
		exit2("load config: %v", err)
	}

	if err := config.Validate(cfg, component); err != nil {
		exit2("config invalid: %v", err)
	}

	if err := logging.Init(logging.Options{
		Service: serviceName(component),
		Version: version.Version,
		Level:   cfg.Logging.Level,
		Format:  cfg.Logging.Format,
		Output:  cfg.Logging.Output,
	}); err != nil {
		exit2("init logging: %v", err)
	}

	// service/version are injected by the fixedFieldsHandler; only emit the
	// remaining banner fields here to avoid duplicating them.
	slog.Info("starting",
		"commit", version.Commit,
		"env", cfg.App.Env,
		"pid", os.Getpid(),
	)

	return Result{Cfg: cfg, Component: component}
}

// serviceName returns the log/metrics service label for a component.
func serviceName(c config.Component) string {
	return "pheromoneai-" + string(c)
}

// exit2 prints a message to stderr and exits with code 2 (config/startup
// failure), per the spec's fail-fast contract.
func exit2(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "error: "+format+"\n", args...)
	os.Exit(2)
}
