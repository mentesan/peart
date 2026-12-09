# Contributing to PEART

Thanks for your interest. This document is short on purpose.

## Before writing code

Read `CLAUDE.md`, which summarises conventions, invariants and known traps. If your change touches
user input, files, authentication, authorization or document generation, read `docs/security.md` too,
which is normative. Both are written in Portuguese, as is everything under `docs/`.

If the change contradicts a decision recorded in `docs/adr/`, it has to come with a new ADR that
supersedes the previous one, with the reason. We do not edit an accepted ADR: the record of why
people thought differently is part of the value.

For a large change, open an issue first. It is frustrating for everyone to review a thousand-line PR
whose direction will not be accepted.

## Dev environment

`golangci-lint` and `govulncheck` (`go install golang.org/x/vuln/cmd/govulncheck@latest`) have to be
on PATH for `make lint`, `make vuln` and `make check` to pass for real. Both are prebuilt binaries
carrying their own `go/types`; if the `go` on your machine's PATH is a *minor* newer than theirs,
they hang analysing that version's GOROOT instead of simply running. That is why `lint` and `vuln`
force `GOTOOLCHAIN` to the exact value of the `toolchain` line in `go.mod` (see that line's comment
for the full story). `golangci-lint` additionally has to be exactly the version pinned in
`.golangci-lint-version` (2.12.2 today), the file that both the `Makefile` and CI's `go` job read,
rather than one of them extracting the value from the other: a different version can enable or
disable whole linters that CI does not run, or the reverse, leaving a green local `make lint` saying
nothing about agreement with CI. Each of those targets asks only for the tool it uses: `lint` depends
on `lint-tool-check`, `vuln` depends on `vuln-tool-check`, and both depend on `toolchain-pin-check`,
which is the common half. `vuln-python` asks for the third tool, `pip-audit`
(`pipx install pip-audit`), through `vuln-python-tool-check`, which needs no toolchain pin: it is a
Python program reading `render/requirements.txt`, and it analyses no GOROOT. It is deliberately
unpinned, for the reason `govulncheck` is, and the reason is written in the preflight itself. They
fail loudly, with instructions, if the pinned toolchain does not resolve, if `golangci-lint` is at the
wrong version, or if the target's tool is missing, rather than letting the gate simply not run, or run
against the wrong target, in silence. On a development machine all five are installed, and then
`make toolchain-check` runs the five preflights at once: that is what is worth running before you
start. What it asks for is every tool the gate needs installed, which is also the rule for the sixth
one. It counted two until `vuln-python` joined `check-vuln`, and three until `gitleaks` and
`openapi-spec-validator` joined it; each time the gate needed more tools than this target vouched
for, the answer it gave a newcomer was a green followed by a red from the next command.

The last two of the five are `gitleaks`, which the `secrets` target uses inside `check-go`, and
`openapi-spec-validator` (`pip install openapi-spec-validator`), which the `spec` target uses inside
`check-spec`. Each has its own preflight, `secrets-tool-check` and `spec-tool-check`, which refuses
and names the install command, and each target still asks only for the tool it uses. Neither
preflight depends on `toolchain-pin-check`, and neither does `vuln-python-tool-check`: `gitleaks`
reads files, the validator and `pip-audit` are Python, and none of the three analyses a GOROOT, which
is the only reason the toolchain pin exists. That is true and worth knowing, and it is no longer what
decides who is in the group: what `toolchain-check` groups is every tool the gate needs installed.

`gitleaks` has a pin of its own, which is a different thing: it has to be exactly the version in
`.gitleaks-version` (8.30.1 today), installed with `go install
github.com/zricethezav/gitleaks/v8@v8.30.1`. The reason is the same as `golangci-lint`'s, and it is
stated in the classification the `Makefile` makes: secret detection is a moved-to-code check, which
only changes result when the code changes, and at `@latest` it also changed when the tool did.
`secrets-tool-check` compares the installed version against the file's and refuses on divergence,
reading the version out of the binary's Go build info, because `gitleaks version` reports no usable
number for a build made by `go install`. The one that keeps `govulncheck` at `@latest` on purpose is
the `vuln` target, and that exception is declared in `.go-install-pin-exceptions` with its reason
written down, where `go-install-pin-guard` reads it.

The rendering sidecar's tests run with `make check-render`, which creates `.venv-render` from
`render/requirements-test.txt` the first time and afterwards only runs `pytest`. Python 3 with `venv`
is enough: WeasyPrint deliberately stays out of that venv, because `render/app.py` only touches it
inside functions and the test replaces it with a double, so you need neither cairo nor pango to run
the gate. If `python3` is missing, the target fails saying so and what to install, rather than
passing without having run.

The handbook has a group of its own, `check-docs`, which builds the site with mkdocs pinned in
`.venv-docs` and checks both of its languages. It is part of `check`, so a broken page or a dead link
fails the gate like anything else, and the first run creates that venv.

