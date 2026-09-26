# TLS and reverse proxy

PEART's own HTTP servers never terminate TLS. A deployment sits behind a reverse proxy that terminates
TLS in front of the two surfaces and forwards to their loopback ports. Setting `tls: true` in the
configuration tells PEART it is behind such a proxy and turns on the Strict-Transport-Security header.

## The two surfaces

The reverse proxy fronts two independent surfaces, ideally on two hostnames:

- the internal surface (`peart`) on `:8080`, reachable only from the consultancy's restricted network
  or VPN,
- the portal (`peart-portal`) on `:8081`, reachable by the client over the internet.

Keeping them on separate hostnames (and separate exposure) matches the trust boundary the architecture
is built on: the internal surface should not be reachable from where the client reaches the portal.

## `tls` is one switch for both surfaces

`tls` is a single, deployment-wide setting, not a per-surface one. Turning it on says "this deployment
sits behind something that terminates TLS", and it applies to the internal surface and to the portal
alike: both send Strict-Transport-Security, and each `public_url` you set has to be `https`. There is no
way to front the portal with TLS and leave the internal surface on plain HTTP, and that is deliberate:
the internal surface carries the unpublished findings, which is the more sensitive half of the system.

## A tunnel is a valid front, for the portal

The proxy does not have to be a host you run. A tunnel that terminates TLS at an edge provider and reaches
the loopback port from inside (a Cloudflare tunnel, for instance) is a legitimate front for the **portal**:
the client reaches an edge over HTTPS, and the host needs no inbound port open at all. Set `tls: true` and
the portal's `public_url` to the public hostname, exactly as with a local proxy.

Do not tunnel the internal surface the same way. Publishing it to the internet, by tunnel or by open
port, moves the pentester's surface to where the client's browser reaches the portal, which is the one
boundary the two-process architecture exists to keep. Reach the internal surface over the consultancy's
VPN or restricted network instead.

With `tls: true` both surfaces sit behind a terminator, and the internal one's is local -- nginx or Caddy
on the host itself, reachable only from the restricted network.

## Example: a reverse proxy

A minimal reverse proxy terminates TLS and forwards to the loopback port. With Caddy:

```
portal.example.com {
    reverse_proxy 127.0.0.1:8081
}
internal.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

Caddy obtains and renews certificates on its own. With nginx, terminate TLS in a `server` block per
hostname and `proxy_pass` to `127.0.0.1:8081` and `127.0.0.1:8080`.

PEART does not learn from the request that TLS was terminated in front of it, and that is deliberate: a
forwarded header is client-supplied, and a process that took its own security posture from one would hand
an attacker the switch. `tls: true` in the configuration is the whole of it, and it is what makes session
cookies `Secure` and sends HSTS. So forward `Host` and whatever your proxy needs for its own logs, and
know that `X-Forwarded-Proto` is not read: HTTPS at the edge with `tls: false` behind it produces
non-secure cookies over a connection that looks encrypted, which is the one combination worth checking
after you change a proxy.

## An internal hostname that only resolves on the VPN

The example above assumes both names are reachable from the public internet, which is how Caddy obtains
certificates for them on its own. An internal hostname that resolves only on the consultancy's VPN cannot
answer an ACME HTTP challenge, because the certificate authority has no route to it: either issue that
name's certificate through a DNS challenge, or use a wildcard you already hold for the internal zone and
point the proxy at the files. Nothing else about the internal surface changes, and in particular it still
listens on loopback only and is still reached through a terminator on the restricted network.

## Running without TLS

`tls: false` refuses to start unless `accept_insecure_http: true` is also set. That combination exists
for a deliberate plain-HTTP deployment (a closed lab, a local test), never as an accidental default. Do
not run a real deployment that way; put the proxy in front and set `tls: true`.
