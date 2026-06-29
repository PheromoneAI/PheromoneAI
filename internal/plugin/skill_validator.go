package plugin

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// skillFrontmatter is the parsed YAML header of a SKILL.md. Only name +
// description are required; other fields are ignored by v0.1 validation.
type skillFrontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

// frontmatterDelim is the YAML frontmatter fence.
const frontmatterDelim = "---"

// ValidateSkillMarkdown validates a SKILL.md blob and returns its parsed
// frontmatter name/description, the SHA-256 of the blob, and its size. It
// enforces:
//   - UTF-8 validity (else skill_invalid)
//   - size <= SkillMaxBytes (else skill_too_large)
//   - a leading YAML frontmatter block delimited by "---" lines containing
//     non-empty name + description (else skill_invalid)
//
// It does NOT validate markdown syntax or tool references (spec: out of scope).
func ValidateSkillMarkdown(data []byte) (name, description, sha256hex string, size int64, err error) {
	size = int64(len(data))
	if size > SkillMaxBytes {
		return "", "", "", 0, ErrSkillTooLarge
	}
	if !utf8.Valid(data) {
		return "", "", "", 0, ErrSkillInvalid.WithDetail("reason", "not valid utf-8")
	}
	sha256hex = sha256Hex(data)

	fm, perr := parseFrontmatter(data)
	if perr != nil {
		return "", "", "", 0, perr
	}
	if fm.Name == "" {
		return "", "", "", 0, ErrSkillInvalid.WithDetail("reason", "frontmatter missing name")
	}
	if fm.Description == "" {
		return "", "", "", 0, ErrSkillInvalid.WithDetail("reason", "frontmatter missing description")
	}
	return fm.Name, fm.Description, sha256hex, size, nil
}

// parseFrontmatter extracts the leading "---\n...\n---" YAML block. Returns an
// httperr *Error (skill_invalid) on malformed structure so the handler can pass
// it straight to httperr.Respond.
func parseFrontmatter(data []byte) (*skillFrontmatter, error) {
	// The frontmatter must start at the first byte with the delimiter line.
	if !bytes.HasPrefix(data, []byte(frontmatterDelim+"\n")) &&
		!bytes.HasPrefix(data, []byte(frontmatterDelim+"\r\n")) {
		return nil, ErrSkillInvalid.WithDetail("reason", "missing yaml frontmatter")
	}

	// Strip the opening delimiter line, then find the closing delimiter line.
	afterOpen := bytes.SplitN(data, []byte("\n"), 2)
	if len(afterOpen) < 2 {
		return nil, ErrSkillInvalid.WithDetail("reason", "frontmatter not closed")
	}
	rest := afterOpen[1]

	closeIdx := findClosingDelimiter(rest)
	if closeIdx < 0 {
		return nil, ErrSkillInvalid.WithDetail("reason", "frontmatter not closed")
	}
	yamlBytes := rest[:closeIdx]

	var fm skillFrontmatter
	if err := yaml.Unmarshal(yamlBytes, &fm); err != nil {
		return nil, ErrSkillInvalid.WithDetail("reason", fmt.Sprintf("yaml parse: %v", err))
	}
	return &fm, nil
}

// findClosingDelimiter returns the byte offset (within b, the content after the
// opening "---" line) where the YAML body ends — i.e. the start of the line
// that is exactly "---" (the closing fence). Returns -1 if no closing fence.
func findClosingDelimiter(b []byte) int {
	offset := 0
	rest := b
	for {
		nl := bytes.IndexByte(rest, '\n')
		if nl < 0 {
			// last line, no trailing newline
			line := bytes.TrimRight(rest, "\r")
			if bytes.Equal(line, []byte(frontmatterDelim)) {
				return offset
			}
			return -1
		}
		line := bytes.TrimRight(rest[:nl], "\r")
		if bytes.Equal(line, []byte(frontmatterDelim)) {
			return offset
		}
		offset += nl + 1
		rest = rest[nl+1:]
	}
}

// sha256Hex returns the hex-encoded SHA-256 of data.
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
