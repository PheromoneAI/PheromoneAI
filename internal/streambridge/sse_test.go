package streambridge

import (
	"strings"
	"testing"
)

func TestFormatSSEFrame_Standard(t *testing.T) {
	got := FormatSSEFrame(StreamEvent{
		EntryID:   "0-3",
		EventType: "token",
		Data:      []byte(`{"text":"hi"}`),
	})
	want := "id: 0-3\nevent: token\ndata: {\"text\":\"hi\"}\n\n"
	if string(got) != want {
		t.Fatalf("FormatSSEFrame mismatch:\nwant: %q\n got: %q", want, string(got))
	}
}

func TestFormatSSEFrame_MultilineDataSplits(t *testing.T) {
	got := FormatSSEFrame(StreamEvent{
		EntryID:   "0-7",
		EventType: "tool_result",
		Data:      []byte("line1\nline2\nline3"),
	})
	// Each line gets its own `data:` prefix; EventSource reassembles with \n.
	want := "id: 0-7\nevent: tool_result\ndata: line1\ndata: line2\ndata: line3\n\n"
	if string(got) != want {
		t.Fatalf("multiline mismatch:\nwant: %q\n got: %q", want, string(got))
	}
}

func TestHeartbeatFrame(t *testing.T) {
	got := HeartbeatFrame()
	const want = ": heartbeat\n\n"
	if string(got) != want {
		t.Fatalf("HeartbeatFrame mismatch: want %q got %q", want, string(got))
	}
}

func TestFormatSSEFrame_EmptyEntryID(t *testing.T) {
	// Events without an entry id (synthetic PG fallback events) omit the id line.
	got := FormatSSEFrame(StreamEvent{
		EntryID:   "",
		EventType: "end",
		Data:      []byte(`{}`),
	})
	want := "event: end\ndata: {}\n\n"
	if string(got) != want {
		t.Fatalf("empty entry id mismatch: want %q got %q", want, string(got))
	}
	// Must still end with two newlines per SSE spec.
	if !strings.HasSuffix(string(got), "\n\n") {
		t.Fatalf("frame must end with \\n\\n, got %q", string(got))
	}
}
