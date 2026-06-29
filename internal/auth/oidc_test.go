package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/oauth2"
)

// newGitHubStub spins up an httptest server emulating GitHub's token + /user
// endpoints. The token endpoint accepts any code and returns a fake access
// token; the /user endpoint returns the configured profile when the
// Authorization header is present.
func newGitHubStub(t *testing.T, userID int64, login, name string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("token endpoint method = %s, want POST", r.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "gho_fake",
			"token_type":   "bearer",
			"scope":        "read:user,user:email",
		})
	})
	mux.HandleFunc("/user", func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Bearer ") {
			http.Error(w, "missing bearer", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":         userID,
			"login":      login,
			"name":       name,
			"email":      login + "@example.com",
			"avatar_url": "https://ava.test/" + login + ".png",
		})
	})
	return httptest.NewServer(mux)
}

// buildProvider wires a GitHubProvider against the stub by overriding the
// oauth2 endpoints and the /user endpoint via the public overrides.
func buildProvider(t *testing.T, srv *httptest.Server) *GitHubProvider {
	t.Helper()
	p := NewGitHubProvider(OIDCClientConfig{
		ClientID:     "cid",
		ClientSecret: "csec",
		RedirectURL:  "http://localhost:8080/api/auth/callback",
	})
	// Redirect oauth2 token exchange to the stub.
	p.config.Endpoint = oauth2.Endpoint{
		AuthURL:  srv.URL + "/login/oauth/authorize",
		TokenURL: srv.URL + "/login/oauth/access_token",
	}
	p.WithHTTPClient(srv.Client())
	p.WithUserEndpoint(srv.URL + "/user")
	return p
}

// Scenario: AuthCodeURL 含 state 与 client_id。
func TestGitHubProvider_AuthCodeURL(t *testing.T) {
	srv := newGitHubStub(t, 1, "u", "U")
	defer srv.Close()
	p := buildProvider(t, srv)

	url := p.AuthCodeURL("mystate")
	if !strings.Contains(url, "state=mystate") {
		t.Errorf("AuthCodeURL %q missing state", url)
	}
	if !strings.Contains(url, "client_id=cid") {
		t.Errorf("AuthCodeURL %q missing client_id", url)
	}
}

// Scenario: 完整成功流程 — exchange + fetch user → RemoteUser 字段正确。
func TestGitHubProvider_ExchangeAndFetchSuccess(t *testing.T) {
	srv := newGitHubStub(t, 4242, "octocat", "The Octocat")
	defer srv.Close()
	p := buildProvider(t, srv)

	tok, err := p.ExchangeCode(context.Background(), "any-code")
	if err != nil {
		t.Fatalf("ExchangeCode: %v", err)
	}
	if tok.AccessToken != "gho_fake" {
		t.Errorf("access_token = %q, want gho_fake", tok.AccessToken)
	}

	u, err := p.FetchUserInfo(context.Background(), tok)
	if err != nil {
		t.Fatalf("FetchUserInfo: %v", err)
	}
	if u.Subject != "4242" {
		t.Errorf("subject = %q, want 4242 (stringified)", u.Subject)
	}
	if u.Login != "octocat" {
		t.Errorf("login = %q, want octocat", u.Login)
	}
	if u.AvatarURL != "https://ava.test/octocat.png" {
		t.Errorf("avatar_url = %q", u.AvatarURL)
	}
}

// Scenario: /user 返回非 200 → ErrOAuthExchange。
func TestGitHubProvider_FetchNonOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusForbidden)
	}))
	defer srv.Close()
	p := NewGitHubProvider(OIDCClientConfig{ClientID: "cid", ClientSecret: "csec"})
	p.WithHTTPClient(srv.Client())
	p.WithUserEndpoint(srv.URL)

	_, err := p.FetchUserInfo(context.Background(), &oauth2.Token{AccessToken: "x"})
	if err == nil {
		t.Fatal("expected error for non-200 /user, got nil")
	}
	if !strings.Contains(err.Error(), "oauth_exchange_failed") && !strings.Contains(err.Error(), "returned") {
		t.Errorf("error should mention exchange failure / status, got: %v", err)
	}
}

// Scenario: /user 返回缺 id 的响应 → ErrOAuthExchange。
func TestGitHubProvider_FetchMissingID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"login":"noid"}`))
	}))
	defer srv.Close()
	p := NewGitHubProvider(OIDCClientConfig{ClientID: "cid", ClientSecret: "csec"})
	p.WithHTTPClient(srv.Client())
	p.WithUserEndpoint(srv.URL)

	_, err := p.FetchUserInfo(context.Background(), &oauth2.Token{AccessToken: "x"})
	if err == nil {
		t.Fatal("expected error for missing id, got nil")
	}
}
