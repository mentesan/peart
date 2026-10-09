module github.com/mentesan/peart

// The method and wildcard patterns of net/http.ServeMux require 1.22, which is why no third party
// router is a dependency here.
go 1.26

// Pinned to the current patched 1.26.x release. Bumped from go1.26.5 (task TOOLCHAIN-PARITY) once
// govulncheck, run under this exact toolchain, showed 7 real reachable stdlib CVEs go1.26.5 had and
// go1.26.6/.7 already fix (GO-2026-5972, -5026, -6088, -6089, -6090; task 7.3's sidecar client, the
// first outbound http.Client.Do reachable from application code, is why govulncheck treats several
// of these as reachable rather than merely present). Bump this line deliberately whenever a newer
// patch fixes a CVE `make vuln` reports as reachable -- that command intentionally fails on a real,
// currently unpatched CVE rather than pass quietly, so use it to decide when a bump is due, not a
// fixed schedule.
//
// Bumped again to go1.26.9 (task THE-PIN-FOLLOWS-THE-PATCH-THAT-FIXES-IT), on the signal the last
// paragraph of this comment describes: `make vuln` went red locally on 12 reachable stdlib advisories
// while CI, which resolves the `go` line above to the newest 1.26 patch, was already running the
// toolchain that fixes them. GO-2026-6599 and -6600 are html/template, reached through
// internal/report/html.go's pageTemplate.Execute -- the output-escaping layer invariant 3 of
// CLAUDE.md rests on, which is why this one is not merely housekeeping. The other ten are net/http
// (-6617, -6613, -6612, -6611, -6610, -6609, -6605, -6603), net/textproto (-6608) and crypto/tls
// (-6607), all reachable through the same sidecar client the paragraph above names.
//
// Five of them (-6617, -6612, -6611, -6610, -6603) are the same advisories in golang.org/x/net,
// which this module also requires, and before the bump govulncheck counted them as called through
// the stdlib half. With the stdlib half fixed they fall to govulncheck's module results -- present
// in a required module, not called from anywhere here -- so `make vuln` is green with x/net left at
// v0.57.0, and nothing is silenced to get there. The pin on that line therefore does not move in
// this task: the same reasoning its own comment already gives applies, that govulncheck only flags a
// dependency's vulnerability the code actually calls.
//
// Already-built binaries do not inherit this: an installation has to be recompiled under the new
// toolchain for the html/template fix to reach it.
//
// `go` only ever raises the toolchain in use to satisfy this line, never lowers it: invoked from a
// `go` binary on PATH that is already newer (a later 1.26.x patch, or a later minor like 1.27),
// GOTOOLCHAIN=auto (the default) just runs that newer binary unchanged. Harmless for `go build`/`go
// test`, since a newer toolchain is never less secure -- but golangci-lint and govulncheck are
// prebuilt binaries whose own go/types was compiled against one specific toolchain, and pointed at a
// *newer minor's* GOROOT (1.27 syntax against a go1.26-built parser) they panic instead of just
// running against fresher code. The Makefile's lint/vuln targets force GOTOOLCHAIN to this exact
// line for that reason (see their own comments there) -- the one thing this repo actually needs this
// line, rather than the `go` line above, to pin.
//
// CI (.github/workflows/ci.yml, actions/setup-go@v5, go-version-file: go.mod) does not read this
// line at all: it only resolves the `go` directive above as a floating "latest release in the 1.26.x
// line" spec, so CI always runs whatever 1.26 patch is newest, not necessarily this one. Accepted and
// safe -- a newer patch in the same minor only adds fixes, and setup-go's own install never
// reproduces the cross-minor lint/vuln panic this pin exists to prevent locally -- but it does mean
// this line can lag behind what CI actually runs; a green CI vuln job with a red local `make vuln` is
// the signal that it has.
toolchain go1.26.9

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
require golang.org/x/image v0.45.0

// Argon2id for password hashing, docs/security.md section 3.2 by name: "Nunca SHA de qualquer
// variante, nunca sal compartilhado." This was already an indirect dependency (age/hpke pull it
// in); task 4.1 is the first thing that imports it directly, for the same reason as every other
// primitive in this project -- a reviewed, standard implementation of a construction that is easy
// to get quietly wrong by hand, not something to reimplement from the RFC. Pure Go, no CGO.
require golang.org/x/crypto v0.54.0

