# Prerequisites and platforms

## Platform

PEART targets Linux. The binaries are static, pure-Go and cross-compiled for `linux/amd64` and
`linux/arm64`, so they run without a runtime to install. macOS and the BSDs work for local development;
a production deployment is Linux, because the sidecar isolation and the systemd hardening described here
are Linux mechanisms.

## System users

A direct install uses three distinct system users, one per process, so filesystem permissions are a
second line behind the architectural boundaries:

- `peart` for the internal surface,
- `peart-portal` for the portal, a separate user that never reads the evidence directory or the key,
- `peart-render` for the rendering sidecar.

## Directories

The data lives under `/var/lib/peart` (database, evidence, renditions, reports, and the shared work
directory the renderer uses). Configuration lives under `/etc/peart`. The master key lives at
`/etc/peart/master.key`, **outside** the data directory on purpose, so a backup of the data can never
contain it. The [configuration page](configuration.md) lists every path.

## The rendering sidecar

The sidecar runs WeasyPrint under Python. It needs Python 3 and WeasyPrint's own native dependency,
Pango (on Debian and Ubuntu the packages are along the lines of `libpango-1.0-0` and
`libpangocairo-1.0-0`; confirm the exact names for your distribution). The container image bundles all
of this, so the container path needs none of it on the host.

## A reverse proxy for TLS

PEART's own HTTP servers do not terminate TLS. A production deployment sits behind a reverse proxy that
terminates TLS in front of the two surfaces; the [TLS page](tls.md) covers this. Have a proxy (nginx,
Caddy, or an edge like Cloudflare) available.
