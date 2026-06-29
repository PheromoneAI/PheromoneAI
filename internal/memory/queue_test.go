package memory

import (
	"testing"
)

func TestParseMember(t *testing.T) {
	cases := []struct {
		in      string
		wantUID string
		wantAID string
		wantErr bool
	}{
		{"u1:agent-rewriter", "u1", "agent-rewriter", false},
		{"uid-123:agent-456", "uid-123", "agent-456", false},
		{"no-colon", "", "", true},
		{":agent", "", "", true},     // empty uid
		{"uid:", "", "", true},       // empty agent_id
		{"a:b:c", "a", "b:c", false}, // first colon splits; remainder is agent_id
	}
	for _, c := range cases {
		m, err := parseMember(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("parseMember(%q): expected error, got %+v", c.in, m)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseMember(%q): unexpected error: %v", c.in, err)
		}
		if m.UID != c.wantUID || m.AgentID != c.wantAID {
			t.Errorf("parseMember(%q) = {%s,%s}, want {%s,%s}", c.in, m.UID, m.AgentID, c.wantUID, c.wantAID)
		}
	}
}

func TestMemberKey(t *testing.T) {
	if got := memberKey("u1", "agent-a"); got != "u1:agent-a" {
		t.Errorf("memberKey = %q, want u1:agent-a", got)
	}
}
