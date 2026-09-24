# Verifying the install

## The binaries

```
peart version
peart-portal version
```

## Release signatures

Every release signs its checksum manifest and its SBOM keyless with cosign, published to the public
Sigstore transparency log. There is no public key to fetch; the identity is the release workflow. Verify
the manifest:

```
cosign verify-blob \
  --certificate-identity-regexp 'https://github.com/mentesan/peart/.*' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --signature checksums.txt.sig --certificate checksums.txt.pem \
  checksums.txt
```

Then check the binaries against the verified manifest:

```
sha256sum --check --ignore-missing checksums.txt
```

The SBOM is signed the same way; verify `sbom.json` with its `sbom.json.sig` and `sbom.json.pem`.

## The container image

The image is signed by its content digest, not by a movable tag:

```
cosign verify \
  --certificate-identity-regexp 'https://github.com/mentesan/peart/.*' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  ghcr.io/mentesan/peart@<digest>
```

## The software bill of materials

The release SBOM is a CycloneDX document listing every Go module and every vendored front-end package.
Read it to see exactly what a given release is built from; [Development-lifecycle
security](../security/sdlc.md) explains how it is produced.

## The render sidecar got the socket (bare metal)

The sidecar runs with no network of its own, and is reachable because `peart-render.socket` opens the
port outside that isolation and hands the listening descriptor over. Three steps say whether the handover
happened, and each proves a different thing.

```
systemctl status peart-render.socket
```

The socket is active and listening on `127.0.0.1:8090`. That is the half that opens the port. Seeing
`peart-render.service` inactive here is expected, not a fault: it starts on the first connection.

```
journalctl -u peart-render
```

After the first report generation -- or after the health check the internal surface makes when it starts,
which is itself the first connection -- the log carries:

```
peart-render listening on the socket systemd passed (127.0.0.1:8090)
```

That sentence, and no other, is what proves the descriptor was inherited. If you instead see
`peart-render listening on 127.0.0.1:8090`, with no mention of the socket, the service opened the port
by itself inside its own network namespace, and nothing outside will ever reach it. The fix is to enable
the socket and stop enabling the service: [Running as a service](service.md) has the commands, and
[Upgrading](upgrading.md#the-render-sidecar-now-starts-through-a-socket) has the `disable` an existing
install also needs.

If the service does start, the right line appears, and the connection still does not complete, what is
left is the address filter reaching the inherited socket. **Do not remove `IPAddressDeny=any` or
`PrivateNetwork=yes`**: that is the isolation the renderer exists behind. Report the case instead -- it is
a design decision to make, not an install to patch.

### A sidecar warning right after boot

With socket activation the service starts on the first connection, and Python with WeasyPrint takes a few
seconds to come up. The check the internal surface makes at startup is best effort and not fatal -- a
sidecar not yet reachable must not refuse every other route the process serves -- and it is made again,
lazily, the first time a report is really generated. So a "sidecar not verified" warning in the first
moments after boot resolves itself, and needs no action.

## The install is working when

The internal surface answers on its port behind the proxy, first access prompts you to create the
administrator and enrol TOTP, and a generated report renders through the sidecar. If report generation
fails on a bare-metal install, the first thing to check is [whether the sidecar got the
socket](#the-render-sidecar-got-the-socket-bare-metal); after that, that the sidecar is up and that its
token matches on both sides.
