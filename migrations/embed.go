// Package migrations embeds the SQL migration files so they can be applied by
// the Go-embedded golang-migrate source (internal/cli and tests) without
// depending on the on-disk migrations/ path at runtime.
package migrations

import "embed"

// Files embeds every .sql file under this directory.
//
//go:embed *.sql
var Files embed.FS
