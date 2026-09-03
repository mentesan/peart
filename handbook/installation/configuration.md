# First run and configuration

Both `peart` and `peart-portal` read the same configuration file, `/etc/peart/config.yaml`. Copy it
from the shipped example and edit it; the example does not run as-is.

```
sudo install -d -m 0755 /etc/peart
sudo cp config.example.yaml /etc/peart/config.yaml
sudo chmod 0600 /etc/peart/config.yaml
```

The example is deliberately refused by the configuration validator: the rendering token is a
`CHANGE_ME` placeholder, and there is no default it could silently fall back to. You have to set a real
value.

## Paths

Every path below must already exist and be writable by the `peart` user, except the parent directory of
`master_key_path`, which PEART creates the key in on first boot if it is not there.

```yaml
db_path: /var/lib/peart/db/peart.db
master_key_path: /etc/peart/master.key
evidence_root: /var/lib/peart/evidence
rendition_root: /var/lib/peart/renditions
report_root: /var/lib/peart/reports
logo_root: /var/lib/peart/logos
avatar_root: /var/lib/peart/avatars
installation_root: /var/lib/peart/installation
```

`master_key_path` must never equal, or sit inside, any of the data roots. Boot refuses a configuration
that puts it there, because the key must never end up in the same backup as the data it protects.

## Listen addresses

```yaml
internal:
  listen_addr: ":8080"
portal:
  listen_addr: ":8081"
```

Each binary reads only its own section.

## TLS

```yaml
tls: true
accept_insecure_http: false
```

`tls: true` means the deployment sits behind a reverse proxy that terminates TLS, and it turns on the
Strict-Transport-Security header. Leaving it `false` refuses to start unless `accept_insecure_http` is
also `true`, so a plain-HTTP deployment is always an explicit decision. See [TLS and reverse
proxy](tls.md).

## The rendering sidecar

For a systemd or bare-metal install, point the renderer at the loopback address and the local work
directory, and set a real shared token:

```yaml
render:
  base_url: "http://127.0.0.1:8090"
  token: "…"          # openssl rand -hex 32, and the same value in the sidecar's environment
  work_root: /var/lib/peart/work
  timeout: 60s
```

The token is the shared secret the sidecar checks on every request; generate it with
`openssl rand -hex 32` and set the same value here and in the sidecar's `PEART_RENDER_TOKEN`. The
compose defaults (`http://peart-render:8090`, `/work`) only resolve inside the container network.

## Sessions

```yaml
session:
  inactivity_timeout: 1h
  absolute_timeout: 12h
```

Both may be omitted, in which case they fall back to one hour of inactivity and twelve hours absolute.
The inactivity timeout cannot exceed a fixed maximum of four hours.

## First access

With the configuration in place, start the services (see [Running as a service](service.md)). On first
boot PEART generates the master key at `master_key_path`. The first access to the internal surface
requires creating the administrator and enrolling TOTP; there is no default credential.
