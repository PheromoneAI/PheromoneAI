package model

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"
	lru "github.com/hashicorp/golang-lru/v2"
)

// EinoChatModel is the eino chat-model interface the worker's adk agent needs.
// It is an alias of eino's model.BaseChatModel (Generate + Stream over
// []*schema.Message) so a team_models row can be resolved into the exact type
// adk.ChatModelAgentConfig.Model expects. The eino-ext provider implementations
// (openai/claude/qwen *ChatModel) satisfy it and additionally implement
// WithTools, which adk requires when the agent has tools.
//
// This lives in the model package (not the worker) per the add-worker-with-eino
// decision: the provider factories own eino adaptation, so the worker just
// calls LoadEinoModel and hands the result to adk. The legacy model.LLMProvider
// abstraction is retained for the admin handler's provider-name validation
// (GetProvider) — it is never invoked for chat in production.
type EinoChatModel = einomodel.BaseChatModel

// EinoProviderFactory builds an eino ChatModel from a decrypted ProviderConfig.
// The factory is registered per provider name (anthropic/openai/qwen) at worker
// process start and looked up by LoadEinoModel. It MUST NOT persist the
// plaintext APIKey beyond the returned model's lifetime.
type EinoProviderFactory func(ctx context.Context, cfg ProviderConfig) (EinoChatModel, error)

// einoRegistry holds the name → eino-factory mapping. Registered once at worker
// startup; read on every LoadEinoModel. A mutex guards the map so tests can
// register concurrently with reads, though production registration is
// single-threaded at main startup (mirrors the LLMProvider registry).
var (
	einoRegistryMu sync.RWMutex
	einoRegistry   = map[string]EinoProviderFactory{}
)

// RegisterEinoProvider records an eino factory under name. Registering the same
// name twice panics — providers register once at startup, so a duplicate is a
// programming error worth surfacing immediately rather than silently shadowing.
func RegisterEinoProvider(name string, factory EinoProviderFactory) {
	einoRegistryMu.Lock()
	defer einoRegistryMu.Unlock()
	if _, ok := einoRegistry[name]; ok {
		panic(fmt.Sprintf("model: eino provider %q already registered", name))
	}
	if factory == nil {
		panic(fmt.Sprintf("model: eino provider %q registered with nil factory", name))
	}
	einoRegistry[name] = factory
}

// GetEinoProvider returns the eino factory registered under name, or (nil, false).
func GetEinoProvider(name string) (EinoProviderFactory, bool) {
	einoRegistryMu.RLock()
	defer einoRegistryMu.RUnlock()
	f, ok := einoRegistry[name]
	return f, ok
}

// ErrEinoProviderNotRegistered is returned by LoadEinoModel when the team_models
// row's provider has no registered eino factory. Distinct from the legacy
// ErrProviderNotRegistered so the worker can tell "no eino adapter wired" (a
// deploy gap) from a generic lookup miss.
var ErrEinoProviderNotRegistered = errors.New("model: eino provider not registered")

// einoCacheEntry holds a built eino ChatModel plus its born-at timestamp for TTL
// checks and the provider name (for the worker's metrics label). Kept separate
// from the legacy cacheEntry (which holds an LLMProvider) so the two caches
// cannot drift; both share providerCacheTTL.
type einoCacheEntry struct {
	model    EinoChatModel
	provider string
	bornAt   time.Time
}

// newEinoCache builds the production LRU cache. A size error is impossible at
// the constant and would only indicate a programming bug.
func newEinoCache() *lru.Cache[string, einoCacheEntry] {
	c, _ := lru.New[string, einoCacheEntry](providerCacheSize)
	return c
}
