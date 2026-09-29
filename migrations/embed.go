// SPDX-License-Identifier: AGPL-3.0-only

// Package migrations embeds the versioned SQL schema files so internal/store can apply them
// without a build step that copies files around. go:embed cannot reach outside the directory of
// the file that declares it -- "//go:embed ../../migrations" from internal/store is a compile
// error, not a runtime one -- which is why this lives here, one file, next to the SQL it embeds,
// instead of in internal/store where the rest of the migration logic does.
package migrations

import "embed"

// FS holds every *.sql file in this directory, embedded at build time.
//
//go:embed *.sql
var FS embed.FS
