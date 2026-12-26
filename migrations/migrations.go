// Package migrations holds the SQL files that build the database tables.
package migrations

import "embed"

//go:embed *.sql
var Files embed.FS
