package model

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// ProviderConfig carries the values a Provider factory needs to build one LLM
// client instance. It is assembled by LoadModel from a team_models row:
// APIKey is the decrypted plaintext (lives only in-process), BaseURL/ModelName
// come from the row, and the defaults fall back to the row's default_* fields
// when present.
type ProviderConfig struct {
	APIKey             string
	BaseURL            string
	ModelName          string
	DefaultMaxTokens   int
	DefaultTemperature float64
	DefaultTopP        float64
}

// Role labels a message's sender, mirroring the OpenAI/Anthropic chat roles.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Message is one chat turn. Content is the text body; ToolCalls/ToolCallID are
// reserved for tool-use turns (populated by Phase 6 eino wiring).
type Message struct {
	Role       Role   `json:"role"`
	Content    string `json:"content"`
	ToolCallID string `json:"tool_call_id,omitempty"`
}

// ChatRequest is the pheromoneai-internal chat call. MaxTokens/Temperature/TopP
// override the model's defaults; zero means "use the model default".
type ChatRequest struct {
	Messages    []Message
	MaxTokens   int
	Temperature float64
	TopP        float64
}

// ChatResponse is the non-streaming reply.
type ChatResponse struct {
	Message      Message
	Usage        Usage
	FinishReason string
}

// Usage reports token accounting (populated by the provider; enforced as quota
// by the rate-limit-quota proposal).
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
}

// TokenEvent is one streamed token chunk. Done is set on the terminating event.
type TokenEvent struct {
	Delta string
	Done  bool
	Usage *Usage
}

// LLMProvider is the pheromoneai-internal LLM abstraction. v0.1 stub providers
// satisfy it with ErrNotImplemented; Phase 6 (add-worker-with-eino) replaces
// the stubs with eino-backed adapters that also satisfy eino's
// model.BaseChatModel so they can be passed to adk.ChatModelAgentConfig.Model.
type LLMProvider interface {
	// Chat performs a non-streaming completion.
	Chat(ctx context.Context, req *ChatRequest) (*ChatResponse, error)
	// ChatStream performs a streaming completion, emitting TokenEvents until
	// a Done event or ctx cancellation.
	ChatStream(ctx context.Context, req *ChatRequest) (<-chan *TokenEvent, error)
}

// ProviderFactory builds a Provider from a config. Factories are registered at
// startup via RegisterProvider / RegisterAllBuiltinProviders and looked up by
// the loader via GetProvider.
type ProviderFactory func(cfg ProviderConfig) (LLMProvider, error)

// ErrProviderNotRegistered is returned by LoadModel when team_models.provider
// has no registered factory.
var ErrProviderNotRegistered = errors.New("model: provider not registered")

// ErrNotImplemented is returned by stub provider Chat/ChatStream. Phase 6
// replaces the stubs with eino-backed adapters.
var ErrNotImplemented = errors.New("model: provider not implemented (eino wiring arrives in Phase 6)")

// registry holds the name → factory mapping. Registered once at startup;
// read on every LoadModel. A mutex guards the map so RegisterProvider is safe
// to call from tests concurrently with reads, though production registration
// is single-threaded at main startup.
var (
	registryMu sync.RWMutex
	registry   = map[string]ProviderFactory{}
)

// RegisterProvider records a factory under name. Registering the same name
// twice panics — providers are registered once at startup, so a duplicate is a
// programming error worth surfacing immediately rather than silently shadowing.
func RegisterProvider(name string, factory ProviderFactory) {
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, ok := registry[name]; ok {
		panic(fmt.Sprintf("model: provider %q already registered", name))
	}
	if factory == nil {
		panic(fmt.Sprintf("model: provider %q registered with nil factory", name))
	}
	registry[name] = factory
}

// GetProvider returns the factory registered under name, or (nil, false) when
// no such provider is registered.
func GetProvider(name string) (ProviderFactory, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	f, ok := registry[name]
	return f, ok
}

// RegisteredProviders returns the names of all registered providers, for the
// POST handler's provider validation. The slice is a snapshot; order is not
// guaranteed.
func RegisteredProviders() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]string, 0, len(registry))
	for name := range registry {
		out = append(out, name)
	}
	return out
}
