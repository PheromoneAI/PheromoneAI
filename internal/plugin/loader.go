package plugin

import (
	"context"
	"log/slog"
	"sync"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"
	"golang.org/x/sync/errgroup"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/storage"
)

// Loader cache sizing (design §LoadCapabilities 缓存粒度).
const (
	capCacheSize = 1024
	capCacheTTL  = 60 * time.Second
	// skillFetchConcurrency caps parallel ObjectStore.Get calls during a single
	// LoadCapabilities so a many-skilled Agent cannot overwhelm the object store.
	skillFetchConcurrency = 8
)

// capCacheEntry holds a loaded AgentCapabilities plus its born-at timestamp for
// TTL checks. hashicorp/golang-lru has no native TTL, so the loader checks
// bornAt on read and rebuilds when the entry is older than capCacheTTL.
type capCacheEntry struct {
	caps   *AgentCapabilities
	bornAt time.Time
}

// Loader resolves an agent's full capability set (tool groups + skills with
// content + MCP servers with decrypted headers) and caches it by agent_id. The
// worker's eino runner (add-worker-with-eino) calls LoadCapabilities per run;
// v0.1 ships the loader so the registry/decrypt/cache path is testable now.
type Loader struct {
	store  Store
	os     storage.ObjectStore
	cipher *crypto.Cipher
	cache  *lru.Cache[string, capCacheEntry]
	logger *slog.Logger
}

// NewLoader builds a Loader over the given store, object store, and cipher. The
// LRU is created with capCacheSize; a size error is impossible at this constant.
func NewLoader(store Store, os storage.ObjectStore, cipher *crypto.Cipher) *Loader {
	c, _ := lru.New[string, capCacheEntry](capCacheSize)
	return &Loader{store: store, os: os, cipher: cipher, cache: c, logger: slog.Default()}
}

// SetLogger overrides the default logger (tests inject a buffered one).
func (l *Loader) SetLogger(logger *slog.Logger) {
	if logger != nil {
		l.logger = logger
	}
}

// LoadCapabilities resolves agentID into a cached *AgentCapabilities. On a cache
// hit (within TTL) it skips the DB read, ObjectStore fetch, and decryption. The
// flow mirrors the spec §"Worker 加载 Agent 能力":
//  1. Read tool_groups (three-state: NULL→all, []→none, [...]→subset).
//  2. Load enabled skills via agent_skills join.
//  3. Load enabled MCP servers via agent_mcp_servers join (+ override_config).
//  4. Merge override_config into base env/headers (override wins).
//  5. Fetch SKILL.md content in parallel (one failure skips just that skill).
//  6. Decrypt sensitive MCP header fields.
func (l *Loader) LoadCapabilities(ctx context.Context, agentID string) (*AgentCapabilities, error) {
	if e, ok := l.cache.Get(agentID); ok {
		if time.Since(e.bornAt) < capCacheTTL {
			return e.caps, nil
		}
		l.cache.Remove(agentID)
	}

	groups, set, err := l.store.GetAgentToolGroups(ctx, agentID)
	if err != nil {
		return nil, err
	}
	toolGroups := resolveToolGroups(groups, set, l.logger)

	skillRows, err := l.store.ListEnabledSkillsForAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	skills, err := l.loadSkillBundles(ctx, skillRows)
	if err != nil {
		return nil, err
	}

	mcpRows, err := l.store.ListEnabledMCPServersForAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	mcpCfgs := l.buildMCPCfgs(mcpRows)

	caps := &AgentCapabilities{
		ToolGroups: toolGroups,
		Skills:     skills,
		MCPServers: mcpCfgs,
		LoadedAt:   time.Now(),
	}
	l.cache.Add(agentID, capCacheEntry{caps: caps, bornAt: time.Now()})
	return caps, nil
}

// resolveToolGroups implements the three-state semantics:
//   - !set (NULL) → all registered groups
//   - set && len==0 → none
//   - set && len>0 → the named subset; an unknown name is skipped + WARN
func resolveToolGroups(names []string, set bool, logger *slog.Logger) []ToolGroup {
	if !set {
		return ListGroups()
	}
	if len(names) == 0 {
		return []ToolGroup{}
	}
	registered := make(map[string]ToolGroup, len(names))
	for _, g := range ListGroups() {
		registered[g.Name] = g
	}
	out := make([]ToolGroup, 0, len(names))
	for _, n := range names {
		g, ok := registered[n]
		if !ok {
			logger.Warn("tool group not registered; skipping", "tool_group", n)
			continue
		}
		out = append(out, g)
	}
	return out
}

