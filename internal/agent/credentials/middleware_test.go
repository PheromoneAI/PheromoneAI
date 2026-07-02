package credentials

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

const (
	testAgentID = "agent-test-1"
	testToken   = "agt-test-bearer-token"
	testAK      = "AK-0011223344556677"
	testSK      = "test-secret-key-for-hmac"
)

// newTestAuthenticator builds an Authenticator with a fake store + in-memory
// cipher + no redis (nonce check skipped). The caller defers Close.
func newTestAuthenticator(t *testing.T, store *fakeStore) *Authenticator {
	t.Helper()
	c := fakeCipher(t)
	a := NewAuthenticator(store, nil, c)
	t.Cleanup(a.Close)
	return a
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// seedPublishedBearer inserts a published agent + an active bearer into the fake store.
func seedPublishedBearer(s *fakeStore, cipher *crypto.Cipher) {
	s.seedStatus(testAgentID, StatusPublished, false)
	s.seedBearer(BearerRow{
		ID:          "tok-b1",
		AgentID:     testAgentID,
		TokenPrefix: "agt-test",
		Scopes:      []string{ScopeRunsCreate, ScopeRunsRead},
	}, sha256Hex(testToken))
}

func seedPublishedAKSK(t *testing.T, s *fakeStore, cipher *crypto.Cipher) {
	t.Helper()
	enc, err := EncryptSK(cipher, testSK)
	if err != nil {
		t.Fatalf("EncryptSK: %v", err)
	}
	s.seedStatus(testAgentID, StatusPublished, false)
	s.seedAKSK(AKSKRow{
		ID:                 "tok-a1",
		AgentID:            testAgentID,
		AccessKey:          testAK,
		SecretKeyEncrypted: enc,
	})
}

func runAuth(t *testing.T, a *Authenticator, method, path string, headers map[string]string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("trace_id", "t1"); c.Next() })
	g := r.Group("/api/v1/agents/:id", a.AuthMiddleware())
	g.POST("/runs/wait", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })

	var req *http.Request
	if body != nil {
		req = httptest.NewRequestWithContext(context.Background(), method, path, bytes.NewReader(body))
	} else {
		req = httptest.NewRequestWithContext(context.Background(), method, path, nil)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestAuthMiddleware_BearerPasses(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	seedPublishedBearer(store, nil)
	a := newTestAuthenticator(t, store)

	w := runAuth(t, a, http.MethodPost, "/api/v1/agents/"+testAgentID+"/runs/wait",
		map[string]string{"Authorization": "Bearer " + testToken}, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
}

func TestAuthMiddleware_BearerRevoked(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	seedPublishedBearer(store, nil)
	store.revoked["tok-b1"] = true
	a := newTestAuthenticator(t, store)

	w := runAuth(t, a, http.MethodPost, "/api/v1/agents/"+testAgentID+"/runs/wait",
		map[string]string{"Authorization": "Bearer " + testToken}, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
}

func TestAuthMiddleware_BearerAgentMismatch(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	seedPublishedBearer(store, nil)
	a := newTestAuthenticator(t, store)

	// URL :id is a different agent than the token's agent_id.
	w := runAuth(t, a, http.MethodPost, "/api/v1/agents/agent-other/runs/wait",
		map[string]string{"Authorization": "Bearer " + testToken}, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (agent_mismatch)", w.Code)
	}
}

func TestAuthMiddleware_AgentDisabled(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	// Agent is draft, not published.
	store.seedStatus(testAgentID, "draft", false)
	store.seedBearer(BearerRow{ID: "tok-b1", AgentID: testAgentID}, sha256Hex(testToken))
	a := newTestAuthenticator(t, store)

	w := runAuth(t, a, http.MethodPost, "/api/v1/agents/"+testAgentID+"/runs/wait",
		map[string]string{"Authorization": "Bearer " + testToken}, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (agent_disabled)", w.Code)
	}
}

func TestAuthMiddleware_HMACPasses(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	c := fakeCipher(t)
	seedPublishedAKSK(t, store, c)
	a := newTestAuthenticator(t, store)

	body := []byte(`{"input":"hi"}`)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := "n-1"
	sig := SignHMAC(testSK, body, ts, nonce)

	w := runAuth(t, a, http.MethodPost, "/api/v1/agents/"+testAgentID+"/runs/wait",
		map[string]string{
			"X-Agent-Id":  testAK,
			"X-Timestamp": ts,
			"X-Nonce":     nonce,
			"X-Signature": sig,
		}, body)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
}

func TestAuthMiddleware_HMACTimestampDrift(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	c := fakeCipher(t)
	seedPublishedAKSK(t, store, c)
	a := newTestAuthenticator(t, store)

	body := []byte(`{"input":"hi"}`)
	// 10 minutes ago — outside the ±5min skew.
	ts := strconv.FormatInt(time.Now().Add(-10*time.Minute).Unix(), 10)
	nonce := "n-drift"
	sig := SignHMAC(testSK, body, ts, nonce)

	w := runAuth(t, a, http.MethodPost, "/api/v1/agents/"+testAgentID+"/runs/wait",
		map[string]string{
			"X-Agent-Id":  testAK,
			"X-Timestamp": ts,
			"X-Nonce":     nonce,
			"X-Signature": sig,
		}, body)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (timestamp_drift)", w.Code)
	}
}

func TestAuthMiddleware_HMACSignatureInvalid(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	c := fakeCipher(t)
	seedPublishedAKSK(t, store, c)
	a := newTestAuthenticator(t, store)

	body := []byte(`{"input":"hi"}`)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := "n-bad"
	// Sign with the wrong SK.
	sig := SignHMAC("wrong-sk", body, ts, nonce)

	w := runAuth(t, a, http.MethodPost, "/api/v1/agents/"+testAgentID+"/runs/wait",
		map[string]string{
			"X-Agent-Id":  testAK,
			"X-Timestamp": ts,
			"X-Nonce":     nonce,
			"X-Signature": sig,
		}, body)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (signature_invalid)", w.Code)
	}
}

func TestAuthMiddleware_NoCredentials(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	a := newTestAuthenticator(t, store)

	w := runAuth(t, a, http.MethodPost, "/api/v1/agents/"+testAgentID+"/runs/wait", nil, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (unauthorized)", w.Code)
	}
}

func TestAuthMiddleware_DualCredentialIgnoresHMAC(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	c := fakeCipher(t)
	seedPublishedBearer(store, nil)
	seedPublishedAKSK(t, store, c)
	a := newTestAuthenticator(t, store)

	// Both a valid Bearer AND HMAC headers present. Bearer wins; HMAC headers
	// are ignored (no nonce consumed — though rdb is nil here anyway).
	w := runAuth(t, a, http.MethodPost, "/api/v1/agents/"+testAgentID+"/runs/wait",
		map[string]string{
			"Authorization": "Bearer " + testToken,
			"X-Agent-Id":    testAK,
			"X-Timestamp":   "0",
			"X-Nonce":       "x",
			"X-Signature":   "x",
		}, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (bearer preferred)", w.Code)
	}
}

func TestVerifyBearerEmptyToken(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	a := newTestAuthenticator(t, store)
	if _, _, _, err := a.VerifyBearer(context.Background(), ""); err == nil {
		t.Fatal("VerifyBearer(empty) must fail")
	}
}
