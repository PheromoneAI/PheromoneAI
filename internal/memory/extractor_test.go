package memory

import (
	"testing"
)

func TestParseUpdateExisting(t *testing.T) {
	cases := []struct {
		in   string
		want int64
		ok   bool
	}{
		{"id_7", 7, true},
		{"id_42", 42, true},
		{"", 0, false},
		{"7", 0, false},    // no id_ prefix
		{"id_", 0, false},  // no number
		{"id_x", 0, false}, // non-numeric
	}
	for _, c := range cases {
		got, ok := parseUpdateExisting(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("parseUpdateExisting(%q) = (%d,%v), want (%d,%v)", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestParseExtractionJSON_Strict(t *testing.T) {
	in := `{"topOfMind":{"summary":"busy week","shouldUpdate":true},"facts":[{"content":"likes python","category":"preference","confidence":0.9,"update_existing":null}]}`
	r, err := parseExtractionJSON(in)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.TopOfMind == nil || !r.TopOfMind.ShouldUpdate {
		t.Error("topOfMind not parsed")
	}
	if r.TopOfMind.Summary != "busy week" {
		t.Errorf("summary = %q", r.TopOfMind.Summary)
	}
	if len(r.Facts) != 1 || r.Facts[0].Content != "likes python" {
		t.Errorf("facts = %+v", r.Facts)
	}
}

func TestParseExtractionJSON_CodeFence(t *testing.T) {
	in := "Here is the result:\n```json\n{\"facts\":[]}\n```\n"
	r, err := parseExtractionJSON(in)
	if err != nil {
		t.Fatalf("parse fenced: %v", err)
	}
	if r == nil || len(r.Facts) != 0 {
		t.Error("fenced JSON should parse to empty facts")
	}
}

func TestParseExtractionJSON_NoJSON(t *testing.T) {
	if _, err := parseExtractionJSON("I cannot help with that"); err == nil {
		t.Error("expected error for non-JSON response")
	}
}

func TestBuildExtractionPrompt_IncludesExistingAndDialogue(t *testing.T) {
	existing := []Memory{
		{ID: 7, MemoryType: FactType, Content: "likes formal tone", Confidence: 0.9},
	}
	dialogue := []Message{{Role: "user", Content: "hi"}, {Role: "assistant", Content: "hello"}}
	p := buildExtractionPrompt(existing, dialogue)
	for _, want := range []string{"id_7", "likes formal tone", "hi", "hello", "JSON"} {
		if !containsStr(p, want) {
			t.Errorf("prompt missing %q", want)
		}
	}
}

func TestBuildExtractionPrompt_NoExisting(t *testing.T) {
	p := buildExtractionPrompt(nil, []Message{{Role: "user", Content: "x"}})
	if !containsStr(p, "(无)") {
		t.Error("prompt should note no existing memories")
	}
}

func containsStr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
