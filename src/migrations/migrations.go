// Package migrations embeds the SQL schema files so the API binary can apply
// them at startup without needing the files on disk.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
