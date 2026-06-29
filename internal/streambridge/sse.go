package streambridge

import (
	"strings"
)

// FormatSSEFrame serializes a StreamEvent as a Server-Sent-Events frame:
//
//	id: <EntryID>      (omitted when EntryID is empty — synthetic events)
//	event: <EventType>
//	data: <line>
//	[ data: <line> ... ]
//	<blank line>
//
// Multi-line Data is split into one `data:` prefix per line so a browser
// EventSource reassembles the original bytes (the SSE spec joins data lines with
// "\n"). Every frame ends with a blank line ("\n\n"). Gateway owns the HTTP
// write; this helper never touches the ResponseWriter.
func FormatSSEFrame(ev StreamEvent) []byte {
	var b strings.Builder
	if ev.EntryID != "" {
		b.WriteString("id: ")
		b.WriteString(ev.EntryID)
		b.WriteByte('\n')
	}
	b.WriteString("event: ")
	b.WriteString(ev.EventType)
	b.WriteByte('\n')
	// Split on \n; each fragment gets its own "data:" prefix. A trailing newline
	// in Data would otherwise drop the final empty fragment, so use Split (keeps
	// a trailing "" only if Data ends with \n) and emit every non-redundant line.
	lines := strings.Split(string(ev.Data), "\n")
	for _, line := range lines {
		b.WriteString("data: ")
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	return []byte(b.String())
}

// HeartbeatFrame is the SSE comment line sent as a keep-alive. A leading ":"
// makes the browser ignore the line (per spec), but the connection is kept
// alive, defeating idle proxies that would otherwise buffer or close it.
func HeartbeatFrame() []byte {
	return []byte(": heartbeat\n\n")
}
