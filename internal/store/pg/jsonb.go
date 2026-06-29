package pg

import (
	"encoding/json"
	"fmt"
)

// jsonb.go holds the JSONB ↔ Go marshal helpers used by the plugin store
// (skills_registry/mcp_servers/agent_mcp_servers carry several JSONB columns
// decoded to []byte by sqlc). These are the first JSONB columns in the
// codebase; earlier stores (teams, team_models) had none.

// jsonBytes marshals v to JSONB-ready []byte. A nil map/slice marshals to the
// JSON null literal (not "null" the string) so the column reads as SQL NULL
// only when the caller passes a nil []byte directly; for empty-but-present
// values use jsonRaw([]byte("[]")) etc.
func jsonBytes(v any) []byte {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		// marshaling a map[string]any / []any from JSON-decoded input cannot
		// fail in practice; a failure indicates a programming bug.
		panic(fmt.Sprintf("pg: marshal jsonb: %v", err))
	}
	return b
}

// mapFromJSON decodes a JSONB []byte into map[string]any. A nil/empty byte
// slice yields nil (no headers/env). Invalid JSON yields nil rather than an
// error so a malformed row degrades gracefully instead of failing the load.
func mapFromJSON(b []byte) map[string]any {
	if len(b) == 0 {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil
	}
	return m
}

// sliceAnyFromJSON decodes a JSONB []byte into []any (for args, allowed_tools).
func sliceAnyFromJSON(b []byte) []any {
	if len(b) == 0 {
		return nil
	}
	var s []any
	if err := json.Unmarshal(b, &s); err != nil {
		return nil
	}
	return s
}

// sliceStringFromJSON decodes a JSONB []byte into []string (for tool_groups).
func sliceStringFromJSON(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	var s []string
	if err := json.Unmarshal(b, &s); err != nil {
		return nil
	}
	return s
}