If you want a local Compose override, do not name it `compose.override.yaml` or any of the other
three names Compose merges by itself (`compose.override.yml`, `docker-compose.override.yaml`,
`docker-compose.override.yml`): `deployment-isolation-guard` refuses those four, because a file that
enters the project with no flag and no mention in `compose.yaml` changes the services the check has
just read. Give it any other name and pass it explicitly,
`docker compose -f compose.yaml -f local.yaml up`, which is the form Compose itself supports and the
only one where what you run is written on the command line.

## DCO

Every commit needs `Signed-off-by`, which you get with `git commit -s`. That is the Developer
Certificate of Origin: you state that you have the right to contribute that code under the project's
license. We do not use a CLA.

CI verifies the sign-off on every commit of the PR.

## Code standards

Idiomatic Go, formatted with `gofmt` and `goimports`, 120-column limit. Comments in English, direct,
explaining the why and not the how. Every exported function, type and constant carries a doc comment
in a complete sentence.

Table tests for logic with more than one path, covering success and failure. Test structure parallel
to the code's.

There is no `util`, `common` or `helpers` package. If something has no place, the name of the place
has not been found yet.

A new dependency requires justification in the PR. In a security product, dependency surface is
attack surface.

## Before opening the PR

Run `make check`, but its green is not the same as CI's green. It covers fmt, line-length, `go vet`,
lint, JS syntax, secrets, `govulncheck`, spec validation and diff, the portal and vendor contract
guards, the handbook build, the full test suite (browser included) and i18n-check. It does not cover
three jobs only CI runs: `dco` (the `Signed-off-by` on each commit of the PR, so a `git commit`
without `-s` only shows up there), `schema` (applies the migrations, all of them, to a clean database,
end to end; `make check` only compares nullability against what the migration already produced, and
never applies one) and `render` (builds the Python sidecar and checks the minimum WeasyPrint pin). A
green `make check` is the fast filter before opening the PR, not a substitute for waiting on CI
itself. The full checklist is at the end of `CLAUDE.md`.

Two accepted seams in that parity, not bugs, worth keeping in mind. Local `govulncheck` runs under
the exact toolchain `go.mod` pins (the `toolchain` line's comment has the full story), while CI's
`setup-go` floats to the newest available 1.26.x patch. They agree today; if they diverge, `make
vuln` goes red first, and the repair is to raise the pin, not to silence the gate. And CI's browser
job has a bounded retry: a test that fails a minority of the time can pass on the retry, so a green
CI does not always mean "no browser regression", only "did not reproduce in three attempts". It is
worth reading the retry logs now and then rather than trusting them blindly.

`spec` validates both OpenAPI files and runs `spec-diff`, but that route-versus-contract diff is not
`-strict`: a route declared in the spec and never registered in the code passes, with a warning only.
Only the nullability half (contract against the schema the migration produces) always fails. It is
not strict parity between contract and implementation.

A change to a route comes with an update to the matching spec in `api/`. A migration that changes an
invariant or a state machine comes with an update to `docs/data-model.md`.

A new field in `api/openapi-portal.yaml` has to go into `api/portal-field-allowlist.txt` as well, in
the same PR: `make portal-guard` refuses any field name from the portal contract that is not in that
reviewed list, on purpose. It is a fail-closed security boundary, not an optional checklist. `make
portal-allowlist` lists the fields the contract declares today, so you can compare against the file
before editing.

Every new output context has to appear in the escaping table of `docs/security.md`, section 4.2, and
have a test against the corpus in `testdata/payloads/`.

## How a change lands in `main`

Whoever has write access to the repository pushes directly. Whoever does not contributes through a
fork and a pull request, which is the path of any external contribution.

The whole gate runs on the pull request, including when it comes from a fork. The five workflows in
`.github/workflows/` declare `permissions: contents: read` at the top, none uses
`pull_request_target`, and the only one that elevates privilege is the release workflow, per job and
with the reason written on the line. Which means: a fork's PR runs everything and receives no secret
from the repository.

Before the merge, two things: a green CI and `Signed-off-by` on every commit. The `dco` job runs both
on the pull request and on the push to `main`, deliberately, and not only on the first. A local `make
check` is the fast filter, not a substitute for waiting on CI, for the reason in the previous section.

Review and merge belong to the maintainer. What makes a PR easy to accept is what is already written
above: one thing per scope, a green gate before opening, the why in the commit body, and a new ADR
when the change contradicts an accepted one.

The long version is in the handbook, under `handbook/contributing/how-changes-land.md`: what a fork's
PR gets and what it does not, why direct push is not a private door, and what changes the day someone
turns on required checks in branch protection.

## Reporting a vulnerability

Do not open a public issue. See `SECURITY.md`.

## Translations

Language catalogues live in `locales/`. A new language is a PR with the translated file. A missing
key falls back to English, so a partial translation is accepted and better than none: `make
i18n-check` only warns about the gap, and does not fail, for a language that is not yet in
`locales/COMPLETE`.

`locales/COMPLETE` lists the languages that have reached full parity with `en.json` and promised not
to regress: once your language reaches 100%, add it there in the same PR that closes the last gap.
From then on `make i18n-check` fails the build if a new key in `en.json` is left without a matching
translation, instead of only warning.

We translate the interface, not the report content the pentester writes.
