package a2a

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
)

// fakeCardStore is an in-memory CardStore for unit tests.
type fakeCardStore struct {
	agent  agent.AgentRow
	skills []SkillRef
	// when set, GetAgentByID returns this error (simulates a vanished agent).
	getErr error
}

func (f *fakeCardStore) GetAgentByID(_ context.Context, _ string) (agent.AgentRow, error) {
	if f.getErr != nil {
		return agent.AgentRow{}, f.getErr
	}
	return f.agent, nil
}

func (f *fakeCardStore) ListAgentSkills(_ context.Context, _ string) ([]SkillRef, error) {
	return f.skills, nil
}

func TestBuildAgentCard_FullFields(t *testing.T) {
	store := &fakeCardStore{
		agent: agent.AgentRow{
			AgentID:     "agent- translator-1",
			Name:        "翻译助手",
			Description: "中英互译",
			TeamID:      "team-1",
			TeamName:    "Acme",
			Visibility:  "public",
			Status:      agent.StatusPublished,
		},
		skills: []SkillRef{
			{Name: "translation", Description: "通用翻译技能"},
			{Name: "glossary", Description: "术语表"},
		},
	}
	card, err := BuildAgentCard(context.Background(), store, "agent-translator-1", "https://gw.example.com")
	if err != nil {
		t.Fatalf("BuildAgentCard: %v", err)
	}
	var c AgentCard
	if err := json.Unmarshal(card, &c); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if c.Name != "翻译助手" {
		t.Errorf("Name = %q", c.Name)
	}
	if c.Description != "中英互译" {
		t.Errorf("Description = %q", c.Description)
	}
	if c.Provider != "pheromoneai" {
		t.Errorf("Provider = %q, want pheromoneai", c.Provider)
	}
	if c.Visibility != "public" {
		t.Errorf("Visibility = %q", c.Visibility)
	}
	if c.TeamID != "team-1" {
		t.Errorf("TeamID = %q", c.TeamID)
	}
	if c.URL != "https://gw.example.com/agents/agent-translator-1/.well-known/agent-card.json" {
		t.Errorf("URL = %q", c.URL)
	}
	if c.ProtocolVersion != "0.3.0" {
		t.Errorf("ProtocolVersion = %q", c.ProtocolVersion)
	}
	if !c.Capabilities.Streaming || c.Capabilities.PushNotifications {
		t.Errorf("Capabilities = %+v, want {streaming:true, pushNotifications:false}", c.Capabilities)
	}
	if len(c.Skills) != 2 {
		t.Fatalf("Skills len = %d, want 2", len(c.Skills))
	}
	if c.Skills[0].Name != "translation" || c.Skills[0].Description != "通用翻译技能" {
		t.Errorf("Skills[0] = %+v", c.Skills[0])
	}
	for _, s := range c.Skills {
		if len(s.InputModes) == 0 || len(s.OutputModes) == 0 {
			t.Errorf("skill %q has empty modes", s.Name)
		}
	}
	if len(c.DefaultInputModes) != 2 || c.DefaultInputModes[0] != "text/plain" {
		t.Errorf("DefaultInputModes = %v", c.DefaultInputModes)
	}
	if len(c.DefaultOutputModes) != 2 || c.DefaultOutputModes[0] != "text/plain" {
		t.Errorf("DefaultOutputModes = %v", c.DefaultOutputModes)
	}
	if len(c.SecuritySchemes) != 2 {
		t.Errorf("SecuritySchemes = %v", c.SecuritySchemes)
	}
}

func TestBuildAgentCard_NoSkills(t *testing.T) {
	// An agent with no skills yields an empty (non-nil) skills array.
	store := &fakeCardStore{
		agent: agent.AgentRow{AgentID: "a1", Name: "n", TeamID: "t1", Visibility: "private"},
	}
	card, err := BuildAgentCard(context.Background(), store, "a1", "https://gw.example.com")
	if err != nil {
		t.Fatalf("BuildAgentCard: %v", err)
	}
	var c AgentCard
	if err := json.Unmarshal(card, &c); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if c.Skills == nil {
		t.Error("Skills is nil, want empty slice (so JSON is [] not null)")
	}
	if len(c.Skills) != 0 {
		t.Errorf("Skills len = %d, want 0", len(c.Skills))
	}
}

func TestBuildAgentCard_AgentNotFound(t *testing.T) {
	store := &fakeCardStore{getErr: errors.New("no rows")}
	_, err := BuildAgentCard(context.Background(), store, "missing", "https://gw.example.com")
	if err == nil {
		t.Fatal("BuildAgentCard missing agent: want error, got nil")
	}
}

func TestMaybeRebuildAgentCard_FailureDoesNotBlock(t *testing.T) {
	// MaybeRebuildAgentCard swallows the BuildAgentCard error (WARN + keep old),
	// returning the old card unchanged. It must NOT return an error to the caller
	// (the publish/PATCH main flow must not be blocked by a card rebuild failure).
	store := &fakeCardStore{getErr: errors.New("boom")}
	old := json.RawMessage(`{"old":true}`)
	out := MaybeRebuildAgentCard(context.Background(), store, "a1", "https://gw.example.com", old)
	if !bytes.Equal(out, old) {
		t.Errorf("MaybeRebuildAgentCard on failure: out = %s, want old unchanged", out)
	}
}
