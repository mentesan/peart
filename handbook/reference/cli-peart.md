# peart CLI

`peart` is the internal-surface binary. Each subcommand takes its own flags; run `peart <command> -h` for
the exact flags of any one. The commands an operator uses regularly are grouped first.

## Running and upgrading

| Command | What it does |
|---|---|
| `serve` | Run the internal surface. Reads `--config` (default `/etc/peart/config.yaml`). |
| `migrate` | Apply every pending migration, or none, and then import the bundled techniques and methodologies. Safe to run again. Takes `--config` or `--db`. |
| `version` | Print the version. |

The serving process checks the schema version at startup and refuses to run against an outdated database;
migrating is the explicit, separate `migrate` step (see [Upgrading](../installation/upgrading.md)).

## Data and keys

| Command | What it does |
|---|---|
| `backup` | Write one encrypted backup artifact. Requires the master key (`-key`, or `master_key_path` in `-config`); `-out` is required. Refuses to include the master key in the artifact. |
| `backup-roundtrip` | Verify a full backup-and-restore cycle, so you can confirm backups are recoverable. |
| `export-key` | Export a readable copy of the master key (`-key`, `-confirm`). Keep it separate from the data backup. |
| `fsck` | Check data consistency. |

## Accounts

| Command | What it does |
|---|---|
| `user` | Administer accounts (invite, reset). Issues a single-use enrollment link built from the surface's configured `public_url`; without it, prints the raw token with an instruction rather than a fabricated host. |

## Configuration and development

| Command | What it does |
|---|---|
| `config` | Validate and inspect the configuration. |
| `seed` | Populate a demo engagement. Development only; does not touch internal accounts or TOTP. |

The remaining subcommands (`spec-diff`, `portal-fieldcheck`, `sbom-merge-frontend`, `i18n-check`, `js-syntax`) are development
and CI helpers, invoked by the `make` targets rather than by an operator; see
[Development-lifecycle security](../security/sdlc.md) for what they gate.
