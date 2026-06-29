package model

import (
	"context"
	"errors"
	"fmt"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"
)

// Loader cache sizing (design §Provider 实例缓存).
const (
	providerCacheSize = 256
	providerCacheTTL  = 60 * time.Second
)

// ErrModelDisabled is returned by LoadModel when the row exists but
// enabled=FALSE. Distinct from ErrModelNotFound so the caller can surface
// "model disabled" vs "model not found" to the run error message.
var ErrModelDisabled = errors.New("model: model is disabled")

// cacheEntry holds a built provider plus its born-at timestamp for TTL checks.
// hashicorp/golang-lru has no native TTL, so the loader checks bornAt on read
// and rebuilds when the entry is older than providerCacheTTL.
type cacheEntry struct {
	provider LLMProvider
	bornAt   time.Time
}

// Loader resolves a team_models row into a ready LLMProvider: it reads the row,
// rejects disabled/missing rows, decrypts the API key, looks up the registered
// factory, and builds (and caches) the provider. The cache keys on team_model
// id; Invalidate drops a key so a PATCH/DELETE forces a rebuild on next load.
//
// Phase 6 (add-worker-with-eino) wires LoadModel into the eino runner; v0.1
// ships the loader so the registry/decryption/cache path is testable now.
type Loader struct {
	store Store
	km    *KeyManager
	cache *lru.Cache[string, cacheEntry]
	// einoCache holds eino ChatModels built from the same team_models rows.
	// Separate from cache so the legacy LLMProvider path (admin validation) and
	// the eino path (worker execution) cannot evict each other; both share the
	// same TTL. Built lazily so admin/cronjobs binaries that never load eino
	// models pay nothing.
	einoCache *lru.Cache[string, einoCacheEntry]
}

// NewLoader builds a Loader over the given store and key manager. The LRU is
// created with providerCacheSize; a size error is impossible at this constant
// and would only indicate a programming bug.
func NewLoader(store Store, km *KeyManager) *Loader {
	c, _ := lru.New[string, cacheEntry](providerCacheSize)
	return &Loader{store: store, km: km, cache: c, einoCache: newEinoCache()}
}

// LoadModel resolves teamModelID into a cached LLMProvider. On a cache hit
// (within TTL) it skips the DB read, decryption, and factory call. The team_id
// scoping is NOT enforced here — LoadModel is called by the worker which has
// already resolved the agent → model; admin handlers use the Store directly for
// scoped reads.
func (l *Loader) LoadModel(ctx context.Context, teamModelID string) (LLMProvider, error) {
	if e, ok := l.cache.Get(teamModelID); ok {
		if time.Since(e.bornAt) < providerCacheTTL {
			return e.provider, nil
		}
		l.cache.Remove(teamModelID)
	}

	row, apiKey, err := l.loadRowAndKey(ctx, teamModelID)
	if err != nil {
		return nil, err
	}

	factory, ok := GetProvider(row.Provider)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrProviderNotRegistered, row.Provider)
	}

	provider, err := factory(ProviderConfig{
		APIKey:             apiKey,
		BaseURL:            row.APIBaseURL,
		ModelName:          row.ModelName,
		DefaultMaxTokens:   int(row.DefaultMaxTokens),
		DefaultTemperature: row.DefaultTemperature,
		DefaultTopP:        row.DefaultTopP,
	})
	if err != nil {
		return nil, err
	}

	l.cache.Add(teamModelID, cacheEntry{provider: provider, bornAt: time.Now()})
	return provider, nil
}

// LoadEinoModel resolves teamModelID into a cached eino ChatModel plus the
// provider name (the worker uses the name as a low-cardinality metrics label).
// The row read + decryption path is shared with LoadModel; only the factory
// differs (eino vs legacy). The worker's adk runner calls this per run; a cache
// hit (within TTL) skips the DB read, decryption, and eino client construction.
func (l *Loader) LoadEinoModel(ctx context.Context, teamModelID string) (EinoChatModel, string, error) {
	if e, ok := l.einoCache.Get(teamModelID); ok {
		if time.Since(e.bornAt) < providerCacheTTL {
			return e.model, e.provider, nil
		}
		l.einoCache.Remove(teamModelID)
	}

	row, apiKey, err := l.loadRowAndKey(ctx, teamModelID)
	if err != nil {
		return nil, "", err
	}

	factory, ok := GetEinoProvider(row.Provider)
	if !ok {
		return nil, "", fmt.Errorf("%w: %s", ErrEinoProviderNotRegistered, row.Provider)
	}

	cm, err := factory(ctx, ProviderConfig{
		APIKey:             apiKey,
		BaseURL:            row.APIBaseURL,
		ModelName:          row.ModelName,
		DefaultMaxTokens:   int(row.DefaultMaxTokens),
		DefaultTemperature: row.DefaultTemperature,
		DefaultTopP:        row.DefaultTopP,
	})
	if err != nil {
		return nil, "", err
	}

	l.einoCache.Add(teamModelID, einoCacheEntry{model: cm, provider: row.Provider, bornAt: time.Now()})
	return cm, row.Provider, nil
}

// loadRowAndKey is the shared read+decrypt path for LoadModel and LoadEinoModel.
// It reads the team_models row (unscoped by team — the worker has already
// resolved agent → model), rejects disabled/missing rows, and decrypts the API
// key. The plaintext key lives only in the returned value; callers hand it to a
// factory and let it go out of scope.
func (l *Loader) loadRowAndKey(ctx context.Context, teamModelID string) (ModelRow, string, error) {
	row, err := l.store.GetModelByID(ctx, teamModelID)
	if err != nil {
		if errors.Is(err, ErrModelNotFound) {
			return ModelRow{}, "", ErrModelNotFound
		}
		return ModelRow{}, "", err
	}
	if !row.Enabled {
		return ModelRow{}, "", ErrModelDisabled
	}

	apiKey, err := l.km.DecryptAPIKey(row.APIKeyEncrypted)
	if err != nil {
		return ModelRow{}, "", ErrDecryptionFailed
	}
	return row, apiKey, nil
}

// InvalidateEino drops the cached eino model for teamModelID so the next
// LoadEinoModel re-reads and rebuilds. Called alongside Invalidate by the
// PATCH/DELETE handlers (via Redis Pub/Sub invalidation on the worker).
func (l *Loader) InvalidateEino(teamModelID string) {
	l.einoCache.Remove(teamModelID)
}

// Invalidate drops the cached provider for teamModelID so the next LoadModel
// re-reads the row and rebuilds. Called by the PATCH/DELETE handlers after a
// config change.
func (l *Loader) Invalidate(teamModelID string) {
	l.cache.Remove(teamModelID)
}

// InvalidateAll clears every cached provider. Not used by v0.1 handlers but
// reserved for key-rotation / cache-warm reset paths.
func (l *Loader) InvalidateAll() {
	l.cache.Purge()
}
