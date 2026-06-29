package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"golang.org/x/oauth2"
)

// githubUserEndpoint is the GitHub API endpoint returning the authenticated
// user's profile. GitHub is OAuth2 (no ID token), so we fetch this with the
// access token rather than decoding an id_token.
const githubUserEndpoint = "https://api.github.com/user"

// GitHub OAuth2 authorization-server endpoints. These are well-known public
// URLs, not credentials; gosec G101 flags the "auth"/"token" substrings as a
// false positive, suppressed at the const block.
//
//nolint:gosec // G101: public OAuth2 endpoints, not hardcoded credentials
var (
	githubAuthURL  = "https://github.com/login/oauth/authorize"
	githubTokenURL = "https://github.com/login/oauth/access_token"
)

// githubUserRaw is the subset of GitHub's /user response we map into RemoteUser.
type githubUserRaw struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	AvatarURL string `json:"avatar_url"`
}

// Provider abstracts an OIDC/OAuth2 login provider so the Binder and handler
// stay provider-agnostic. GitHubProvider is the v0.1 implementation; a future
// true-OIDC provider (Google/Azure) would implement the same interface using
// go-oidc's verifier instead of the /user endpoint.
type Provider interface {
	// AuthCodeURL returns the authorization-endpoint URL the browser is sent to.
	AuthCodeURL(state string) string
	// ExchangeCode swaps an authorization code for an access token.
	ExchangeCode(ctx context.Context, code string) (*oauth2.Token, error)
	// FetchUserInfo calls the provider's user-info endpoint with the token.
	FetchUserInfo(ctx context.Context, token *oauth2.Token) (RemoteUser, error)
}

// GitHubProvider implements Provider against GitHub OAuth2. The HTTP client is
// injectable so tests can point ExchangeCode/FetchUserInfo at a stub server.
type GitHubProvider struct {
	config       *oauth2.Config
	userEndpoint string
	client       *http.Client // nil → use oauth2 + http.DefaultClient
}

// NewGitHubProvider builds a GitHubProvider from the OIDC config. scopes default
// to ["read:user","user:email"] when empty.
func NewGitHubProvider(cfg OIDCClientConfig) *GitHubProvider {
	scopes := cfg.Scopes
	if len(scopes) == 0 {
		scopes = []string{"read:user", "user:email"}
	}
	return &GitHubProvider{
		config: &oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			RedirectURL:  cfg.RedirectURL,
			Scopes:       scopes,
			Endpoint: oauth2.Endpoint{
				AuthURL:  githubAuthURL,
				TokenURL: githubTokenURL,
			},
		},
		userEndpoint: githubUserEndpoint,
	}
}

// OIDCClientConfig is the subset of config.AuthConfig.OIDC the provider needs.
// Split out so the provider does not import internal/config.
type OIDCClientConfig struct {
	ClientID     string
	ClientSecret string
	RedirectURL  string
	Scopes       []string
}

// WithHTTPClient sets the HTTP client used for token exchange and user-info
// fetch. Tests use it to direct calls at a stub server; production leaves it
// nil so oauth2 uses its default transport.
func (p *GitHubProvider) WithHTTPClient(c *http.Client) *GitHubProvider {
	p.client = c
	return p
}

// WithUserEndpoint overrides the /user endpoint (tests only).
func (p *GitHubProvider) WithUserEndpoint(url string) *GitHubProvider {
	p.userEndpoint = url
	return p
}

// AuthCodeURL returns the GitHub authorization URL carrying the CSRF state.
func (p *GitHubProvider) AuthCodeURL(state string) string {
	return p.config.AuthCodeURL(state)
}

// ExchangeCode swaps the authorization code for an access token.
func (p *GitHubProvider) ExchangeCode(ctx context.Context, code string) (*oauth2.Token, error) {
	if p.client != nil {
		ctx = context.WithValue(ctx, oauth2.HTTPClient, p.client)
	}
	tok, err := p.config.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("exchange code: %w", err)
	}
	return tok, nil
}

// errOAuthExchange marks a provider-side failure during code exchange or user
// fetch. Internal only; the handler maps it to the httperr.ErrOAuthExchange
// response.
var errOAuthExchange = errors.New("oauth_exchange_failed")

// FetchUserInfo calls GitHub's /user endpoint and maps the response. The GitHub
// user id (int64) is stringified as the subject for provider-uniform storage.
func (p *GitHubProvider) FetchUserInfo(ctx context.Context, token *oauth2.Token) (RemoteUser, error) {
	client := p.client
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.userEndpoint, nil)
	if err != nil {
		return RemoteUser{}, fmt.Errorf("build user request: %w", err)
	}
	token.SetAuthHeader(req)
	// GitHub API requires a UA and prefers Accept json.
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return RemoteUser{}, fmt.Errorf("fetch github user: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20)) // 1MB cap
	if err != nil {
		return RemoteUser{}, fmt.Errorf("read github user body: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return RemoteUser{}, fmt.Errorf("%w: github /user returned %d", errOAuthExchange, resp.StatusCode)
	}
	var raw githubUserRaw
	if err := json.Unmarshal(body, &raw); err != nil {
		return RemoteUser{}, fmt.Errorf("parse github user: %w", err)
	}
	if raw.ID == 0 {
		return RemoteUser{}, fmt.Errorf("%w: github user response missing id", errOAuthExchange)
	}
	return RemoteUser{
		Subject:   strconv.FormatInt(raw.ID, 10),
		Login:     raw.Login,
		Name:      raw.Name,
		Email:     raw.Email,
		AvatarURL: raw.AvatarURL,
	}, nil
}
