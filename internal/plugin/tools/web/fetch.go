package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// fetch_url errors. These are tool-invocation errors (returned to the Agent),
// not HTTP handler errors, so they use plain sentinels rather than httperr.
var (
	// ErrFetchURLBlocked is returned when the target host resolves to a
	// disallowed address (private/loopback/link-local/metadata/ULA).
	ErrFetchURLBlocked = errors.New("fetch_url_blocked: target_not_allowed")
	// ErrFetchURLInvalid is returned for a malformed URL or non-http(s) scheme.
	ErrFetchURLInvalid = errors.New("fetch_url_blocked: invalid_url")
)

const (
	defaultMaxLength = 8192
	fetchTimeout     = 15 * time.Second
)

type fetchTool struct {
	cfg Config
}

func (t *fetchTool) Name() string { return "fetch_url" }
func (t *fetchTool) Description() string {
	return "Fetch a URL's text. Args: url (string), max_length (int, default 8192)."
}

// Invoke runs fetch_url. The body is truncated to max_length runes and the
// result carries a truncated flag. SSRF protection runs at dial time (custom
// Transport.DialContext) so DNS-rebinding — a public IP passing a pre-check
// then a private IP on the real dial — is caught.
func (t *fetchTool) Invoke(ctx context.Context, args map[string]any) (any, error) {
	rawURL, _ := args["url"].(string)
	maxLen := defaultMaxLength
	if v, ok := args["max_length"]; ok {
		if n, ok := toInt(v); ok && n > 0 {
			maxLen = n
		}
	}

	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, ErrFetchURLInvalid
	}

	client := &http.Client{
		Timeout: fetchTimeout,
		Transport: &http.Transport{
			DialContext:           safeDialContext,
			ResponseHeaderTimeout: fetchTimeout,
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, ErrFetchURLInvalid
	}
	req.Header.Set("User-Agent", "pheromoneai-fetch/1.0")
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, ErrFetchURLBlocked) {
			return nil, ErrFetchURLBlocked
		}
		return nil, fmt.Errorf("fetch_url: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxLen)+1))
	if err != nil {
		return nil, fmt.Errorf("fetch_url read: %w", err)
	}
	truncated := len(body) > maxLen
	if truncated {
		body = body[:maxLen]
	}
	return map[string]any{
		"url":       rawURL,
		"status":    resp.StatusCode,
		"text":      string(body),
		"truncated": truncated,
	}, nil
}

// safeDialContext is the SSRF guard. It dials the resolved IP directly (not the
// hostname) so the address actually connected to is the one validated —
// defeating DNS rebinding where a hostname resolves to a public IP for a
// pre-check and a private IP on the real dial.
func safeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if !isAllowedIP(ip.IP) {
			return nil, ErrFetchURLBlocked
		}
	}
	// Dial the first resolved IP directly. If multiple IPs resolved, all passed
	// the check above, so any is safe.
	if len(ips) == 0 {
		return nil, ErrFetchURLBlocked
	}
	dialer := &net.Dialer{Timeout: fetchTimeout}
	return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
}

// isAllowedIP rejects private/loopback/link-local/metadata/ULA/unspecified
// addresses. It uses net.IP's native predicates (which handle 4-in-6 correctly)
// rather than netip.AddrFromSlice (which can misclassify a 16-byte 4-in-6
// net.IP). The cloud metadata endpoint 169.254.169.254 is link-local and caught
// by IsLinkLocalUnicast, but we keep the explicit check for clarity.
func isAllowedIP(ip net.IP) bool {
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}
	switch {
	case ip.IsLoopback(),
		ip.IsPrivate(),
		ip.IsLinkLocalUnicast(),
		ip.IsLinkLocalMulticast(),
		ip.IsInterfaceLocalMulticast(),
		ip.IsUnspecified():
		return false
	}
	// IPv6 ULA fc00::/7 (IsPrivate already covers it on Go 1.18+, but be explicit).
	if v6 := ip.To16(); v6 != nil && ip.To4() == nil {
		if v6[0]&0xfe == 0xfc {
			return false
		}
	}
	// Cloud metadata endpoint (AWS/GCE) — belt-and-suspenders.
	if ip.Equal(net.IPv4(169, 254, 169, 254)) {
		return false
	}
	return true
}
