package plugin

import (
	"errors"
	"strings"
	"testing"

	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

func validSkillMD(name, desc, body string) []byte {
	return []byte("---\nname: " + name + "\ndescription: " + desc + "\n---\n" + body)
}

// Scenario: 合法 frontmatter → 返回 name/description/sha/size。
func TestValidateSkillMarkdown_OK(t *testing.T) {
	data := validSkillMD("writer", "writes prose", "# Writer\nYou write well.")
	name, desc, sha, size, err := ValidateSkillMarkdown(data)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "writer" || desc != "writes prose" {
		t.Fatalf("name=%q desc=%q", name, desc)
	}
	if sha == "" || len(sha) != 64 {
		t.Fatalf("sha = %q (len %d), want 64 hex chars", sha, len(sha))
	}
	if size != int64(len(data)) {
		t.Fatalf("size = %d, want %d", size, len(data))
	}
}

// Scenario: 缺 frontmatter → skill_invalid。
func TestValidateSkillMarkdown_NoFrontmatter(t *testing.T) {
	_, _, _, _, err := ValidateSkillMarkdown([]byte("# just markdown, no frontmatter"))
	if !errors.Is(err, ErrSkillInvalid) {
		t.Fatalf("err = %v, want ErrSkillInvalid", err)
	}
}

// Scenario: frontmatter 缺 name → skill_invalid，message 含 "name"。
func TestValidateSkillMarkdown_MissingName(t *testing.T) {
	data := []byte("---\ndescription: no name here\n---\nbody")
	_, _, _, _, err := ValidateSkillMarkdown(data)
	if !errors.Is(err, ErrSkillInvalid) {
		t.Fatalf("err = %v, want ErrSkillInvalid", err)
	}
	var he *httperr.Error
	if errors.As(err, &he) && !strings.Contains(he.Details["reason"].(string), "name") {
		t.Fatalf("reason should mention name, got %v", he.Details["reason"])
	}
}

// Scenario: frontmatter 缺 description → skill_invalid。
func TestValidateSkillMarkdown_MissingDescription(t *testing.T) {
	data := []byte("---\nname: nodesc\n---\nbody")
	_, _, _, _, err := ValidateSkillMarkdown(data)
	if !errors.Is(err, ErrSkillInvalid) {
		t.Fatalf("err = %v, want ErrSkillInvalid", err)
	}
}

// Scenario: frontmatter 未闭合 → skill_invalid。
func TestValidateSkillMarkdown_UnclosedFrontmatter(t *testing.T) {
	data := []byte("---\nname: x\ndescription: y\nno closing fence")
	_, _, _, _, err := ValidateSkillMarkdown(data)
	if !errors.Is(err, ErrSkillInvalid) {
		t.Fatalf("err = %v, want ErrSkillInvalid", err)
	}
}

// Scenario: > 1MB → skill_too_large。
func TestValidateSkillMarkdown_TooLarge(t *testing.T) {
	big := make([]byte, SkillMaxBytes+1)
	big[0] = 'x'
	_, _, _, _, err := ValidateSkillMarkdown(big)
	if !errors.Is(err, ErrSkillTooLarge) {
		t.Fatalf("err = %v, want ErrSkillTooLarge", err)
	}
}

// Scenario: 非 UTF-8 → skill_invalid。
func TestValidateSkillMarkdown_NonUTF8(t *testing.T) {
	bad := []byte("---\nname: x\ndescription: y\n---\n\xff\xfe bad utf8")
	_, _, _, _, err := ValidateSkillMarkdown(bad)
	if !errors.Is(err, ErrSkillInvalid) {
		t.Fatalf("err = %v, want ErrSkillInvalid", err)
	}
}

// Scenario: frontmatter 闭合后还有正文（多行）→ OK。
func TestValidateSkillMarkdown_MultilineBody(t *testing.T) {
	data := []byte("---\nname: multi\ndescription: d\n---\nline1\nline2\nline3\n")
	name, _, _, _, err := ValidateSkillMarkdown(data)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "multi" {
		t.Fatalf("name = %q", name)
	}
}
