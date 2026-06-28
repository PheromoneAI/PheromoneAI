// Package version exposes build-time metadata injected via ldflags.
//
// The three exported variables are overridden at build time with
// -ldflags "-X ...version.Version=... -X ...version.Commit=... -X ...version.BuildTime=...".
// When unset (e.g. `go run`), they fall back to development defaults.
package version

import "fmt"

var (
	// Version is the release version, e.g. "v0.1.0". Defaults to "dev".
	Version = "dev"
	// Commit is the git commit hash the binary was built from. Defaults to "unknown".
	Commit = "unknown"
	// BuildTime is the UTC build timestamp. Defaults to "unknown".
	BuildTime = "unknown"
)

// String returns a one-line version banner for the named binary.
func String(name string) string {
	return fmt.Sprintf("%s version %s (commit: %s, built: %s)", name, Version, Commit, BuildTime)
}
