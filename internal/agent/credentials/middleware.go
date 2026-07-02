package credentials

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// Context keys set by AuthMiddleware so downstream handlers can read the
// authenticated agent + scopes without re-verifying.
const (
	CtxAgentID    = "auth_agent_id"
	CtxScopes     = "auth_scopes"
	CtxAuthMethod = "auth_method" // "bearer" | "hmac"
	// CtxAPITokenID is the bearer token id (agent_api_tokens row) set on a Bearer
	// hit. Empty for HMAC (no per-token id). The rate-limit QuotaMiddleware reads
	// it to do per-token quota isolation (design §103: caller = "token:<id>").
	CtxAPITokenID = "auth_api_token_id" //nolint:gosec // G101: ctx key name, not a credential
)

// nonceTTL is the replay-protection window for HMAC nonces (spec: 5 分钟).
const nonceTTL = 5 * time.Minute

// lastUsedFlushInterval is the async last_used_at batch cadence (spec/design:
// 5s). A longer interval reduces write amplification on hot agents at the cost
// of a more stale last_used_at (acceptable — it is not on the request path).
const lastUsedFlushInterval = 5 * time.Second

// lastUsedShutdownTimeout bounds the graceful-shutdown flush of pending
// last_used_at updates (spec: 最多等 2 秒).
const lastUsedShutdownTimeout = 2 * time.Second

// Authenticator verifies external Bearer / HMAC credentials for the gateway's
// /api/v1/* routes. Bearer is preferred (cheaper: one indexed lookup); HMAC is
// the fallback when no Authorization header is present. On a Bearer hit the
// last_used_at is bumped asynchronously (batched every 5s) so the hot path is
// never blocked on a write.
type Authenticator struct {
	store  Store
	rdb    *redis.Client
	cipher *crypto.Cipher
	now    func() time.Time // injectable for tests

	flusher *lastUsedFlusher
}

// NewAuthenticator builds an Authenticator. rdb is the raw go-redis client (for
// nonce SET NX); cipher decrypts the SK on the HMAC path. Call Close on
// shutdown to flush pending last_used_at updates.
func NewAuthenticator(store Store, rdb *redis.Client, cipher *crypto.Cipher) *Authenticator {
	a := &Authenticator{store: store, rdb: rdb, cipher: cipher, now: time.Now}
	a.flusher = newLastUsedFlusher(store, lastUsedFlushInterval, a.now)
	go a.flusher.run()
	return a
}

// Close flushes pending last_used_at updates and stops the background goroutine.
// Safe to call once, on shutdown.
func (a *Authenticator) Close() {
	if a.flusher != nil {
		a.flusher.stop()
	}
}

// VerifyBearer hashes the token and looks up an active bearer row. Returns the
// agent_id + scopes on success. The caller (AuthMiddleware) records the hit for
// async last_used_at.
func (a *Authenticator) VerifyBearer(ctx context.Context, token string) (agentID string, scopes []string, tokenID string, err error) {
	if token == "" {
		return "", nil, "", ErrUnauthorized
	}
	sum := sha256.Sum256([]byte(token))
	row, err := a.store.GetBearerByHash(ctx, hex.EncodeToString(sum[:]))
	if err != nil {
		return "", nil, "", ErrUnauthorized
	}
	return row.AgentID, row.Scopes, row.ID, nil
}

// VerifyHMAC validates an AK/SK-signed request: looks up the aksk row by
// access key, decrypts the SK, verifies the signature (timestamp skew + HMAC
// match via crypto.VerifyRequest), and records the nonce in Redis (SET NX) for
// replay protection. Returns the agent_id on success.
func (a *Authenticator) VerifyHMAC(ctx context.Context, accessKey, timestamp, nonce, signature string, body []byte) (string, error) {
	if accessKey == "" || timestamp == "" || nonce == "" || signature == "" {
		return "", ErrUnauthorized
	}
	row, err := a.store.GetAKSKByAccessKey(ctx, accessKey)
	if err != nil {
		return "", ErrUnauthorized
	}
	sk, err := DecryptSK(a.cipher, row.SecretKeyEncrypted)
	if err != nil {
		return "", ErrUnauthorized
	}
	// crypto.VerifyRequest checks the ±5min timestamp skew AND the HMAC in
	// constant time. Distinguish the failure codes for the caller (timestamp
	// drift vs signature), though the wire response is the same 401 to avoid
	// leaking the specific reason.
	if err := verifyHMAC(sk, body, timestamp, nonce, signature); err != nil {
		if isTimestampDrift(err) {
			return "", ErrTimestampDrift
		}
		return "", ErrSignatureInvalid
	}
	// Nonce replay protection: SET NX EX. A redis.Nil result means the nonce
	// was already seen within the window → reject. This happens AFTER signature
	// verification so a forged request cannot pollute the nonce store.
	if a.rdb != nil {
		key := nonceKey(row.AgentID, nonce)
		_, err := a.rdb.SetArgs(ctx, key, "1", redis.SetArgs{Mode: "NX", TTL: nonceTTL}).Result()
		if err != nil {
			if errors.Is(err, redis.Nil) {
				return "", ErrNonceReused
			}
			return "", ErrUnauthorized
		}
	}
	return row.AgentID, nil
}

