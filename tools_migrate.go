//go:build tools && pgx5

// Package tools — migrate CLI build with the pgx5 database driver registered.
//
// golang-migrate's CLI only compiles the pgx/v5 driver when the `pgx5` build
// tag is set (see internal/cli/build_pgxv5.go). We import it here so
// `make tools` (which passes -tags 'tools pgx5') produces a migrate binary that
// understands the pgx5:// URL scheme, matching the project's pgx/v5 driver
// choice. The Makefile migrate-* targets use pgx5:// in DATABASE_URL.
package tools

import (
	// Registers the "pgx5" database driver with golang-migrate's CLI.
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
)
