//go:build tools

// Package tools pins the versions of development tools used by the project.
//
// The `tools` build tag keeps these imports out of normal builds. `make tools`
// runs `go install` for each entry, installing the exact version recorded in
// go.mod so every contributor gets identical lint/mockgen/migrate/sqlc behavior.
package tools

import (
	// golangci-lint is the project's static analysis driver.
	// v2 path: the v1.x line is uninstallable (deleted tdakkota/asciicheck dep).
	_ "github.com/golangci/golangci-lint/v2/cmd/golangci-lint"
	// migrate is the SQL migration CLI (golang-migrate v4). Built with the
	// `pgx5` tag (see tools_migrate.go) so it speaks the pgx5:// scheme that
	// matches the project's pgx/v5 driver.
	_ "github.com/golang-migrate/migrate/v4/cmd/migrate"
	// mockgen generates gomock mocks for interfaces declared in internal packages.
	_ "go.uber.org/mock/mockgen"
	// goimports formats imports and source files.
	_ "golang.org/x/tools/cmd/goimports"
	// sqlc generates type-safe Go query code from SQL.
	_ "github.com/sqlc-dev/sqlc/cmd/sqlc"
)
