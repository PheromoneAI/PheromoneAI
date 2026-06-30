package team

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateAvatar(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool // true = valid
	}{
		{"empty ok", "", true},
		{"http url ok", "http://cdn.example.com/a.png", true},
		{"https url ok", "https://cdn.example.com/a.png", true},
		{"ftp rejected", "ftp://example.com/a.png", false},
		{"bare path rejected", "/avatars/a.png", false},
		{"relative no scheme rejected", "cdn.example.com/a.png", false},
		// "http:///path" has a scheme but no host — must be rejected so the
		// rule matches agent.ValidateAvatar and auth.validateAvatar byte-for-byte.
		{"http no host rejected", "http:///path", false},
		{"https no host rejected", "https:///path", false},
		{"over max rejected", "https://" + strings.Repeat("a", AvatarMaxLen), false},
		{"uploads relative path ok", "/api/uploads/abc.png", true},
		{"uploads nested path ok", "/api/uploads/2026/06/abc.png", true},
		{"uploads traversal rejected", "/api/uploads/../etc/passwd", false},
		// %2e%2e is not the literal ".." substring, so it passes (decode is the
		// upload route's job, not the validator's — matches auth.validateAvatar).
		{"uploads encoded dots ok", "/api/uploads/%2e%2e/etc", true},
		{"uploads prefix only ok", "/api/uploads/", true},
	}
	for _, c := range cases {
		err := ValidateAvatar(c.in)
		got := err == nil
		if got != c.want {
			t.Errorf("%s: ValidateAvatar(%q) valid=%v, want %v (err=%v)", c.name, c.in, got, c.want, err)
		}
		if !c.want && err != nil && !errors.Is(err, ErrInvalidAvatarURL) {
			t.Errorf("%s: expected ErrInvalidAvatarURL, got %v", c.name, err)
		}
	}
}
