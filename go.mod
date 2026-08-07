module github.com/mentesan/peart

// The method and wildcard patterns of net/http.ServeMux require 1.22, which is why no third party
// router is a dependency here.
go 1.26

require (
	github.com/yuin/goldmark v1.7.17
	gopkg.in/yaml.v3 v3.0.1
)

// The only supported database, ADR 0004: pure Go, no CGO, so static and cross compilation stay
// intact. Confirmed to include FTS5 (task 0.5, docs/data-model.md section 9) and to expose the
// per-connection pragma shorthand internal/store/db.go relies on.
require modernc.org/sqlite v1.56.0

// File and backup encryption, ADR 0008 and docs/security.md section 7.2 by name: "use uma
// construção de fluxo já revisada pela comunidade em vez de encadear AES-GCM à mão... a biblioteca
// age cobre o caso de arquivo e o de backup com a mesma dependência." Pure Go, no CGO. The
// installation's master identity (task 3.1) is generated as age's HybridIdentity, not the older
// X25519Identity: the library's own doc comment now calls Hybrid "the standard age private key"
// and X25519 "the standard pre-quantum" one, and a master identity that every engagement's key is
// ultimately wrapped by is exactly the kind of long-lived secret worth the post-quantum margin,
// with no compatibility cost since this is a new installation with no existing age files to read.
require filippo.io/age v1.3.1

// Image decoding for the ingestion pipeline, docs/security.md section 5 steps 2 through 5: the
// image's real dimensions have to be read from its header, and the image itself decoded and
// reencoded, for every format the allowlist accepts. Go's standard library decodes and encodes PNG
// and JPEG but has no WebP support at all. This is the Go team's own image codec collection, pure
// Go, no CGO, adding only a WebP decoder. It does not add a WebP encoder -- none of the maintained
// pure-Go options do -- so task 3.4 reencodes an ingested WebP image to PNG rather than back to
// WebP; internal/evidence/ingest.go's ingestImage has the full reasoning.
//
// Task 3.6's rendition flattening (internal/evidence/rendition.go) reuses this same module for its
// x/image/font/basicfont bitmap font, to draw a text annotation's label without a second dependency
// or any external font file: the flattened rendition is a fresh raster this package builds and
// reencodes itself, and basicfont is already part of a module already required.
require golang.org/x/image v0.44.0

// Argon2id for password hashing, docs/security.md section 3.2 by name: "Nunca SHA de qualquer
// variante, nunca sal compartilhado." This was already an indirect dependency (age/hpke pull it
// in); task 4.1 is the first thing that imports it directly, for the same reason as every other
// primitive in this project -- a reviewed, standard implementation of a construction that is easy
// to get quietly wrong by hand, not something to reimplement from the RFC. Pure Go, no CGO.
require golang.org/x/crypto v0.54.0

require (
	filippo.io/hpke v0.4.0 // indirect
	github.com/dustin/go-humanize v1.0.1 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/ncruces/go-strftime v1.0.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	golang.org/x/sys v0.47.0 // indirect
	modernc.org/libc v1.74.4 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.11.0 // indirect
)

// Primary key generation. Hand rolling the monotonic entropy source that guarantees lexicographic
// order for two ULIDs minted in the same millisecond is exactly the kind of caseiro construction
// CLAUDE.md warns against for crypto, and the same reasoning applies here: this is a solved
// problem with a well-tested library, not one worth re-solving. Pure Go, no CGO.
require github.com/oklog/ulid/v2 v2.1.2

// Started as test only (the corpus suite parses rendered output the way a browser would, instead of
// matching patterns against it, since a string check for an event handler attribute fires on
// correctly escaped text and would fail a working implementation). Task 7.2 makes it a production
// dependency too: internal/report/html.go parses and re-serialises content.Renderer's own output to
// resolve evidence:<id> images and unwrap links, the same parse-mutate-render technique. Pinned to
// v0.57.0, not the v0.47.0 the corpus suite alone needed, specifically to close GO-2026-5025
// (incorrect handling of namespaced elements in foreign content, fixed in v0.55.0): govulncheck only
// flags a dependency's vulnerabilities that the code actually calls, and html.ParseFragment was not
// reachable from anywhere until this task added a real caller.
require golang.org/x/net v0.57.0

// Versions above are placeholders to be resolved by `go mod tidy`. Every one of them is a
// dependency of a security product, so each addition needs justification in the PR.