// AuthMiddleware returns the gin middleware that verifies external credentials
// on /api/v1/agents/:id/... routes. Bearer is preferred; HMAC is the fallback.
// After authentication it checks the URL :id matches the credential's agent_id
// (agent_mismatch) and the agent is published (agent_disabled). On a Bearer hit
// it records the token for async last_used_at.
func (a *Authenticator) AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		auth, err := a.authenticate(c)
		if err != nil {
			a.reject(c, err)
			return
		}
		// agent_mismatch: URL :id (if present) must match the credential's agent_id.
		if pathID := c.Param("id"); pathID != "" && pathID != auth.agentID {
			a.reject(c, ErrAgentMismatch)
			return
		}
		// agent_disabled: agent must be published + not soft-deleted.
		status, deleted, err := a.store.GetAgentStatus(c.Request.Context(), auth.agentID)
		if err != nil || deleted || status != StatusPublished {
			a.reject(c, ErrAgentDisabled)
			return
		}
		c.Set(CtxAgentID, auth.agentID)
		c.Set(CtxScopes, auth.scopes)
		c.Set(CtxAuthMethod, auth.method)
		c.Set(CtxAPITokenID, auth.tokenID) // bearer token id; "" for HMAC
		// async last_used_at (bearer only; aksk has no per-request last_used).
		if auth.method == "bearer" && auth.tokenID != "" {
			a.flusher.record(auth.tokenID)
		}
		c.Next()
	}
}

// authResult holds the outcome of a successful authentication.
type authResult struct {
	agentID string
	scopes  []string
	method  string
	tokenID string
}

// authenticate tries Bearer first, then HMAC (fallback). Returns the resolved
// agent on success, or the specific error to render on failure. Dual-credential
// requests ignore HMAC (Bearer wins). An empty Authorization + no HMAC headers
// yields ErrUnauthorized (spec: 双重凭证忽略 HMAC / 都不通过 → 401).
func (a *Authenticator) authenticate(c *gin.Context) (authResult, error) {
	if bearer := extractBearer(c); bearer != "" {
		aid, sc, tid, err := a.VerifyBearer(c.Request.Context(), bearer)
		if err == nil {
			return authResult{agentID: aid, scopes: sc, method: "bearer", tokenID: tid}, nil
		}
		// Bearer present but invalid → fall through to HMAC only if HMAC headers
		// are also present; otherwise it is a bare bearer failure.
	}
	if hasHMACHeaders(c) {
		body := readBody(c)
		aid, err := a.VerifyHMAC(c.Request.Context(),
			c.GetHeader("X-Agent-Id"), c.GetHeader("X-Timestamp"),
			c.GetHeader("X-Nonce"), c.GetHeader("X-Signature"), body)
		if err != nil {
			return authResult{}, err
		}
		return authResult{agentID: aid, method: "hmac"}, nil
	}
	return authResult{}, ErrUnauthorized
}

// hasHMACHeaders reports whether any of the four HMAC headers are present.
func hasHMACHeaders(c *gin.Context) bool {
	return c.GetHeader("X-Agent-Id") != "" ||
		c.GetHeader("X-Timestamp") != "" ||
		c.GetHeader("X-Nonce") != "" ||
		c.GetHeader("X-Signature") != ""
}

