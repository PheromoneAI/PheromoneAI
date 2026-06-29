package memory

import (
	"strings"
	"testing"
)

func TestBuildDialogue_FiltersUserAssistant(t *testing.T) {
	input := []Message{
		{Role: "user", Content: "hi"},
		{Role: "tool", Content: "tool result"}, // excluded
		{Role: "assistant", Content: "hello"},
		{Role: "system", Content: "sys"}, // excluded
		{Role: "user", Content: "how are you"},
	}
	got := buildDialogue(input, "I am fine")
	// 3 user/assistant from input + 1 appended assistant output = 4.
	if len(got) != 4 {
		t.Fatalf("len = %d, want 4: %+v", len(got), got)
	}
	for _, m := range got {
		if m.Role != "user" && m.Role != "assistant" {
			t.Errorf("non-user/assistant leaked: %+v", m)
		}
	}
	// Last must be the appended assistant output.
	if got[len(got)-1].Content != "I am fine" {
		t.Errorf("last = %q, want appended output", got[len(got)-1].Content)
	}
}

func TestBuildDialogue_TruncatesToTen(t *testing.T) {
	input := make([]Message, 15)
	for i := range input {
		input[i] = Message{Role: "user", Content: "m" + string(rune('a'+i))}
	}
	got := buildDialogue(input, "")
	if len(got) != 10 {
		t.Fatalf("len = %d, want 10 (truncated)", len(got))
	}
	// The LAST 10 are kept (most recent dialogue).
	if got[0].Content != "m"+string(rune('a'+5)) {
		t.Errorf("first kept = %q, want m%c (last 10)", got[0].Content, rune('a'+5))
	}
}

func TestBuildDialogue_TruncatesLongMessage(t *testing.T) {
	long := strings.Repeat("x", maxMessageChars+100)
	got := buildDialogue([]Message{{Role: "user", Content: long}}, "")
	if len(got[0].Content) != maxMessageChars {
		t.Errorf("message len = %d, want %d", len(got[0].Content), maxMessageChars)
	}
}

func TestBuildDialogue_Empty(t *testing.T) {
	if got := buildDialogue(nil, ""); len(got) != 0 {
		t.Errorf("empty input + empty output = %d, want 0", len(got))
	}
}

func TestBuildDialogue_OutputAlreadyLast(t *testing.T) {
	// If the final assistant output is already the last assistant message, do not duplicate.
	input := []Message{
		{Role: "user", Content: "hi"},
		{Role: "assistant", Content: "hello"},
	}
	got := buildDialogue(input, "hello")
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2 (no duplicate output)", len(got))
	}
}

func TestIsEvalThread(t *testing.T) {
	cases := map[string]bool{
		"eval-abc": true,
		"eval-":    true,
		"eval":     false, // no dash
		"thread-1": false,
		"evaluate": false,
	}
	for in, want := range cases {
		if got := isEvalThread(in); got != want {
			t.Errorf("isEvalThread(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestCtxKey(t *testing.T) {
	if got := ctxKey("u1", "agent-A", "thread-9"); got != "memory:ctx:u1:agent-A:thread-9" {
		t.Errorf("ctxKey = %q", got)
	}
}
