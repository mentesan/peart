# Upgrading

Database schema changes are forward-only migrations, and the process **refuses to start against an
outdated database** rather than migrating silently at boot. So an upgrade is always: get the new version,
run the migration, restart. Back up first.

## Back up first

```
peart backup -config /etc/peart/config.yaml -out /path/to/pre-upgrade-artifact
```

The artifact is encrypted and excludes the master key (see [Data directory and
backups](data-and-backups.md)).

## Run the migration

`peart migrate` applies every pending migration, or none: it never leaves the database half-migrated, so
it is always safe to run again. It creates the database if it does not exist and does not mutate anything
at boot on its own; migrating is an explicit step.

Bare-metal / systemd:

```
sudo systemctl stop peart peart-portal
sudo -u peart peart migrate --config /etc/peart/config.yaml
sudo systemctl start peart-render peart peart-portal
```

Container:

```
docker compose pull
docker compose run --rm peart migrate
docker compose up -d
```

## Why the process refuses an outdated database

The internal surface checks the schema version at startup and refuses to run if the database is behind,
instead of migrating on its own. This is deliberate: an automatic migration at boot is the kind of step
that silently changes data on a restart nobody meant as an upgrade. Making the migration an explicit,
separately-run command keeps the restart predictable and lets the backup happen first.

## The render sidecar now starts through a socket

Bare-metal installs only; the container path is unaffected. The sidecar is started by
`peart-render.socket`, which opens `127.0.0.1:8090` on the host and hands the listening socket to a
service that still has no network of its own. Enable the socket and stop enabling the service:

```
sudo cp deploy/systemd/*.service deploy/systemd/*.socket /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl disable peart-render.service
sudo systemctl enable --now peart-render.socket
```

The `disable` matters as much as the rest: a service still enabled on its own starts without the socket,
binds its private loopback, and is unreachable again.

If you worked around the unreachable sidecar with a drop-in that set `PrivateNetwork=no` and
`IPAddressAllow=localhost`, remove it in the same pass with `sudo systemctl revert
peart-render.service`. Until you do, the process that parses HTML derived from hostile content can still
reach every service on the host's loopback, the internal PEART API included.

## After upgrading

Confirm the services are healthy (for the container path, `docker compose ps` should show
`peart-render` as `Up (healthy)` before report generation works), and that a report still renders through
the sidecar.
