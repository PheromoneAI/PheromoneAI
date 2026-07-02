package handler

import (
	"errors"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// idRandomBytes is the random-suffix length for skill/mcp ids (base62 → ~8
// chars), matching the team/model id convention.
const idRandomBytes = 6

func defaultSkillIDGen() (string, error) { return crypto.RandomBase62(idRandomBytes) }
func defaultMCPIDGen() (string, error)   { return crypto.RandomBase62(idRandomBytes) }

// isUniqueViolation reports whether err is a Postgres unique-constraint
// violation (23505). Used to retry creation on an id-collision.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}
	return false
}

// encryptedHeaderFields is the case-insensitive whitelist of MCP header fields
// whose values are encrypted at write time. See plugin.EncryptedHeadersWhitelist.
var encryptedHeaderFields = strings.Split(plugin.EncryptedHeadersWhitelist, ",")

// isEncryptedHeaderField reports whether name matches a whitelist entry,
// case-insensitively.
func isEncryptedHeaderField(name string) bool {
	for _, w := range encryptedHeaderFields {
		if strings.EqualFold(name, w) {
			return true
		}
	}
	return false
}

// encryptMCPHeaders returns a copy of headers where whitelist field values are
// replaced by {"_encrypted": true, "value": "<cipher>"}. Non-whitelist fields
// pass through unchanged. A nil/empty map returns nil.
func encryptMCPHeaders(headers map[string]any, cipher *crypto.Cipher) (map[string]any, error) {
	if len(headers) == 0 {
		return nil, nil
	}
	out := make(map[string]any, len(headers))
	for k, v := range headers {
		if !isEncryptedHeaderField(k) {
			out[k] = v
			continue
		}
		s, ok := v.(string)
		if !ok {
			// Non-string sensitive header: store as-is rather than dropping.
			out[k] = v
			continue
		}
		ct, err := cipher.EncryptString(s)
		if err != nil {
			return nil, err
		}
		out[k] = map[string]any{
			plugin.EncryptedMarker: true,
			"value":                ct,
		}
	}
	return out, nil
}

// stripSensitiveHeaders removes whitelist header values from a response so the
// ciphertext (and plaintext) is never echoed back. The key is retained with a
// redacted marker so the caller knows a value exists. (Decryption of stored
// headers happens in the worker loader, not the admin handler — the admin
// never returns plaintext secrets.)
func stripSensitiveHeaders(headers map[string]any) map[string]any {
	if len(headers) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(headers))
	for k, v := range headers {
		if isEncryptedHeaderField(k) {
			out[k] = "<redacted>"
			continue
		}
		out[k] = v
	}
	return out
}

// isNotFound reports whether err is one of the plugin "not found" sentinels.
func isNotFound(err error) bool {
	return errors.Is(err, plugin.ErrSkillNotFound) || errors.Is(err, plugin.ErrMCPNotFound) || errors.Is(err, httperr.ErrNotFound)
}

// strPtrOrNil returns &s when s != "", else nil.
func strPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// sliceAnyPtr returns &v; used to set an optional []any patch field.
func sliceAnyPtr(v []any) *[]any { return &v }

// mapAnyPtr returns &v; used to set an optional map patch field.
func mapAnyPtr(v map[string]any) *map[string]any { return &v }

// formatTime renders a time.Time as RFC3339 for JSON responses (empty for zero).
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// formatPtrTime renders a *time.Time as RFC3339 (empty string for nil/zero).
func formatPtrTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return formatTime(*t)
}

// listScope resolves the hub list scope from query params + caller identity:
//   - admin with ?include_deleted=true → ScopeAll (every status, admin console)
//   - ?scope=mine → ScopeMine (caller's own uploads, every status)
//   - default → ScopePublished (published AND enabled, the hub default)
//
// owner is the caller's user_id, read only for ScopeMine.
func listScope(c *gin.Context, h *Handler) (plugin.ListScope, string) {
	if c.Query("scope") == "mine" {
		return plugin.ScopeMine, h.userID(c)
	}
	if h.isAdmin(c) && c.Query("include_deleted") == "true" {
		return plugin.ScopeAll, ""
	}
	return plugin.ScopePublished, ""
}
