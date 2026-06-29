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
		{"over max rejected", "https://" + strings.Repeat("a", AvatarMaxLen), false},
	}
	for _, c := range cases {
		err := ValidateAvatar(c.in)
		got := err == nil
		if got != c.want {
			t.Errorf("%s: ValidateAvatar(%q) valid=%v, want %v (err=%v)", c.name, c.in, got, c.want, err)
		}
	}
}
