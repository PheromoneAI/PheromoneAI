//go:build tools

// Package tools pins the versions of development tools used by the project.
//
// The `tools` build tag keeps these imports out of normal builds. `make tools`
// runs `go install` for each entry, installing the exact version recorded in
// go.mod so every contributor gets identical lint/mockgen behavior.
package tools

import (
	// golangci-lint is the project's static analysis driver.
	// v2 path: the v1.x line is uninstallable (deleted tdakkota/asciicheck dep).
	_ "github.com/golangci/golangci-lint/v2/cmd/golangci-lint"
	// mockgen generates gomock mocks for interfaces declared in internal packages.
	_ "go.uber.org/mock/mockgen"
	// goimports formats imports and source files.
	_ "golang.org/x/tools/cmd/goimports"
)
