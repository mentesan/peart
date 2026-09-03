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

## The install is working when

The internal surface answers on its port behind the proxy, first access prompts you to create the
administrator and enrol TOTP, and a generated report renders through the sidecar. If report generation
fails, check that the rendering sidecar is up and that its token matches on both sides.
