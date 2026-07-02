// Package httperr defines pheromoneai's unified HTTP error type and the central
// Respond helper that renders it. Every business handler returns *Error (or a
// plain error that Respond maps to 500) so the wire format is consistent across
// admin and gateway:
//
//	{"error":"agent_not_found","message":"...","details":{...},"trace_id":"..."}
//
// The error code is machine-readable snake_case; the message is human-readable;
// details is optional context; trace_id is injected by Respond from the request
// context so a client can correlate a failure with logs.
package httperr

// Error is the unified HTTP error. Status is not serialized (it drives the HTTP
// status code); the remaining fields form the JSON body. Callers construct it
// via New (or a factory) and optionally enrich it with WithDetail.
type Error struct {
	Status  int            `json:"-"`
	Code    string         `json:"error"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

// New builds an Error with the given HTTP status, machine code, and message.
func New(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

// WithDetail adds a single key/value to Details and returns the receiver for
// chaining. Details is allocated lazily.
func (e *Error) WithDetail(key string, value any) *Error {
	if e.Details == nil {
		e.Details = make(map[string]any)
	}
	e.Details[key] = value
	return e
}

// Error implements the error interface so *Error flows through code that
// expects a plain error. The string form is for logs/debugging, not the wire.
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Code + ": " + e.Message
}

// Common factories. Handlers SHOULD prefer these (or WithDetail on them) so the
// code strings stay stable and grep-able. New codes for a domain belong in that
// domain's package, not here.
var (
	ErrUnauthorized = New(401, "unauthorized", "authentication required")
	ErrForbidden    = New(403, "forbidden", "permission denied")
	ErrNotFound     = New(404, "not_found", "resource not found")
	ErrConflict     = New(409, "conflict", "resource already exists")
	ErrValidation   = New(422, "validation_failed", "request validation failed")
	ErrInternal     = New(500, "internal_error", "internal server error")
)
