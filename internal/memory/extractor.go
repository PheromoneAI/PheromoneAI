package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// ExtractionResult is the structured JSON the LLM returns: optionally-updated
// context fields + a list of facts (new or merged into existing).
type ExtractionResult struct {
	TopOfMind    *contextField   `json:"topOfMind,omitempty"`
	WorkContext  *contextField   `json:"workContext,omitempty"`
	PersonalCtx  *contextField   `json:"personalContext,omitempty"`
	RecentMonths *contextField   `json:"recentMonths,omitempty"`
	EarlierCtx   *contextField   `json:"earlierContext,omitempty"`
	LongTermBG   *contextField   `json:"longTermBackground,omitempty"`
	Facts        []ExtractedFact `json:"facts"`
}

// contextField is one narrative context sub-type the LLM may rewrite.
type contextField struct {
	Summary      string `json:"summary"`
	ShouldUpdate bool   `json:"shouldUpdate"`
}

// ExtractedFact is one fact the LLM extracted. UpdateExisting references an
// existing memory ID (the "id_X" token from the Prompt) to merge into, or empty
// to create a new fact.
type ExtractedFact struct {
	Content        string  `json:"content"`
	Category       string  `json:"category"`
	Confidence     float64 `json:"confidence"`
	UpdateExisting string  `json:"update_existing"`
}

// ExtractorLLM is the LLM call surface the extractor needs. It is a thin
// wrapper around eino's model.BaseChatModel.Generate so a test can inject a
// scripted response without an eino runtime. The implementation lives in
// extractor_eino.go (worker-only) to keep this file free of the eino import.
type ExtractorLLM interface {
	// Extract sends the extraction Prompt and parses the JSON response. A parse
	// failure or LLM error is returned as err (the extractor skips the member).
	Extract(ctx context.Context, prompt string) (*ExtractionResult, error)
}

// ExtractorConfig tunes the extraction loop + LLM prompt sizing.
type ExtractorConfig struct {
	PollBaseSec   float64 // 30
	PollJitterSec float64 // 10
	BatchSize     int     // 5
	RecentLimit   int32   // 50 (Prompt dedup reference)
}

// DefaultExtractorConfig is the spec's tuning: 30s±10s poll, batch 5, 50 recent.
func DefaultExtractorConfig() ExtractorConfig {
	return ExtractorConfig{PollBaseSec: 30, PollJitterSec: 10, BatchSize: 5, RecentLimit: 50}
}

// Extractor is the background loop that claims queue members and extracts
// memories. Implemented by the default extractor; tests inject a fake.
type Extractor interface {
	// RunLoop blocks until ctx.Done(), polling the queue every PollBase±Jitter
	// seconds. Each tick claims up to BatchSize members and processes them
	// serially (LLM concurrency 1 — avoids provider rate limits).
	RunLoop(ctx context.Context) error
}

// defaultExtractor implements Extractor.
type defaultExtractor struct {
	queue    Queue
	store    Store
	embedder Embedder // may be nil (facts without embeddings are still UPSERTed with nil vector)
	llm      ExtractorLLM
	rdb      *redis.Client
	cfg      ExtractorConfig
	metrics  *Metrics
	logger   *slog.Logger
	rand     func() float64 // injectable for deterministic jitter
}

// NewExtractor builds the default Extractor. metrics may be nil (no-op).
func NewExtractor(queue Queue, store Store, embedder Embedder, llm ExtractorLLM, rdb *redis.Client, cfg ExtractorConfig, metrics *Metrics, logger *slog.Logger) Extractor {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.BatchSize <= 0 {
		cfg = DefaultExtractorConfig()
	}
	return &defaultExtractor{
		queue: queue, store: store, embedder: embedder, llm: llm, rdb: rdb,
		cfg: cfg, metrics: metrics, logger: logger, rand: rand.Float64,
	}
}

// RunLoop polls the queue until ctx is cancelled. The first tick fires
// immediately so a startup with a backlog drains right away.
func (e *defaultExtractor) RunLoop(ctx context.Context) error {
	// Immediate first tick, then jittered intervals.
	_ = e.processTick(ctx)
	for {
		interval := e.jitteredInterval()
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
		if err := e.processTick(ctx); err != nil && !errors.Is(err, context.Canceled) {
			e.logger.Warn("memory_extract_tick_failed", "error", err)
		}
	}
}

// jitteredInterval returns PollBase + [0, PollJitter) seconds.
func (e *defaultExtractor) jitteredInterval() time.Duration {
	sec := e.cfg.PollBaseSec + e.rand()*e.cfg.PollJitterSec
	return time.Duration(sec * float64(time.Second))
}

