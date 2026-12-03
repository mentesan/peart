// SPDX-License-Identifier: AGPL-3.0-only

// Package releasepublish proves the decision scripts/release-publish.sh makes: what to do with a
// release that already exists, artefact by artefact, so that a second run of the release job
// completes what the first one left and never replaces what is already published. The script is
// what release.yml's binaries job runs, and this package is the only place its behaviour is
// measured, because that job cannot be exercised without a tag, a runner and a release. It
// implements nothing itself.
package releasepublish
