module github.com/mentesan/peart

// The method and wildcard patterns of net/http.ServeMux require 1.22, which is why no third party
// router is a dependency here.
go 1.26.0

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
// GOTOOLCHAIN=auto (the default) just runs that newer binary unchanged, and invoked from an older one
// it fetches this version as a module and runs that instead. Harmless for `go build`/`go test`, since
// a newer toolchain is never less secure -- but golangci-lint and govulncheck are prebuilt binaries
// whose own go/types was compiled against one specific toolchain, and pointed at a *newer minor's*
// GOROOT (1.27 syntax against a go1.26-built parser) they panic instead of just running against
// fresher code. The Makefile's lint/vuln targets force GOTOOLCHAIN to this exact line for that reason
// (see their own comments there) -- the one thing this repo actually needs this line, rather than the
// `go` line above, to pin.
//
// What CI does with the two lines is measured and not assumed (task
// THE-GO-LINE-RISES-AND-THE-COMMENT-STOPS-LYING). actions/setup-go@v5 with `go-version-file: go.mod`
// takes its version spec from the `go` directive above and not from this line: run 37993889294's
// "Vulnerable dependencies" job logged `Setup go version spec 1.26` and installed go1.26.8 while this
// file said `toolchain go1.26.7`. So the earlier claim here, that CI "always runs whatever 1.26 patch
// is newest", described setup-go's install correctly and then drew the wrong conclusion from it: that
// install is only the bootstrap `go` binary. The same job's environment dump in the same run reads
// GOVERSION='go1.26.9' and GOROOT='.../toolchain@v0.0.1-go1.26.9.linux-amd64', because GOTOOLCHAIN is
// 'auto' in every job (no workflow overrides it) and auto raises the toolchain in use to satisfy this
// line, fetching it. The compiler CI actually uses is therefore this line's, whatever setup-go put on
// PATH first.
//
// Two consequences worth stating, because both were got wrong before. The `go` directive above now
// reads 1.26.0, the floor the x/net and x/crypto requirements impose, which makes setup-go's spec
// exact and its bootstrap install go1.26.0 -- and that still cannot lower what compiles anything, for
// the reason just measured. And the asymmetry the old paragraph offered as a signal, a green CI vuln
// job beside a red local `make vuln`, is not a thing that can happen: both run the same `make` target,
// which forces GOTOOLCHAIN to this line on both sides, so when this line lags both go red together.
// Bump it because `make vuln` says so, never because CI looked different.
//
// Said with a correction, because the first version of this paragraph cited run 37978790564's red
// vulnerability job as that happening and it was not: that job never reached govulncheck. It was
// refused by the shared lint/vuln preflight for a tool its own group does not install, which is the
// defect task THE-PREFLIGHT-ASKS-ONLY-FOR-ITS-OWN-TOOL split apart (the Makefile's
// toolchain-pin-check has the full account). Between ca9701c, 2026-09-08, and that split, the CI
// vulnerability job did not run govulncheck even once, so no red of its in that window says anything
// about any advisory. The comparison between the two sides is real only from that split onward, and
// the first CI run after it is the first one whose colour here means what this paragraph claims.
//
// Bumped again to go1.26.10 (task THE-PIN-FOLLOWS-THE-PATCH-AGAIN), the same policy a third time,
// for GO-2026-6809 / CVE-2026-111943 in crypto/x509. This one is not a parsing defect that code
// could route around: eight eMudhra intermediates had their keys compromised, and the fix is the
// verifier distrusting them. A binary built under go1.26.9 keeps trusting certificates issued under
// those intermediates, and nothing written here compensates, because the trust chain belongs to the
// toolchain and not to this module. Reachable through the outbound TLS the webhook dispatcher and
// the render sidecar client both do. That generalises, and the line is in ADR 0024: a crypto/x509
// advisory is never a candidate for a dated exception in .govulncheck-exceptions, because an
// exception can only argue that a value never arrives, and here the defect is what the verifier
// trusts rather than what it is handed.
//
// Bumped again to go1.26.11, the same policy a fourth time, for GO-2026-6859 in net/http: an HTTP/1
// server crash from a race around MaxBytesReader's header write. It arrived with four excelize
// advisories and was mistaken for one of them, which is the reason it is written down here: the
// measurement that separated them is what chose two different instruments, a dependency bump for
// those four and this line for this one.
//
// This is the opposite of an exception candidate, and not because of a general property of the
// product. http.MaxBytesReader is called from six upload handlers in production code
// (internal/httpapi's evidence.go, client_logo.go, installation.go, user_avatar.go,
// report_signature.go and framework.go), each wrapping r.Body before anything parses it, which is
// docs/security.md section 5 step 1's byte limit. The value the defect needs is an oversized upload
// body, and that value is exactly what those handlers exist to receive, so there is no sentence
// anyone could write in .govulncheck-exceptions that would stay true.
//
// Bumped again to go1.26.12 (task THE-PIN-FOLLOWS-THE-PATCH-AND-SO-DOES-X-NET), the same policy a
// fifth time, for five advisories govulncheck reported at symbol level. GO-2026-7037 and -7039 are
// media type and Content-Disposition parsing in net/http and mime/multipart, reached from
// internal/httpapi's evidence.go and client_logo.go through Request.MultipartReader,
// multipart.Part.FileName and Part.FormName. GO-2026-7051 and -7052 are IDNA processing and
// ReverseProxy trailers in net/http, and GO-2026-7049 is the HTTPS proxy one, all three reached
// through the webhook dispatcher's http.Client.Do; -7049 is reached from two more places, the
// portal test client's http.Client.Get and http.Server.Shutdown.
//
// GO-2026-7049 is the one that is not resource exhaustion, which is why this bump is not
// housekeeping: an HTTPS proxy sees the content of the client's HTTPS requests, because the
// connection to the proxy is pooled under the target host's authority. internal/webhook's
// dispatcher does outbound HTTPS to a URL the client configures, so the condition is an
// installation behind a proxy rather than a hypothesis. It is also the one of the five that no
// dated exception could cover, for the reason ADR 0024 draws around crypto/x509: an exception can
// only argue that a value never arrives, and the value this defect needs is the proxy the operator
// configured, not anything a handler here is handed.
//
// What closes the gate is this line alone, and that is measured rather than assumed, because the
// x/net pin below moves in the same commit and the two could not otherwise be told apart. With this
// line at go1.26.12 and both dependency pins left where they were, `make check-vuln` is green:
// -7051 and -7052 fall from govulncheck's symbol results to its module results, present in a
// required module and called from nowhere here, exactly as the paragraph above records for the five
// of go1.26.9. That pin still moves, because the policy is that the pin follows the patch, not that
// it follows the gate's colour.
toolchain go1.26.12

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
require golang.org/x/image v0.47.0

