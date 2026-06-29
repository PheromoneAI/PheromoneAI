package eval

import (
	"reflect"
	"testing"
)

func TestExpandVarSets_ZipOneToOne(t *testing.T) {
	varSets := []map[string]any{
		{"a": 1, "b": 2},
		{"a": 3, "b": 4},
	}
	got := ExpandVarSets(varSets)
	want := []map[string]any{
		{"a": 1, "b": 2},
		{"a": 3, "b": 4},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExpandVarSets zip = %v, want %v", got, want)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 test cases, got %d", len(got))
	}
}

func TestExpandVarSets_EmptyYieldsSingleEmpty(t *testing.T) {
	got := ExpandVarSets([]map[string]any{})
	if len(got) != 1 {
		t.Fatalf("expected 1 test case for empty var_sets, got %d", len(got))
	}
	if len(got[0]) != 0 {
		t.Fatalf("expected empty vars, got %v", got[0])
	}
}

func TestExpandVarSets_NilYieldsSingleEmpty(t *testing.T) {
	got := ExpandVarSets(nil)
	if len(got) != 1 {
		t.Fatalf("expected 1 test case for nil var_sets, got %d", len(got))
	}
}

func TestSubstitute_ReplacesPlaceholders(t *testing.T) {
	tmpl := "翻译: {{text}}"
	vars := map[string]any{"text": "Hello"}
	got := Substitute(tmpl, vars)
	want := "翻译: Hello"
	if got != want {
		t.Fatalf("Substitute = %q, want %q", got, want)
	}
}

func TestSubstitute_MultiplePlaceholders(t *testing.T) {
	tmpl := "{{greeting}}, {{name}}! ({{name}})"
	vars := map[string]any{"greeting": "Hi", "name": "Ada"}
	got := Substitute(tmpl, vars)
	want := "Hi, Ada! (Ada)"
	if got != want {
		t.Fatalf("Substitute = %q, want %q", got, want)
	}
}

func TestSubstitute_UnknownKeyLeftIntact(t *testing.T) {
	tmpl := "hello {{missing}} world"
	vars := map[string]any{"other": 1}
	got := Substitute(tmpl, vars)
	want := "hello {{missing}} world"
	if got != want {
		t.Fatalf("Substitute unknown key = %q, want %q (left intact)", got, want)
	}
}

func TestSubstitute_NonStringValue(t *testing.T) {
	tmpl := "count={{n}} active={{a}}"
	vars := map[string]any{"n": 42, "a": true}
	got := Substitute(tmpl, vars)
	want := "count=42 active=true"
	if got != want {
		t.Fatalf("Substitute non-string = %q, want %q", got, want)
	}
}

func TestSubstituteValue_RecursesMap(t *testing.T) {
	in := map[string]any{
		"expected": "{{text}}",
		"nested": map[string]any{
			"v": "pre-{{text}}-post",
		},
	}
	vars := map[string]any{"text": "X"}
	got := SubstituteValue(in, vars).(map[string]any)
	if got["expected"] != "X" {
		t.Fatalf("expected replaced to X, got %v", got["expected"])
	}
	nested := got["nested"].(map[string]any)
	if nested["v"] != "pre-X-post" {
		t.Fatalf("nested.v = %q, want pre-X-post", nested["v"])
	}
}

func TestSubstituteValue_RecursesSlice(t *testing.T) {
	in := []any{"{{a}}", map[string]any{"k": "{{a}}"}}
	vars := map[string]any{"a": "Z"}
	got := SubstituteValue(in, vars).([]any)
	if got[0] != "Z" {
		t.Fatalf("slice[0] = %v, want Z", got[0])
	}
	if got[1].(map[string]any)["k"] != "Z" {
		t.Fatalf("slice[1].k = %v, want Z", got[1])
	}
}

func TestSubstituteValue_PassesThroughNonStringScalar(t *testing.T) {
	if got := SubstituteValue(42, nil); got != 42 {
		t.Fatalf("int passthrough = %v, want 42", got)
	}
	if got := SubstituteValue(true, nil); got != true {
		t.Fatalf("bool passthrough = %v, want true", got)
	}
	if got := SubstituteValue(nil, nil); got != nil {
		t.Fatalf("nil passthrough = %v, want nil", got)
	}
}
