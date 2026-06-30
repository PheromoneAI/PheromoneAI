package agent

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateName(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool // true = valid
	}{
		{"empty rejected", "", false},
		{"whitespace only rejected", "   ", false},
		{"plain name ok", "rewriter", true},
		{"name with spaces ok", "content rewriter", true},
		{"max length ok", strings.Repeat("a", NameMaxLen), true},
		{"over max rejected", strings.Repeat("a", NameMaxLen+1), false},
		{"control char rejected", "bad\x00name", false},
		{"newline rejected", "bad\nname", false},
		{"unicode ok", "重写器", true},
	}
	for _, c := range cases {
		err := ValidateName(c.in)
		got := err == nil
		if got != c.want {
			t.Errorf("%s: ValidateName(%q) valid=%v, want %v (err=%v)", c.name, c.in, got, c.want, err)
		}
		if !c.want && err != nil && !errors.Is(err, ErrInvalidAgentName) {
			t.Errorf("%s: expected ErrInvalidAgentName, got %v", c.name, err)
		}
	}
}

func TestValidateAvatar(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"empty ok", "", true},
		{"http url ok", "http://cdn.example.com/a.png", true},
		{"https url ok", "https://cdn.example.com/a.png", true},
		{"ftp rejected", "ftp://example.com/a.png", false},
		{"bare path rejected", "/avatars/a.png", false},
		// "http:///path" has a scheme but no host — must be rejected so the
		// rule matches team.ValidateAvatar and auth.validateAvatar byte-for-byte.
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
		// On rejection, the error must be the sentinel var (not a fresh httperr).
		if !c.want && err != nil && !errors.Is(err, ErrInvalidAvatarURL) {
			t.Errorf("%s: expected ErrInvalidAvatarURL, got %v", c.name, err)
		}
	}
}
