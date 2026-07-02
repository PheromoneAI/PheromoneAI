package a2a

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
)

// ProtocolVersion is the A2A protocol version this pheromoneai build speaks.
const ProtocolVersion = "0.3.0"

// defaultModes are the input/output modes every Agent Card advertises (v0.1
// fixed; a later proposal can make them per-skill configurable).
var defaultModes = []string{"text/plain", "application/json"}

// securitySchemes are the credential schemes the external API accepts.
var securitySchemes = []string{"bearer", "aksk"}

// Capabilities advertises what the Agent supports. v0.1: streaming yes (SSE),
// push notifications no (non-goal).
type Capabilities struct {
	Streaming         bool `json:"streaming"`
	PushNotifications bool `json:"pushNotifications"`
}

// SkillDescriptor is one entry in the Agent Card's skills array. v0.1 fills
// inputModes/outputModes with the card default (skills_registry has no per-skill
// mode columns); a later proposal can extend the schema.
type SkillDescriptor struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	InputModes  []string `json:"inputModes"`
	OutputModes []string `json:"outputModes"`
}

// AgentCard is the A2A Agent Card written to agents.agent_card and served at
// /.well-known/agent-card.json. Field shape follows the A2A protocol card spec
// (v0.3.0); provider/visibility/team_id are pheromoneai-specific extensions.
type AgentCard struct {
	Name               string            `json:"name"`
	Description        string            `json:"description"`
	URL                string            `json:"url"`
	Provider           string            `json:"provider"`
	Visibility         string            `json:"visibility"`
	TeamID             string            `json:"team_id"`
	Capabilities       Capabilities      `json:"capabilities"`
	Skills             []SkillDescriptor `json:"skills"`
	DefaultInputModes  []string          `json:"defaultInputModes"`
	DefaultOutputModes []string          `json:"defaultOutputModes"`
	SecuritySchemes    []string          `json:"securitySchemes"`
	ProtocolVersion    string            `json:"protocolVersion"`
}

// SkillRef is the minimal skill projection BuildAgentCard reads (name +
// description). Declared here so a2a does not import the sqlc gen package; the
// pg store adapts its skills_registry rows to this.
type SkillRef struct {
	Name        string
	Description string
}

// CardStore is the agent + skill read surface BuildAgentCard needs, defined here
// at the consumer and implemented by internal/store/pg (AgentStore already
// satisfies GetAgentByID; the pg layer adds a ListAgentSkills adapter returning
// []SkillRef).
type CardStore interface {
	GetAgentByID(ctx context.Context, agentID string) (agent.AgentRow, error)
	ListAgentSkills(ctx context.Context, agentID string) ([]SkillRef, error)
}

// BuildAgentCard constructs the Agent Card JSON for agentID. gatewayBaseURL is
// the gateway's external base (no trailing slash); the card's url field is
// {base}/agents/{agent_id}/.well-known/agent-card.json. Skills come from the
// store; an agent with no skills yields an empty (non-nil) skills array.
func BuildAgentCard(ctx context.Context, store CardStore, agentID, gatewayBaseURL string) (json.RawMessage, error) {
	row, err := store.GetAgentByID(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("a2a: load agent for card: %w", err)
	}
	skills, err := store.ListAgentSkills(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("a2a: load skills for card: %w", err)
	}

	descriptors := make([]SkillDescriptor, 0, len(skills))
	for _, s := range skills {
		descriptors = append(descriptors, SkillDescriptor{
			Name:        s.Name,
			Description: s.Description,
			InputModes:  defaultModes,
			OutputModes: defaultModes,
		})
	}

	card := AgentCard{
		Name:               row.Name,
		Description:        row.Description,
		URL:                fmt.Sprintf("%s/agents/%s/.well-known/agent-card.json", gatewayBaseURL, agentID),
		Provider:           "pheromoneai",
		Visibility:         row.Visibility,
		TeamID:             row.TeamID,
		Capabilities:       Capabilities{Streaming: true, PushNotifications: false},
		Skills:             descriptors,
		DefaultInputModes:  defaultModes,
		DefaultOutputModes: defaultModes,
		SecuritySchemes:    securitySchemes,
		ProtocolVersion:    ProtocolVersion,
	}
	b, err := json.Marshal(card)
	if err != nil {
		return nil, fmt.Errorf("a2a: marshal card: %w", err)
	}
	return b, nil
}

// MaybeRebuildAgentCard rebuilds the Agent Card and returns the new JSON, but on
// any failure it logs a WARN and returns oldCard unchanged — the publish / PATCH
// main flow must NOT be blocked by a card rebuild failure (spec: 失败不阻塞).
// gatewayBaseURL may be empty (the url field is then relative); the caller
// typically passes the configured gateway base.
func MaybeRebuildAgentCard(ctx context.Context, store CardStore, agentID, gatewayBaseURL string, oldCard json.RawMessage) json.RawMessage {
	card, err := BuildAgentCard(ctx, store, agentID, gatewayBaseURL)
	if err != nil {
		slog.Warn("agent_card_rebuild_failed", "agent_id", agentID, "error", err)
		return oldCard
	}
	return card
}
