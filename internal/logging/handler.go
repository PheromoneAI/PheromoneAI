package logging

import (
	"context"
	"log/slog"
	"strings"
)

// traceCtxKey is the context key for trace context injected via
// InjectTraceContext.
type traceCtxKey struct{}

type traceCtx struct {
	TraceID string
	SpanID  string
}

// InjectTraceContext attaches trace_id/span_id to ctx so the log handler can
// pull them onto every record derived from that context. v0.1 sets these
// manually (e.g. at the gateway entry); a future OTel bridge will populate
// them automatically.
func InjectTraceContext(ctx context.Context, traceID, spanID string) context.Context {
	return context.WithValue(ctx, traceCtxKey{}, traceCtx{TraceID: traceID, SpanID: spanID})
}

// TraceFromContext returns the trace context stored on ctx, if any.
func TraceFromContext(ctx context.Context) (traceID, spanID string, ok bool) {
	tc, ok := ctx.Value(traceCtxKey{}).(traceCtx)
	if !ok {
		return "", "", false
	}
	return tc.TraceID, tc.SpanID, true
}

// secretKeywords are the case-insensitive substrings that mark an attribute
// key as sensitive. Kept in sync with internal/config's YAML scanner.
var secretKeywords = []string{
	"password",
	"secret",
	"api_key",
	"apikey",
	"token",
	"access_key",
	"refresh_token",
}

func isSecretKey(key string) bool {
	lower := strings.ToLower(key)
	for _, kw := range secretKeywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// redactHandler wraps an inner handler and scrubs secret-shaped attribute
// values (including those nested inside slog.Group) to "***redacted***".
type redactHandler struct {
	inner slog.Handler
}

func (h *redactHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.inner.Enabled(ctx, l)
}

func (h *redactHandler) Handle(ctx context.Context, r slog.Record) error {
	clone := slog.NewRecord(r.Time, r.Level, r.Message, r.PC)
	r.Attrs(func(a slog.Attr) bool {
		clone.AddAttrs(redactAttr(a))
		return true
	})
	return h.inner.Handle(ctx, clone)
}

func (h *redactHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	redacted := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		redacted[i] = redactAttr(a)
	}
	return &redactHandler{inner: h.inner.WithAttrs(redacted)}
}

func (h *redactHandler) WithGroup(name string) slog.Handler {
	return &redactHandler{inner: h.inner.WithGroup(name)}
}

// redactAttr returns a copy of a with secret values scrubbed. Group attrs are
// recursed so nested fields are covered.
func redactAttr(a slog.Attr) slog.Attr {
	if a.Equal(slog.Attr{}) {
		return a
	}
	if isSecretKey(a.Key) {
		return slog.Attr{Key: a.Key, Value: slog.StringValue("***redacted***")}
	}
	if a.Value.Kind() == slog.KindGroup {
		grp := a.Value.Group()
		out := make([]slog.Attr, len(grp))
		for i, g := range grp {
			out[i] = redactAttr(g)
		}
		return slog.Attr{Key: a.Key, Value: slog.GroupValue(out...)}
	}
	return a
}

// traceHandler injects trace_id/span_id from the context onto each record.
type traceHandler struct {
	inner slog.Handler
}

func (h *traceHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.inner.Enabled(ctx, l)
}

func (h *traceHandler) Handle(ctx context.Context, r slog.Record) error {
	if traceID, spanID, ok := TraceFromContext(ctx); ok {
		if traceID != "" {
			r.AddAttrs(slog.String("trace_id", traceID))
		}
		if spanID != "" {
			r.AddAttrs(slog.String("span_id", spanID))
		}
	}
	return h.inner.Handle(ctx, r)
}

func (h *traceHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &traceHandler{inner: h.inner.WithAttrs(attrs)}
}

func (h *traceHandler) WithGroup(name string) slog.Handler {
	return &traceHandler{inner: h.inner.WithGroup(name)}
}

// fixedFieldsHandler prepends service and version to every record so log
// aggregators can identify the emitting process.
type fixedFieldsHandler struct {
	service string
	version string
	inner   slog.Handler
}

func (h *fixedFieldsHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.inner.Enabled(ctx, l)
}

func (h *fixedFieldsHandler) Handle(ctx context.Context, r slog.Record) error {
	r.AddAttrs(
		slog.String("service", h.service),
		slog.String("version", h.version),
	)
	return h.inner.Handle(ctx, r)
}

func (h *fixedFieldsHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &fixedFieldsHandler{service: h.service, version: h.version, inner: h.inner.WithAttrs(attrs)}
}

func (h *fixedFieldsHandler) WithGroup(name string) slog.Handler {
	return &fixedFieldsHandler{service: h.service, version: h.version, inner: h.inner.WithGroup(name)}
}