// Argon2id for password hashing, docs/security.md section 3.2 by name: "Nunca SHA de qualquer
// variante, nunca sal compartilhado." This was already an indirect dependency (age/hpke pull it
// in); task 4.1 is the first thing that imports it directly, for the same reason as every other
// primitive in this project -- a reviewed, standard implementation of a construction that is easy
// to get quietly wrong by hand, not something to reimplement from the RFC. Pure Go, no CGO.
//
// v0.58.0, up from v0.54.0, closes GO-2026-6355 and GO-2026-6354 (fixed in v0.56.0) and GO-2026-6303
// (fixed in v0.55.0), the same reasoning the x/net block below gives for its own bump. The Argon2id
// output itself is unchanged across that range, which is not an assumption here: internal/auth's
// TestVerifyPasswordAcceptsAFrozenWitnessHash holds a PHC string generated under v0.54.0 and verifies
// it without recomputing, so a derivation that moved would fail the gate rather than silently stop
// every stored password from validating (task THE-BUMP-LEAVES-A-WITNESS-BEHIND).
//
// GO-2026-5932 stays, and stays explained rather than silenced. It is golang.org/x/crypto/openpgp and
// its subpackages (packet, armor, clearsign, errors, elgamal, s2k), reported as "unmaintained, unsafe
// by design, and has known security issues": affected from version 0 with no fix event at all, so
// there is no version of this module that closes it and no bump that would. Nothing in this
// repository imports any of those paths, which is why govulncheck reports it among module results and
// not as called -- `make vuln` is green with it present, and no tool exception, no suppression and no
// narrowing of that target's `./...` is involved in that. A reader finding it in the output is looking
// at the one advisory here that is a property of the dependency and not a pin that fell behind.
//
// v0.60.0 now (task THE-PIN-FOLLOWS-THE-PATCH-AND-SO-DOES-X-NET), and this one was not chosen: it
// is the minimum the go.mod of x/net v0.64.0 requires, so the x/net bump of that task brought it
// along. The witness two paragraphs above is what says the derivation did not move with it, and it
// was run for that reason rather than taken on trust: TestVerifyPasswordAcceptsAFrozenWitnessHash
// passes under v0.60.0, so the PHC string generated under v0.54.0 still verifies and no stored
// password stops validating.
//
// The paragraph above is now wrong in the two places it was most confident, and is corrected here
// rather than edited away, because what it got wrong is the part worth reading. There is a fix
// event for GO-2026-5932 after all, the pseudo-version v0.58.1-0.20261009181718-2f1f834330b2,
// published after that paragraph was written; and this bump is past it, so the advisory is gone
// from govulncheck's module results altogether. What stayed true is what mattered: nothing here
// imports openpgp or any of its subpackages, which is why it was never a symbol result.
require golang.org/x/crypto v0.60.0

