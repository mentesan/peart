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

## Example: a reverse proxy

A minimal reverse proxy terminates TLS and forwards to the loopback port, passing the client's protocol
so PEART knows the request arrived over HTTPS. With Caddy:

```
portal.example.com {
    reverse_proxy 127.0.0.1:8081
}
internal.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

Caddy obtains and renews certificates on its own. With nginx, terminate TLS in a `server` block per
hostname and `proxy_pass` to `127.0.0.1:8081` and `127.0.0.1:8080`, forwarding the usual
`X-Forwarded-Proto` and `Host` headers.

## Running without TLS

`tls: false` refuses to start unless `accept_insecure_http: true` is also set. That combination exists
for a deliberate plain-HTTP deployment (a closed lab, a local test), never as an accidental default. Do
not run a real deployment that way; put the proxy in front and set `tls: true`.