// loadSkillBundles fetches SKILL.md content for each skill in parallel. A failed
// fetch skips just that skill (WARN); the others are unaffected.
func (l *Loader) loadSkillBundles(ctx context.Context, rows []SkillRow) ([]SkillBundle, error) {
	if len(rows) == 0 {
		return []SkillBundle{}, nil
	}
	bundles := make([]SkillBundle, len(rows))
	var mu sync.Mutex
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(skillFetchConcurrency)
	for i, r := range rows {
		i, r := i, r
		g.Go(func() error {
			content, err := l.os.Get(gctx, r.StorageURL)
			if err != nil {
				l.logger.Warn("skill content fetch failed; skipping skill", "skill_id", r.SkillID, "error", err)
				return nil
			}
			mu.Lock()
			bundles[i] = SkillBundle{SkillRow: r, Content: string(content)}
			mu.Unlock()
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	// Compact out the skipped (zero-value) entries.
	out := make([]SkillBundle, 0, len(bundles))
	for _, b := range bundles {
		if b.SkillID != "" {
			out = append(out, b)
		}
	}
	return out, nil
}

// buildMCPCfgs merges override_config into base env/headers and decrypts
// sensitive header fields.
func (l *Loader) buildMCPCfgs(rows []MCPServerRow) []MCPServerCfg {
	if len(rows) == 0 {
		return []MCPServerCfg{}
	}
	out := make([]MCPServerCfg, 0, len(rows))
	for _, r := range rows {
		cfg := MCPServerCfg{MCPServerRow: r, OverrideConfig: r.OverrideConfig}
		// Merge override into base env/headers (override wins on key collision).
		if len(r.OverrideConfig) > 0 {
			cfg.Env = mergeMaps(r.Env, overrideMap(r.OverrideConfig, "env"))
			cfg.Headers = mergeMaps(r.Headers, overrideMap(r.OverrideConfig, "headers"))
		}
		// Decrypt sensitive header fields in place.
		cfg.Headers = decryptHeaders(cfg.Headers, l.cipher, l.logger)
		out = append(out, cfg)
	}
	return out
}

// overrideMap extracts a sub-map from an override_config under key, if present.
func overrideMap(override map[string]any, key string) map[string]any {
	v, ok := override[key]
	if !ok {
		return nil
	}
	m, _ := v.(map[string]any)
	return m
}

// mergeMaps returns base with over layered on top (over wins). A nil base is
// treated as empty.
func mergeMaps(base, over map[string]any) map[string]any {
	if len(base) == 0 && len(over) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(base)+len(over))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		out[k] = v
	}
	return out
}

// decryptHeaders decrypts {"_encrypted":true,"value":"..."} entries. Malformed
// or undecryptable entries are left as-is with a WARN.
func decryptHeaders(headers map[string]any, cipher *crypto.Cipher, logger *slog.Logger) map[string]any {
	if len(headers) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(headers))
	for k, v := range headers {
		m, ok := v.(map[string]any)
		if !ok {
			out[k] = v
			continue
		}
		if marked, _ := m[EncryptedMarker].(bool); !marked {
			out[k] = v
			continue
		}
		ct, _ := m["value"].(string)
		plain, err := cipher.DecryptString(ct)
		if err != nil {
			logger.Warn("mcp header decrypt failed; leaving ciphertext", "header", k, "error", err)
			out[k] = v
			continue
		}
		out[k] = plain
	}
	return out
}

// Invalidate drops the cached capabilities for agentID so the next
// LoadCapabilities re-reads and rebuilds. Called by the PATCH/PUT handlers
// (via the admin handler's invalidate) and the Redis Pub/Sub subscriber.
func (l *Loader) Invalidate(agentID string) {
	l.cache.Remove(agentID)
}

// InvalidateAll clears every cached capability. Reserved for key-rotation /
// cache-warm reset paths.
func (l *Loader) InvalidateAll() {
	l.cache.Purge()
}