// processTick claims up to BatchSize members and processes each serially.
func (e *defaultExtractor) processTick(ctx context.Context) error {
	members, err := e.queue.Claim(ctx, e.cfg.BatchSize)
	if err != nil {
		return fmt.Errorf("claim: %w", err)
	}
	for _, m := range members {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		e.extractAndStore(ctx, m)
	}
	return nil
}

// extractAndStore is the per-member pipeline: load context → build prompt →
// call LLM → persist → cleanup. Split from processTick so it is unit-testable
// with a fake queue that hands back one member. Any failure logs + skips
// (never re-enqueues — the next user message re-enqueues).
func (e *defaultExtractor) extractAndStore(ctx context.Context, m QueueMember) {
	start := time.Now()
	dialogue, ok := e.loadContext(ctx, m)
	if !ok {
		e.metrics.Extract("skipped")
		return
	}

	recent, err := e.store.SelectRecentMemories(ctx, m.UID, m.AgentID, e.cfg.RecentLimit)
	if err != nil {
		e.logger.Warn("memory_extract_recent_failed", "uid", m.UID, "agent_id", m.AgentID, "error", err)
		e.metrics.Extract("failed")
		return
	}

	prompt := buildExtractionPrompt(recent, dialogue)
	result, err := e.llm.Extract(ctx, prompt)
	if err != nil {
		e.logger.Warn("memory_extract_llm_failed", "uid", m.UID, "agent_id", m.AgentID, "error", err)
		e.metrics.Extract("failed")
		return
	}
	if result == nil {
		e.metrics.Extract("skipped")
		e.cleanupContextKeys(ctx, m)
		return
	}

	if perr := e.persistExtraction(ctx, m, result); perr != nil {
		e.logger.Warn("memory_extract_persist_failed", "uid", m.UID, "agent_id", m.AgentID, "error", perr)
		e.metrics.Extract("failed")
		return
	}

	e.cleanupContextKeys(ctx, m)
	e.metrics.Extract("success")
	e.metrics.ExtractDuration(time.Since(start))
}

// loadContext SCANs memory:ctx:{uid}:{agent_id}:* keys and merges their
// dialogue JSON. Returns ok=false when no keys exist (TTL expired or Redis
// restarted) — the extractor skips the member without re-enqueuing.
func (e *defaultExtractor) loadContext(ctx context.Context, m QueueMember) ([]Message, bool) {
	pattern := "memory:ctx:" + m.UID + ":" + m.AgentID + ":*"
	var dialogue []Message
	iter := e.rdb.Scan(ctx, 0, pattern, 100).Iterator()
	for iter.Next(ctx) {
		data, err := e.rdb.Get(ctx, iter.Val()).Bytes()
		if err != nil {
			continue // key expired between SCAN and GET — skip it
		}
		var batch []Message
		if json.Unmarshal(data, &batch) == nil {
			dialogue = append(dialogue, batch...)
		}
	}
	if err := iter.Err(); err != nil {
		e.logger.Warn("memory_ctx_scan_failed", "uid", m.UID, "error", err)
	}
	if len(dialogue) == 0 {
		return nil, false
	}
	return dialogue, true
}

// cleanupContextKeys DELs the memory:ctx:* keys for this (uid, agent_id) so a
// re-extraction does not reprocess the same dialogue.
func (e *defaultExtractor) cleanupContextKeys(ctx context.Context, m QueueMember) {
	pattern := "memory:ctx:" + m.UID + ":" + m.AgentID + ":*"
	iter := e.rdb.Scan(ctx, 0, pattern, 100).Iterator()
	var keys []string
	for iter.Next(ctx) {
		keys = append(keys, iter.Val())
	}
	if len(keys) > 0 {
		_ = e.rdb.Del(ctx, keys...).Err()
	}
}

