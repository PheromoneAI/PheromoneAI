package eval

import (
	"fmt"
	"strings"
)

// ExpandVarSets expands scenario var_sets into per-test-case variable maps.
// v0.1 uses zip (one-to-one): each var_set is one test_case. An empty/nil
// var_sets yields a single test_case with empty vars (the scenario still runs
// once with its literal step templates).
func ExpandVarSets(varSets []map[string]any) []map[string]any {
	if len(varSets) == 0 {
		return []map[string]any{{}}
	}
	out := make([]map[string]any, len(varSets))
	copy(out, varSets)
	return out
}

var placeholderDelim = []string{"{{", "}}"}

// Substitute replaces every {{key}} placeholder in tmpl with the string form of
// vars[key]. Unknown keys are left intact so mis-typed variable names surface
// in the rendered message instead of silently vanishing.
func Substitute(tmpl string, vars map[string]any) string {
	if vars == nil || !strings.Contains(tmpl, placeholderDelim[0]) {
		return tmpl
	}
	var b strings.Builder
	rest := tmpl
	for {
		start := strings.Index(rest, placeholderDelim[0])
		if start < 0 {
			b.WriteString(rest)
			return b.String()
		}
		b.WriteString(rest[:start])
		rest = rest[start+len(placeholderDelim[0]):]
		end := strings.Index(rest, placeholderDelim[1])
		if end < 0 {
			b.WriteString(placeholderDelim[0])
			b.WriteString(rest)
			return b.String()
		}
		key := strings.TrimSpace(rest[:end])
		rest = rest[end+len(placeholderDelim[1]):]
		if v, ok := vars[key]; ok {
			fmt.Fprintf(&b, "%v", v)
		} else {
			b.WriteString(placeholderDelim[0] + key + placeholderDelim[1])
		}
	}
}

// SubstituteValue recursively substitutes placeholders inside any value: strings
// are substituted, maps and slices are rebuilt element-wise, other scalars pass
// through. Used to render assertion config values that reference test vars.
func SubstituteValue(v any, vars map[string]any) any {
	switch x := v.(type) {
	case string:
		return Substitute(x, vars)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = SubstituteValue(val, vars)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = SubstituteValue(val, vars)
		}
		return out
	default:
		return v
	}
}