require (
	filippo.io/hpke v0.4.0 // indirect
	github.com/chromedp/sysutil v1.1.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/dustin/go-humanize v1.0.1 // indirect
	github.com/go-json-experiment/json v0.0.0-20260623181947-01eb4420fa68 // indirect
	github.com/gobwas/httphead v0.1.0 // indirect
	github.com/gobwas/ws v1.5.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/hhrutter/tiff v1.0.7 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/mattn/go-runewidth v0.0.31 // indirect
	github.com/ncruces/go-strftime v1.0.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	github.com/richardlehane/mscfb v1.0.9 // indirect
	github.com/richardlehane/msoleps v1.0.6 // indirect
	github.com/tiendc/go-deepcopy v1.7.2 // indirect
	github.com/xdg-go/stringprep v1.0.4 // indirect
	github.com/xuri/efp v0.0.3-0.20260924042702-217b81952dec // indirect
	github.com/xuri/nfp v0.0.2-0.20250530014748-2ddeb826f9a9 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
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
// resolve evidence:<id> images and unwrap links, the same parse-mutate-render technique. First pinned
// to v0.57.0, not the v0.47.0 the corpus suite alone needed, specifically to close GO-2026-5025
// (incorrect handling of namespaced elements in foreign content, fixed in v0.55.0): govulncheck only
// flags a dependency's vulnerabilities that the code actually calls, and html.ParseFragment was not
// reachable from anywhere until that task added a real caller.
//
// v0.61.0 now, for the same kind of reason and with one extra consequence. It closes GO-2026-6617,
// -6612, -6611, -6610 and -6603, five advisories this module shared with the standard library's own
// net/http; the toolchain bump of THE-PIN-FOLLOWS-THE-PATCH-THAT-FIXES-IT closed the stdlib half and
// left these reported against this module alone. v0.60.0 is the first release that carries them, and
// every release from v0.59.0 on declares `go 1.26.0`, which is what raised the `go` directive at the
// top of this file to 1.26.0: that line is the floor these requirements impose, not a version anyone
// chose, and the comment above `toolchain` has the measurement showing it lowers nothing in CI.
//
// What this bump risks is the parser, not the advisory: html.ParseFragment re-serialises the content
// that goes into the report the client reads, so a parser that treats odd markup differently changes
// that document. internal/report's corpus suite is the detector, and it parses rendered output rather
// than matching patterns against it, which is why it can see such a change at all; it was run
// uncached against this bump before the bump was committed.
//
// v0.62.0 now (task THE-NET-PIN-FOLLOWS-THE-PATCH), closing GO-2026-6860 and GO-2026-6866. Unlike
// the five advisories of the paragraph above, these two have no standard library half to fall to:
// they are x/net/html's own symbols, reached at symbol level from internal/report/html.go's
// resolveEvidenceImages, which calls html.ParseFragment (-6860, quadratic complexity coalescing
// text nodes) and html.Render (-6866, ancestor namespace transitions not checked when rendering raw
// text). With nowhere for them to fall, a dated exception would be suppression rather than a
// judgement that the defect cannot be reached, which is why ADR 0024 reserves the exception for
// when no fix exists and this bump is the instrument instead. -6866 is the one that matters: it is
// an escaping defect in the PDF-intermediate HTML context of docs/security.md section 4.2, the
// context whose own rule forbids any external reference, and resolveEvidenceImages feeds it content
// that came from pentest evidence, which is to say from outside.
//
// Neither advisory followed a change in this tree. They arrived from the vulnerability database
// against code that had been sitting still: `make vuln` in a detached worktree at 194040a, the
// unmodified main of the time, failed on the same two ids.
//
// The parser risk the paragraph above names is unchanged by this bump and was measured the same
// way: internal/report's corpus suite was run uncached against it before it was committed.
//
// v0.64.0 now (task THE-PIN-FOLLOWS-THE-PATCH-AND-SO-DOES-X-NET), closing GO-2026-7051, an
// unbounded DNS label in x/net/idna's Unicode-to-ASCII hostname conversion, and GO-2026-7052,
// excessive CPU in x/net/http2 when a backend returns many trailers through ReverseProxy. Unlike
// -6860 and -6866 of the paragraph above, these two do have a standard library half, so the
// toolchain bump of the same task drops them to govulncheck's module results on its own and the
// gate is green without this pin moving at all; the measurement is in the toolchain comment at the
// top of this file. The pin moves anyway, and the reason is worth keeping: a module result says the
// defect is not called today, which is a property of this tree's call graph and not of the
// dependency, so the next caller added here would bring it back with nothing in this file having
// changed.
//
// It drags three transitive requirements, every one of them a minimum the go.mod of v0.64.0 imposes
// rather than a version chosen here: x/crypto to v0.60.0, which has a block of its own above, and
// x/sys to v0.50.0 and x/text to v0.44.0, both indirect. One consequence is worth knowing before
// anyone tries to move this line back by itself: x/crypto v0.60.0 requires x/net v0.63.0, so
// v0.62.0 is no longer reachable while x/crypto sits where it is, and a `go mod edit` of this line
// alone resolves to v0.63.0 instead.
//
// The parser risk the paragraphs above name is unchanged by this bump and was measured the same way:
// internal/report's corpus suite was run uncached against it before it was committed.
require golang.org/x/net v0.64.0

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
//
// v0.16.4 now (task THE-PDF-API-TAKES-A-CONTEXT), from v0.14.0 of 2026-08-03, which closes nine
// advisories open against that pin: three high, six medium, every one with a published fix, in a
// production dependency that parses a binary format produced from report content. Four of the nine
// needed a release later than the first, so this is one jump and not a staged walk -- the
// intermediate tags each carry advisories of their own, and stopping on one is stopping on a
// vulnerable step.
//
// The jump is an API migration and not a pin edit, which is why it has a ticket of its own. Five of
// the six symbols this tree calls grew a leading context.Context, and ReadValidateAndOptimize grew a
// trailing *api.ProgressOptions; only DisableConfigDir is unchanged. Eight call sites moved, four in
// internal/report/render.go and four across its tests, and normalizeMetadata now takes the caller's
// context, which render already had. Measured and not assumed: nothing else in this module calls
// pdfcpu, and the behaviour internal/report's suite judges is unchanged, both halves of
// docs/security.md section 6.3 included -- the XMP removal got its own test one commit before this
// bump, for exactly that reason.
//
// Four modules came along and one is new, all from pdfcpu's own go.mod rather than chosen here:
// hhrutter/tiff to v1.0.7, mattn/go-runewidth to v0.0.31, golang.org/x/image to v0.47.0, and
// xdg-go/stringprep v1.0.4, which only surfaces at compile time because this release's
// pkg/pdfcpu/crypto_password.go imports it. The build goes from 38 modules to 39; the rest of the
// go.sum churn is graph bookkeeping with no module hash and nothing in the build.
//
// The Producer tradeoff above still holds and the string now names this version instead of v0.14.0.
// That is expected, not a regression: the tests that assert on Producer assert that it never names
// WeasyPrint, and that is what they keep proving.
require github.com/pdfcpu/pdfcpu v0.16.4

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
//
// v2.11.1 now (task THE-FIVE-NEW-ADVISORIES-GET-A-DECISION), and it is one bump that closes six
// advisories govulncheck reached at symbol level in v2.11.0. Four were unexcused and red:
// GO-2026-6674 (GetStyle on a negative fillId), -6676 (out-of-order column references), -6677
// (integer overflow yielding an out-of-domain coordinate) and -6680 (empty mergeCell ref). Two were
// the dated exceptions this repository had been carrying, -6684 and -6688, and they went with the
// same bump, which is why .govulncheck-exceptions is empty of entries after it: the checker's third
// direction refuses an exception for a finding govulncheck no longer reports, so the list cannot
// outlive what it excuses.
//
// Upstream fixed each of the six only in a pseudo-version, between 2026-07-31 and 2026-09-15. This
// tag is 2026-11-02, later than all of them, so one tagged release stands in for six pins to
// untagged commits -- which is the whole reason the measurement was worth doing before choosing.
// ADR 0024's order of preference decides the rest: a dated exception argues that a value never
// arrives, and it is the instrument only when no fix exists.
//
// internal/report/xlsx.go does not change with it, measured and not assumed: the four writers it
// calls (NewFile, SetSheetName, SetCellStr, WriteToBuffer) and CoordinatesToCellName keep their
// signatures, and report's own suite passes uncached against the bump. Two of excelize's own
// requirements came along, mscfb to v1.0.9 and efp to a 2026-09-24 pseudo-version, both pulled by
// its go.mod rather than chosen here.
//
// Still v2.11.1 as of 2026-12-24, deliberately, with five advisories open against it (task
// THE-XLSX-PIN-WAITS-FOR-A-TAG-THAT-EXISTS). Read from the qax-os/excelize repository advisory list
// that day: GHSA-h946-hr6q-9m5x (high, GetEmbeddedObjects allocates from an attacker-controlled CFB
// directory), GHSA-qf2q-rc6x-4rhh (high, nested range references make CalcCellValue run for days on
// a 6 KB workbook), GHSA-696p-p8vv-3jjf (high, BASE and REPT formula evaluation exhausts memory),
// GHSA-3gf9-fm9h-4f37 (medium, MUNIT allocates an n-by-n matrix sized by an untrusted argument) and
// GHSA-475j-cmcq-vxrg (medium, CVE-2026-156551, GetShapes panics when a shape omits xdr:spPr).
//
// There is nothing to bump to. All five are fixed on master and no tag carries any of them:
// `go list -m -versions github.com/xuri/excelize/v2` ends at v2.11.1, and the newest tag in the
// origin repository is that same v2.11.1, at commit c4331ec. The newest of the five fix commits is
// 348364ca18ff, of 2026-12-11, which sits 28 commits past that tag.
//
// The 2.11.2 a vendor panel prints in its "fixed in" column is the advisories' own patched_versions
// field, which is the maintainer's declaration about the next tag and not a statement about what is
// published: `go get github.com/xuri/excelize/v2@v2.11.2` answers "invalid version: unknown revision
// v2.11.2". That distinction is why this section exists, because reading that column as a released
// version is what produced a ticket ordering a bump to a version nobody had cut. OSV is more careful
// for the one of the five carrying a CVE, recording last_affected 2.11.1 with no fixed version event
// at all, only a fixed commit.
//
// `make check-vuln` is green over v2.11.1, and that is not a reachability verdict. govulncheck's
// database carries 18 entries for this module and not one lists any of the five as an alias, so the
// scanner has never heard of them, and a scanner says nothing about what its database omits.
//
// What makes the wait tolerable is the census, measured by hand precisely because the gate cannot
// measure it. Production is all in internal/report/xlsx.go and calls excelize.NewFile, the
// excelize.File type, excelize.CoordinatesToCellName and five methods: Close, GetSheetName,
// SetSheetName, WriteToBuffer and SetCellStr. That is five signatures to check at the next bump, not
// the four writers the paragraph above enumerates, which was a narrower claim than a census and gets
// read as one. GetShapes, CalcCellValue, GetEmbeddedObjects, MUNIT, BASE and REPT occur zero times
// in this tree, production and test alike; excelize.Open* occurs zero times in production and four
// times in internal/report/xlsx_test.go, every one of them over a workbook the test itself had just
// generated. All five advisories are about reading a third party's workbook or evaluating a formula.
// This tree writes.
//
// Two alternatives were rejected. Pinning master by pseudo-version would carry 28 unreleased commits
// into this dependency to close five defects nothing here reaches, the remedy being larger than the
// finding -- the same reasoning ADR 0024 used on 2026-10-20 to refuse a pseudo-version of this very
// module. A dated exception in .govulncheck-exceptions is not merely undesirable but impossible:
// vuln-exception-check refuses an exception for an identifier the scanner does not report, and that
// is all five of them.
//
// The wait ends on a measurement and never on a date: when v2.11.2 appears in the output of
// `go list -m -versions github.com/xuri/excelize/v2`. At that point the bump is ordinary, with those
// five signatures checked against it. If this tree ever starts reading a workbook it did not write,
// the census above stops holding and this decision inverts before any tag arrives.
require github.com/xuri/excelize/v2 v2.11.1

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