require (
	filippo.io/hpke v0.4.0 // indirect
	github.com/chromedp/sysutil v1.1.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/dustin/go-humanize v1.0.1 // indirect
	github.com/go-json-experiment/json v0.0.0-20260623181947-01eb4420fa68 // indirect
	github.com/gobwas/httphead v0.1.0 // indirect
	github.com/gobwas/pool v0.2.1 // indirect
	github.com/gobwas/ws v1.4.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/hhrutter/tiff v1.0.6 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/mattn/go-runewidth v0.0.27 // indirect
	github.com/ncruces/go-strftime v1.0.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	github.com/richardlehane/mscfb v1.0.7 // indirect
	github.com/richardlehane/msoleps v1.0.6 // indirect
	github.com/tiendc/go-deepcopy v1.7.2 // indirect
	github.com/xuri/efp v0.0.1 // indirect
	github.com/xuri/nfp v0.0.2-0.20250530014748-2ddeb826f9a9 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/sys v0.47.0 // indirect
	golang.org/x/text v0.41.0 // indirect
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

// Task 7.3's sidecar client (internal/report/render.go) normalises the PDF WeasyPrint returns
// before it ever reaches a caller, docs/security.md section 6.3: "os metadados do PDF gerado são
// definidos explicitamente e nunca herdados." That means rewriting a real PDF's Info dictionary and
// dropping any XMP metadata stream, both binary structures with compressed streams and an xref
// table that a hand-written patch risks corrupting -- exactly the kind of solved problem this
// project's own CLAUDE.md says to use a reviewed library for instead of reimplementing by hand.
// Apache-2.0, matching ADR 0001, pure Go, no CGO. render.go's own normalizeMetadata documents the
// one tradeoff this choice makes: pdfcpu stamps its own name and version into Producer on every
// write with no override hook, so that field ends up naming pdfcpu instead of PEART. It is still an
// improvement over doing nothing, since it removes WeasyPrint's own version number -- the exact
// fingerprint CVE-2025-68616 makes worth hiding -- and never a filesystem path or OS username.
require github.com/pdfcpu/pdfcpu v0.14.0

// Task 7.6's XLSX export (internal/report/xlsx.go). This is deliberately the one heavy dependency
// in this module -- the task's own instruction says so -- because the alternative is writing the
// OOXML spreadsheet format's XML, zip packaging and shared-string table by hand, precisely the
// binary/structured-format reimplementation CLAUDE.md warns against for anything a reviewed library
// already solves, and doubly so here: the whole point of this task is that a cell must never be
// written in a way a spreadsheet application could still interpret as a formula, which depends on
// getting the OOXML cell type attribute exactly right. excelize is the de facto standard for this in
// Go -- actively maintained, BSD-3-Clause (compatible with ADR 0001), pure Go, no CGO -- and its
// SetCellStr, the only writer xlsx.go calls, sets an explicit shared-string cell type and strips any
// existing formula element, which is the exact guarantee docs/security.md section 4.2's spreadsheet
// row asks for. SetCellValue (type inference) and SetCellFormula are never called anywhere in this
// codebase.
require github.com/xuri/excelize/v2 v2.11.0

// JS-SYNTAX-CHECK's own point: EDITOR-ADJUST (e78d7a0) shipped a module a stray backtick inside a
// template-literal comment had invalidated, and every screen that imported it rendered blank -- the
// browser suite caught it, but only after a full run. cmd/peart's js-syntax subcommand parses every
// web/js and web/portal/js module as an ES module so that class of defect fails make check in about a
// second, naming the file and line, before a browser ever launches. This is the parser one of Go's own
// well-known minifiers (tdewolff/minify) uses to walk JS ahead of minifying it, so it already
// understands import/export and every syntax feature this front-end uses -- confirmed against all 64
// real application modules before this became the check. MIT license, pure Go, no CGO, and the one
// dependency it in turn needs at build time (github.com/tdewolff/test) is its own test-only import,
// never something this module's build reaches.
require github.com/tdewolff/parse/v2 v2.8.16

// Task 8.1's own required test: load the real page shell in a real browser and fail if the CSP this
// server sends is actually violated, not merely absent from the page's source. ADR 0014 commits to
// this by name -- "testes de navegador em Go, com chromedp dirigindo Chrome headless contra o
// servidor real" -- and to Chromium staying a development-only dependency, the same status it never
// had as a PDF renderer (ADR 0005): nothing here ships in a release binary, govulncheck's own
// reachability analysis already only flags what production code calls, and this is exclusively a
// _test.go caller. MIT license. cdproto is chromedp's own Chrome DevTools Protocol bindings, pulled
// in directly because webui_test.go listens for log.EventEntryAdded itself rather than only calling
// chromedp's higher-level actions.
require (
	github.com/chromedp/cdproto v0.0.0-20260714215040-dc233986426f
	github.com/chromedp/chromedp v0.16.0
)

// Versions above are placeholders to be resolved by `go mod tidy`. Every one of them is a
// dependency of a security product, so each addition needs justification in the PR.
