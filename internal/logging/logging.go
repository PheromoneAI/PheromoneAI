// Package logging initializes the process-wide slog logger and provides
// context-scoped loggers.
//
// The default handler emits JSON to stdout with fixed fields (time, level,
// msg, service, version) plus any trace_id/span_id carried on the context.
// Secret-shaped attribute keys are redacted to "***redacted***" so a stray
// `slog.Info("config", "config", cfg)` cannot leak credentials.
package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
)

// Options configures the process logger.
type Options struct {
	Service string // written as the `service` field (e.g. "pheromoneai-gateway")
	Version string // written as the `version` field
	Level   string // debug / info / warn / error
	Format  string // json / text
	Output  string // stdout / file:/path
}

var (
	global     atomic.Pointer[slog.Logger]
	globalMu   sync.Mutex // guards Init's writer lifecycle
	globalFile *os.File   // non-nil when Output is a file, for Close
)

// Init installs the process-wide logger from Options. It is safe to call once
// at startup; subsequent calls replace the logger (and close any prior file).
func Init(opts Options) error {
	if opts.Service == "" {
		return fmt.Errorf("logging: service is required")
	}

	w, err := writerFor(opts.Output)
	if err != nil {
		return err
	}

	level, err := parseLevel(opts.Level)
	if err != nil {
		return err
	}

	base, err := baseHandler(opts.Format, w, level)
	if err != nil {
		return err
	}

	// Wrap order (outermost first): redact → trace → fixed-fields.
	// fixedFields adds service/version to every record; trace injects
	// trace_id/span_id from context; redact scrubs secret values.
	handler := &fixedFieldsHandler{
		service: opts.Service,
		version: opts.Version,
		inner: &traceHandler{
			inner: &redactHandler{inner: base},
		},
	}

	l := slog.New(handler)
	global.Store(l)
	slog.SetDefault(l)
	return nil
}

// Close releases the log file if Output targeted one. Safe to call at shutdown.
func Close() error {
	globalMu.Lock()
	defer globalMu.Unlock()
	if globalFile != nil {
		err := globalFile.Close()
		globalFile = nil
		return err
	}
	return nil
}

// L returns the process-wide logger. Before Init it returns a default logger
// writing to stderr so early code does not panic.
func L() *slog.Logger {
	if l := global.Load(); l != nil {
		return l
	}
	return slog.Default()
}

type ctxKey struct{}

// WithContext returns ctx carrying logger so that FromContext can retrieve it.
func WithContext(ctx context.Context, logger *slog.Logger) context.Context {
	if logger == nil {
		return ctx
	}
	return context.WithValue(ctx, ctxKey{}, logger)
}

// FromContext returns the logger stored on ctx, falling back to the global
// logger when none is present. It never returns nil.
func FromContext(ctx context.Context) *slog.Logger {
	if l, ok := ctx.Value(ctxKey{}).(*slog.Logger); ok && l != nil {
		return l
	}
	return L()
}

func writerFor(output string) (io.Writer, error) {
	switch {
	case output == "" || output == "stdout":
		return os.Stdout, nil
	case output == "stderr":
		return os.Stderr, nil
	case strings.HasPrefix(output, "file:"):
		path := strings.TrimPrefix(output, "file:")
		globalMu.Lock()
		defer globalMu.Unlock()
		// Close a previously opened file before opening a new one.
		if globalFile != nil {
			_ = globalFile.Close()
			globalFile = nil
		}
		// 0o644 is intentional: the log file must be readable by the node
		// log collector (Promtail) running as a different user.
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644) //nolint:gosec // G302: collector needs read access
		if err != nil {
			return nil, fmt.Errorf("logging: open %s: %w", path, err)
		}
		globalFile = f
		return f, nil
	default:
		return nil, fmt.Errorf("logging: unsupported output %q (use stdout|stderr|file:/path)", output)
	}
}

func parseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("logging: unsupported level %q (debug|info|warn|error)", s)
	}
}

func baseHandler(format string, w io.Writer, level slog.Level) (slog.Handler, error) {
	opts := &slog.HandlerOptions{Level: level}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "json":
		return slog.NewJSONHandler(w, opts), nil
	case "text":
		return slog.NewTextHandler(w, opts), nil
	default:
		return nil, fmt.Errorf("logging: unsupported format %q (json|text)", format)
	}
}