// reject renders a 401/403 with the unified error shape and aborts.
func (a *Authenticator) reject(c *gin.Context, err error) {
	he := ErrUnauthorized
	var target *httperr.Error
	if errors.As(err, &target) {
		he = target
	}
	c.AbortWithStatusJSON(he.Status, gin.H{
		"error":    he.Code,
		"message":  he.Message,
		"trace_id": c.GetString("trace_id"),
	})
}

// extractBearer pulls the token out of "Authorization: Bearer <token>".
func extractBearer(c *gin.Context) string {
	v := c.GetHeader("Authorization")
	const prefix = "Bearer "
	if len(v) <= len(prefix) || v[:len(prefix)] != prefix {
		return ""
	}
	return v[len(prefix):]
}

// readBody returns the request body bytes and restores the stream so downstream
// handlers can re-read it. HMAC signs the raw body, so the verifier must see the
// exact bytes the client sent.
func readBody(c *gin.Context) []byte {
	if c.Request.Body == nil {
		return nil
	}
	buf, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return nil
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(buf))
	return buf
}

// nonceKey is the Redis key for an agent's HMAC nonce (replay protection).
// Bucketed by agent_id so nonces from different agents never collide and
// expiry cleanup is per-agent.
func nonceKey(agentID, nonce string) string {
	return "nonce:" + agentID + ":" + nonce
}

// isTimestampDrift reports whether the crypto verify error is a timestamp-skew
// failure (vs a signature mismatch), so the middleware can return the precise
// error code while keeping the wire message generic.
func isTimestampDrift(err error) bool {
	return err != nil && errors.Is(err, crypto.ErrHMACVerify) && containsAny(err.Error(), "timestamp", "skew")
}

// containsAny reports whether s contains any of subs (cheap substring check).
func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// --- async last_used_at flusher -----------------------------------------

// lastUsedFlusher batches bearer-token last_used_at updates: tokens touched
// within the flush interval are deduped (sync.Map) and bulk-updated every 5s,
// so a hot agent does not trigger a write per request (spec: last_used_at 异步
// 更新).
type lastUsedFlusher struct {
	store    Store
	interval time.Duration
	now      func() time.Time
	mu       sync.Mutex
	pending  map[string]struct{}
	stopCh   chan struct{}
	doneCh   chan struct{}
}

func newLastUsedFlusher(store Store, interval time.Duration, now func() time.Time) *lastUsedFlusher {
	return &lastUsedFlusher{
		store:    store,
		interval: interval,
		now:      now,
		pending:  make(map[string]struct{}),
		stopCh:   make(chan struct{}),
		doneCh:   make(chan struct{}),
	}
}

// record marks a token id as touched; deduped within the flush window.
func (f *lastUsedFlusher) record(tokenID string) {
	f.mu.Lock()
	f.pending[tokenID] = struct{}{}
	f.mu.Unlock()
}

// run ticks on the interval and flushes pending ids. Returns when stop() is
// called (after a final flush).
func (f *lastUsedFlusher) run() {
	defer close(f.doneCh)
	ticker := time.NewTicker(f.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			f.flush(context.Background())
		case <-f.stopCh:
			f.flush(context.Background())
			return
		}
	}
}

// stop signals the run goroutine to do a final flush and exit. It waits up to
// lastUsedShutdownTimeout for the flush to complete.
func (f *lastUsedFlusher) stop() {
	select {
	case <-f.stopCh:
		// already stopped
	default:
		close(f.stopCh)
	}
	select {
	case <-f.doneCh:
	case <-time.After(lastUsedShutdownTimeout):
	}
}

// flush drains the pending set and bulk-updates last_used_at for those ids.
func (f *lastUsedFlusher) flush(ctx context.Context) {
	f.mu.Lock()
	if len(f.pending) == 0 {
		f.mu.Unlock()
		return
	}
	ids := make([]string, 0, len(f.pending))
	for id := range f.pending {
		ids = append(ids, id)
	}
	f.pending = make(map[string]struct{})
	f.mu.Unlock()
	// A flush failure is non-fatal: last_used_at is best-effort. The ids are
	// dropped (they will be re-recorded on the next request that uses them).
	_ = f.store.BatchUpdateLastUsedAt(ctx, ids)
}

// StatusPublished mirrors agent.StatusPublished without importing the agent
// package (credentials stays decoupled). The Authenticator's agent_disabled
// check requires status == "published".
const StatusPublished = "published"