// persistExtraction writes the LLM result: context fields (UPSERT) + facts
// (UPSERT new, UPDATE confidence for merges). Fact embeddings are computed via
// the embedder when available; a nil embedder UPSERTs facts with a nil vector.
func (e *defaultExtractor) persistExtraction(ctx context.Context, m QueueMember, r *ExtractionResult) error {
	threadID := "" // source_thread_id is optional; the dialogue may span threads
	src := &threadID
	for _, cf := range e.contextFields(r) {
		if cf.field == nil || !cf.field.ShouldUpdate {
			continue
		}
		if err := e.store.UpsertContext(ctx, UpsertContextParams{
			UID: m.UID, AgentID: m.AgentID, MemoryType: cf.memType, Content: cf.field.Summary, SourceThreadID: src,
		}); err != nil {
			return fmt.Errorf("upsert context %s: %w", cf.memType, err)
		}
	}

	for _, f := range r.Facts {
		if strings.TrimSpace(f.Content) == "" {
			continue
		}
		// update_existing → bump the referenced fact's confidence, no new row.
		if id, ok := parseUpdateExisting(f.UpdateExisting); ok {
			if _, err := e.store.UpdateFactConfidence(ctx, id, f.Confidence); err != nil {
				e.logger.Warn("memory_fact_confidence_update_failed", "id", id, "error", err)
			}
			e.metrics.DedupLayer("llm")
			continue
		}
		// New fact → embed + UPSERT.
		var emb []float32
		if e.embedder != nil {
			if v, err := e.embedder.Embed(ctx, f.Content); err == nil {
				emb = v
				e.metrics.EmbeddingCall(e.embedder.Model())
			} else {
				e.logger.Warn("memory_fact_embed_failed", "error", err)
			}
		}
		cat := f.Category
		if err := e.store.UpsertFact(ctx, UpsertFactParams{
			UID: m.UID, AgentID: m.AgentID, FactCategory: strPtrOrNil(cat), Content: f.Content,
			ContentMD5: ContentMD5(f.Content), Confidence: f.Confidence, Embedding: emb, SourceThreadID: src,
		}); err != nil {
			return fmt.Errorf("upsert fact: %w", err)
		}
	}
	return nil
}

// contextFieldEntry pairs a result context field with its memory_type.
type contextFieldEntry struct {
	field   *contextField
	memType string
}

// contextFields returns the 6 context fields in a fixed order for iteration.
func (e *defaultExtractor) contextFields(r *ExtractionResult) []contextFieldEntry {
	return []contextFieldEntry{
		{r.TopOfMind, ContextTopOfMind},
		{r.WorkContext, ContextWorkContext},
		{r.PersonalCtx, ContextPersonalContext},
		{r.RecentMonths, ContextRecentMonths},
		{r.EarlierCtx, ContextEarlierContext},
		{r.LongTermBG, ContextLongTermBackground},
	}
}

// parseUpdateExisting parses the "id_X" token from the LLM into an int64 ID.
// Returns ok=false for empty/invalid tokens (treated as a new fact).
func parseUpdateExisting(token string) (int64, bool) {
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, "id_") {
		return 0, false
	}
	n, err := parseInt64(strings.TrimPrefix(token, "id_"))
	return n, err == nil
}

// strPtrOrNil returns *string for a non-empty category, nil otherwise.
func strPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// buildExtractionPrompt constructs the LLM extraction prompt: existing memories
// (dedup reference) + the recent dialogue + the strict-JSON output contract.
func buildExtractionPrompt(existing []Memory, dialogue []Message) string {
	var b strings.Builder
	b.WriteString("你是一个记忆提取器。基于用户与 Agent 的对话历史，识别需要记忆的内容。\n\n已有记忆：\n")
	if len(existing) == 0 {
		b.WriteString("(无)\n")
	}
	for _, m := range existing {
		fmt.Fprintf(&b, "[id_%d] %s: %s (confidence=%.2f)\n", m.ID, m.MemoryType, m.Content, m.Confidence)
	}
	b.WriteString("\n最近对话：\n")
	for _, msg := range dialogue {
		fmt.Fprintf(&b, "%s: %s\n", msg.Role, msg.Content)
	}
	b.WriteString(`
请返回严格 JSON：
{
  "topOfMind": {"summary": "...", "shouldUpdate": true},
  "workContext": {"summary": "...", "shouldUpdate": false},
  "personalContext": {"summary": "...", "shouldUpdate": false},
  "recentMonths": {"summary": "...", "shouldUpdate": false},
  "earlierContext": {"summary": "...", "shouldUpdate": false},
  "longTermBackground": {"summary": "...", "shouldUpdate": false},
  "facts": [
    {"content":"...", "category":"preference|knowledge|context|behavior|goal", "confidence":0.0-1.0, "update_existing":"id_X" or null}
  ]
}
仅返回 JSON，不要其他文字。`)
	return b.String()
}

// parseInt64 is a thin wrapper kept here so the eino-free extractor file does
// not need strconv for one call (strconv is imported where needed below).
func parseInt64(s string) (int64, error) {
	var n int64
	_, err := fmt.Sscanf(s, "%d", &n)
	return n, err
}
