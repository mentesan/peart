# Host hardening

PEART defends its own surfaces, but some controls are the host's and cannot be imposed by the application.
These are the ones the operator owns.

## Full-disk encryption for the database

The database is cleartext by design (see [Encryption](../security/encryption.md)). Full-disk encryption on
the host, LUKS, is the recommended and documented control for the database at rest. It is the operator's
responsibility, because it is a host-level control, and it is the compensating control the whole
cleartext-database decision rests on. If you take one hardening step, take this one.

## Network exposure

The two surfaces have different exposure by design, and the host should enforce it. The portal
(`peart-portal`) is reachable by the client over the internet; the internal surface (`peart`) should be
reachable only from the consultancy's restricted network or VPN, never from where the client reaches the
portal. Both bind to loopback and sit behind a TLS-terminating reverse proxy, so the firewall and the proxy
are what actually decide who reaches which surface.

## The rendering sidecar's isolation

The renderer processes HTML derived from hostile content and must not reach the internet or the cloud
metadata endpoint. On systemd this is `PrivateNetwork=yes` and `IPAddressDeny=any` in
`peart-render.service`; in the container path it is the `internal` network with no route out. This is a
requirement, not a tuning knob, and removing it silently reopens a server-side request forgery surface. Do
not relax it.

## Key file and permissions

The master key lives outside the data directory, mode `0600`, owned by the running user, so a backup of the
data can never contain it. Keep it that way, and keep the exported copy (see
[Backup and restore](backup-restore.md)) somewhere separate from the data backup. A key in the same place
as the data it protects makes the encryption theatre.
