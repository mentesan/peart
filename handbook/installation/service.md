# Running as a service (systemd)

A bare-metal install runs the three processes as systemd services. The units are in `deploy/systemd/`:
`peart.service`, `peart-portal.service` and `peart-render.service`. Install them, then set the
per-service environment files under `/etc/peart` (`peart.env`, `portal.env`, `render.env`).

`peart-render.service` runs `/opt/peart/render/.venv/bin/python /opt/peart/render/app.py`, so the
sidecar has to be in place before you enable it. The steps are in
[Direct install](direct.md#installing-the-rendering-sidecar-bare-metal).

```
sudo cp deploy/systemd/*.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now peart-render.service
sudo systemctl enable --now peart.service
sudo systemctl enable --now peart-portal.service
```

`peart.service` declares `Wants=peart-render.service`, so the renderer comes up with the internal
surface. Each unit runs as its own user (`peart`, `peart-portal`, `peart-render`) and carries the
standard systemd hardening (`NoNewPrivileges`, `ProtectSystem=strict`, `PrivateTmp`, a
`@system-service` syscall filter, and so on).

## The renderer's network isolation is not optional

`peart-render.service` carries two directives that are the bare-metal equivalent of the `internal: true`
network in the container path:

```
PrivateNetwork=yes
IPAddressDeny=any
```

The renderer processes HTML derived from hostile content, and it must not be able to reach the internet
or the cloud metadata endpoint. Removing either directive silently reopens a server-side request forgery
surface. This is the third defence layer of the rendering pipeline, and it is a requirement, not a
tuning knob. The renderer also runs with `MemoryDenyWriteExecute=yes`.

## What each unit is allowed to touch

The units encode the trust boundaries as filesystem permissions:

- `peart.service` has `ReadWritePaths=/var/lib/peart` (database, evidence, renditions, reports, work).
- `peart-portal.service` has `ReadWritePaths=/var/lib/peart/db` only. It needs write access to the
  database directory purely because SQLite in WAL mode writes companion files for readers; read-only
  enforcement is the `mode=ro` connection string, not the filesystem. It never gets the evidence
  directory or the key.
- `peart-render.service` works out of `/var/lib/peart/work` and reads the token from its environment.

The master key is read-only and lives outside `/var/lib/peart`, so a backup of the data directory can
never contain it.
