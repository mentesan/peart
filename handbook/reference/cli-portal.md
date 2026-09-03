# peart-portal CLI

`peart-portal` is the client-facing portal binary, kept separate from `peart` on purpose: it is a
different process with a different entrypoint, so the internet-facing surface can never reach an internal
handler even by accident.

| Command | What it does |
|---|---|
| `serve` | Run the portal. Reads the same `--config` file as `peart` (default `/etc/peart/config.yaml`), but each binary reads only its own section of it. |
| `version` | Print the version. |

The portal opens the database read-only through its connection string, holds no master key, and has no
access to the evidence directory. It serves only released reports and their renditions, scoped to the
client the account belongs to. It has no data or key subcommands, because it is not the surface that owns
them; backup, key export and migration all run from `peart`.
