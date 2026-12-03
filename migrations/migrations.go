// Package migrations embeds the SQL migration files into the binary, so the
// API and the seed commands can migrate the database without shipping the
// .sql files separately.
package migrations

import "embed"

// Files holds every *.sql file in this folder.
//
//go:embed *.sql
var Files embed.FS
