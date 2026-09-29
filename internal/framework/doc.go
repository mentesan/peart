// SPDX-License-Identifier: AGPL-3.0-only

// Package framework implements PEART's catalogue file format (docs/framework-format.md): parsing
// and validating a framework catalogue on import, and producing an equivalent file back on export.
//
// Converting a third party methodology into this format is a contributor's job, done offline in
// tools/ and never compiled into this package (docs/framework-format.md section 1: "converter e
// importar são atividades diferentes"). This package only ever reads a local file already on disk
// or already uploaded; it never fetches source.url or any other network address.
//
// Import is deliberately storage independent: it parses and validates a byte slice into a
// Catalogue and returns it, touching no database. Persisting an imported catalogue -- assigning
// ids, freezing it once an engagement adopts it -- is internal/store's job (task 9.2), layered on
// top of the Catalogue this package produces.
package framework
