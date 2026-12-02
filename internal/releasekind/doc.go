// SPDX-License-Identifier: AGPL-3.0-only

// Package releasekind proves the one answer release.yml's two jobs share: whether the tag being
// released names a pre-release. The answer lives in scripts/release-kind.sh, and the two jobs that
// consume it cannot be exercised without a tag and a runner, so this package measures both halves
// from here: the script's own answer, and the jobs' own run bodies, executed against a stub gh.
// It implements nothing itself.
package releasekind
