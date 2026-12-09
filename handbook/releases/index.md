# Releases

## How a release is built

A release is cut from a version tag (`vMAJOR.MINOR.PATCH`). The tagged commit has already passed CI, so the
release workflow does not repeat the test suite; it builds the cross-compiled, pure-Go binaries for
`linux/amd64` and `linux/arm64`, produces a CycloneDX SBOM covering the Go modules and the vendored
front-end, checksums every artifact, and signs the checksum manifest, the SBOM and the container image
keyless with cosign. The image is signed by its content digest, not by a movable tag.

Everything you need to verify a download is in [Verifying the install](../installation/verifying.md).

One step of a release is not automated, deliberately: **this documentation site is republished by
hand, from the release tag.** Automating it would mean keeping a publishing credential within reach
of third-party code on every release, which is a larger risk than a site that lags. So the lag is
detected rather than prevented. Every page of this site carries, in its footer, the point of the
history it was built from, and the same values are served machine-readably at
`/version.json`; a scheduled check in the repository reads that file daily and fails
when it does not name the latest release. If the footer below shows something other than the release
you installed, this site is ahead of or behind your copy, and the repository already knows.

## Versioning

PEART follows semantic versioning: the major number changes on a breaking change, the minor on a
backward-compatible feature, the patch on a fix. A pre-release version carries a suffix (for example
`v1.2.0-rc1`), is published as a pre-release on GitHub, and never becomes the `latest` tag a fresh install
pulls.

## Supported versions

Keep your installation on the latest released version. That is the operational instruction this page
owes you, and it is the whole of what this page says on the subject.

Which versions a security fix reaches, and how a dependency's vulnerability is handled, are policy, and
the policy has one home: the repository's [security policy](https://github.com/mentesan/peart/security/policy).
It is not restated here, so that it cannot come to say two things. To report a vulnerability, see
[Reporting a vulnerability](../security/disclosure.md).

## Changelog

The [changelog](changelog.md) records what changed between versions.
