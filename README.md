# PEART

**Pentest Execution And Reporting Tool.** Self-hosted, open source pentest execution and reporting
for security consultancies.

**User documentation: [peart.minima.net.br](https://peart.minima.net.br/).** The PEART handbook,
from installation and configuration to operation, daily use and security, in English at the root and
in Portuguese at [peart.minima.net.br/pt/](https://peart.minima.net.br/pt/). Its source is
`handbook/`.

> **Released versions, with binaries, checksums, SBOM and signature, are on the [releases
> page](https://github.com/mentesan/peart/releases).** To work on the code, start with `docs/`:
> architecture, data model, API contracts and the security policy are defined and versioned in this
> repository. Those engineering documents are written in Portuguese.

---

## The problem

Pentest reports are produced in a word processor. The content lives in loose files, the evidence
sits in parallel folders, equivalent findings are rewritten from scratch for every engagement,
retests become a spreadsheet, and the exact version the client received is lost. The cost shows up
as hours spent on formatting instead of analysis, as inconsistency between reports from the same
team, and as the inability to answer precisely what was delivered and when.

## The proposal

PEART separates content from presentation. The pentester records findings, evidence and test
coverage as structured data. The document is generated from a profile that decides what goes in and
in which format: the same set of findings produces the executive report, the full technical one, the
spreadsheet matrix and the retest report, without duplicating a single line of text.

The client reaches a read-only portal and follows published findings without waiting for the PDF.

## What it does

- Engagements with multiple assets, several adopted reference frameworks and one execution
  methodology
- Findings with annotated evidence, including redaction applied destructively
- Publication by revision: editing a delivered finding does not change what the client sees until
  republication, and the list of changed fields is computed, not typed
- Retest cycles with verification state derived, never hand-edited, and a retest summary as a PDF
  document of its own, freezing at generation the reference to the full report it summarises
- Test coverage with bulk fill by category
- Attack chains between findings
- Compliance mapping derived from the finding's CWE: NIST 800-53 rev5 controls and the LGPD/GDPR
  privacy nexus, through a curated and versioned crosswalk, with explicit exclusion of what does not
  apply
- A findings library reusable across engagements
- Generation in PDF, Markdown and XLSX, plus a content kit for manual assembly
- Read-only client portal
- Encrypted backup, integrity verification, and retention purge with key destruction
- A versioned public API, so that third parties can build their own interfaces

## How it works

Two Go binaries and a Python sidecar, with one SQLite file and one directory of files.

| Process | What it is | What it serves |
|---|---|---|
| `peart` | Go binary | The internal API at `/api/v1` and the pentester interface's files |
| `peart-portal` | Go binary | The portal API at `/portal/api/v1` and the client interface's files |
| `peart-render` | Python sidecar | PDF rendering, with no network route |

**The API is not a separate process**, and neither are the interfaces. Each binary exposes its own
HTTP API and serves, from the same address, the static files its interface carries through
`go:embed`. That interface runs in the browser and talks JSON to the API that delivered it.

Serving both from the same address is deliberate: it removes cross-origin requests, which makes CORS
unnecessary and allows a strict `SameSite` on the session cookie. Splitting the API into a third
process would cost another port and a reverse proxy without creating any trust boundary, because the
internal API and the pentester interface serve the same audience with the same authentication.

The trust boundary that matters is the other one: between `peart` and `peart-portal`. The portal is
exposed to the internet, opens the database read-only, never receives the encryption key, cannot see
the original evidence, and shares no handler at all with the internal application.

Anyone who wants to run only the API, with no interface, uses a flag rather than another binary.

For the full design, see `docs/security.md` and `docs/adr/0007-separacao-das-superficies-http.md`.

## Installation

There are two ways, and the choice is about what you want to run. A **released version** comes with
a compiled binary, checksums and a verifiable sigstore signature, and it is what a production
install uses: the artefacts are on the [releases page](https://github.com/mentesan/peart/releases),
and both the direct installation procedure and the signature verification one are in the handbook,
under [Direct install](https://peart.minima.net.br/installation/direct/) and [Verifying the
install](https://peart.minima.net.br/installation/verifying/). They are deliberately not repeated
here: the handbook owns that procedure, and two copies diverge.

What follows is the other way, from this repository, which is the primary supported path through
Docker Compose and also what you use to work on the code.

```
git clone https://github.com/mentesan/peart.git
cd peart
cp config.example.yaml config.yaml
cp .env.example .env               # set PEART_RENDER_TOKEN to the value of `openssl rand -hex 32`
mkdir -p secrets && touch secrets/master.key && sudo chown 65532:65532 secrets/master.key
docker compose up -d
```

The `chown` to 65532 is the unprivileged user built into the base image
(`distroless/static-debian12:nonroot`), the same one the `peart` and `peart-portal` processes run as:
without it the process cannot write the key it generates by itself on first boot, and without
pre-creating the file, Docker mounts an empty directory in its place instead of a file.

On first access the system requires creating the administrator, second factor enrolment included.
There is no default credential.

Installing on a machine without Docker is supported through the systemd units in `deploy/systemd/`,
which carry the renderer's network isolation. That isolation is not optional.

### Local development without Docker

For working on the code and testing changes interactively, without bringing up the full stack. This
is not a production path: it lacks the renderer network isolation that the systemd units carry, so
use `deploy/systemd/` for that.

```
cp config.example.yaml config.yaml
```

In `config.yaml`, adjust:

- `tls: false` and `accept_insecure_http: true`, since there is no local TLS and the alternative is
  refused by default (`docs/security.md`, section 11).
- `render.base_url: "http://127.0.0.1:8090"` (the default, `http://peart-render:8090`, only resolves
  inside the Compose network) and `render.work_root` to a real directory, for example `./data/work`.
- `render.token` to a generated value (`openssl rand -hex 32`), the same value that goes to the
  sidecar's `PEART_RENDER_TOKEN` below.

Every path in `config.yaml` has to exist before first boot, except the parent directory of
`master_key_path`:

```
mkdir -p secrets data/db data/evidence data/renditions data/reports data/logos data/avatars data/installation data/work
```

The local key lives at `./secrets/master.key`, never inside `./data`: point `master_key_path` there.
`./data/db/master.key`, or any other path inside `data/`, is refused at boot, because of
docs/security.md section 7.3: the master key cannot sit in the same backup as the data.

The rendering sidecar (`render/app.py`), in a terminal of its own. On macOS, WeasyPrint needs Pango
first (`brew install pango`). The Linux package names are deliberately not here: the handbook's
[Prerequisites](https://peart.minima.net.br/installation/prerequisites/) page carries the tested set,
the one `render/Dockerfile` installs, and a copy here would be a fourth place to forget a library in:

```
cd render
python3 -m venv .venv
source .venv/bin/activate
pip install --require-hashes -r requirements.txt

PEART_RENDER_TOKEN="<the same value as render.token above>" \
PEART_RENDER_WORK="$(cd ../data/work && pwd)" \
python3 app.py
```

Database and binaries, each in its own terminal:

```
make migrate
make seed        # optional: fills a complete fictional engagement
make run         # internal surface, :8080 by default
make run-portal  # portal surface, :8081 by default, optional
```

The first access to `make run` requires creating the administrator with TOTP, just like the Docker
install. Restarting `make run` after a `git pull` that brought a new migration requires running
`make migrate` again first: the process refuses to start against an outdated database.

The master encryption key sits outside the data volume on purpose, so that it never lands in the same
backup. On a Docker install it is the `secrets/master.key` file already on the host, created by the
`touch` above (a bind mount, not a container-only volume); on a systemd install it is the
`master_key_path` from `config.yaml`. As soon as the first administrator is created, export a
readable copy of the value and keep it somewhere separate from the data backup:

```
docker compose exec peart export-key -key /etc/peart/master.key -confirm
```

Losing it means losing all evidence, with no recovery.

Key rotation is out of scope for v1. No command rotates the master identity or an engagement's
identity: rotating would require decrypting and re-encrypting every piece of material already
encrypted to the old key, and that path is not implemented. The operational consequence is that an
exposed key cannot be swapped, material encrypted to it stays readable by whoever holds the copy, and
the only operation PEART offers over an engagement's key is destroying it, through the retention
purge, which makes that material unreadable to everyone, the consultancy included.

## Security

PEART stores the consolidated list of a consultancy's clients' still-unfixed vulnerabilities, with
exploitation steps and evidence that frequently contains credentials. Part of that is exposed to the
internet by product decision, since the client reaches the portal.

`docs/security.md` is normative and describes the threat model, the trust boundaries, hostile content
handling and the key model. It also states explicitly **what is not protected**, because a declared
limitation is worth more than a vague promise. In short: the database is in cleartext, the system does
not defend against the host operator or the installation's administrator, and disk encryption on the
host is recommended and cannot be substituted by the application.

To report a vulnerability, see `SECURITY.md`. Reports are not discussed in a public issue before a
fix exists.

## Documentation

The table below is this repository's engineering documentation: contracts, invariants and decisions.
It is written in Portuguese. User documentation is not here; it is the handbook published at
[peart.minima.net.br](https://peart.minima.net.br/).

| Document | Contents |
|---|---|
| `docs/prd.md` | What the product does, for whom, with acceptance criteria |
| `docs/security.md` | Normative. Threat model and security requirements |
| `docs/security-verification.md` | Traceability: every security requirement to the test that enforces it, or to the declared gap |
| `docs/data-model.md` | Invariants, state machines and deletion semantics |
| `docs/ux-flows.md` | Historical: critical flows as they were designed for v1 |
| `docs/adr/` | Why each architecture decision was taken |
| `api/openapi.yaml` | The internal API contract |
| `api/openapi-portal.yaml` | The portal API contract |
| `migrations/` | The schema, which is the source of truth about the data |
| `CLAUDE.md` | Conventions, invariants and known traps |

## Contributing

Contributions are welcome. Read `CONTRIBUTING.md`: every commit needs `Signed-off-by` (DCO), and
changes to authentication, authorization, upload, encryption or rendering require a test that
demonstrates the security property is preserved.

Before proposing a change to an architecture decision, read the matching ADR. If the change holds up,
it comes with a new ADR that supersedes the previous one.

## License

PEART is licensed in two layers.

The **source code** is under the **GNU Affero General Public License v3.0 only (AGPL-3.0-only)**; see
`LICENSE` and `NOTICE`. Distributing, or making available over a network, a modified version requires
offering the corresponding source under the same license. The AGPL does not prevent commercial use,
SaaS of an unmodified version, paid consulting or independent reimplementation.

The **content** in `catalogs/` (frameworks, techniques and methodologies) is under
**CC-BY-SA-4.0**; see `catalogs/LICENSE-CATALOGS` and `licenses/CC-BY-SA-4.0.txt`. Part of it is
derived from OWASP WSTG 4.2 and OWASP ASVS 5.0 (both CC-BY-SA-4.0) and references MITRE CWE
identifiers. The crosswalks in `catalogs/crosswalks/` are original work by the project under
**CC-BY-4.0**, deliberately more permissive.

"PEART" is a trademark of the PEART Authors; the licenses above grant no trademark rights.
