#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Answer, for one tag name, which kind of release it names: `release` or `prerelease`.
#
# It exists because release.yml asked that question twice and answered it once. The image job tested
# the tag for a hyphen and withheld the `:latest` tag from a pre-release, which is the behaviour
# compose.yaml depends on; the binaries job tested nothing and called `gh release create` with no
# `--prerelease`, so the rehearsal of 2026-12-02 (run `release #1`, tag v0.9.0-rc1, commit 4f62223,
# green in 3m57) published a release candidate that GitHub marked Latest on the repository page,
# while the image of that same run correctly carried the version tag alone. One question, two
# answers, in one file (task THE-PRERELEASE-TAG-SHIPS-AS-A-PRERELEASE).
#
# WHY A WORD AND NOT AN EXIT STATUS. A predicate would normally answer in its status, and this one
# does not, because the two callers' unsafe directions are opposite: for the image job the unsafe
# outcome is moving `:latest` onto a release candidate, and for the binaries job it is publishing a
# release candidate as a finished release. A status read as a boolean turns every other outcome --
# a path that moved, a file the tag's tree does not carry, a future argument error, 126, 127 -- into
# one of the two answers, and whichever one it lands on, one of the two jobs gets the unsafe one.
# With a word, `release` is the only thing that unlocks either finished-release behaviour, both
# callers spell their condition against that one word, and anything this script does not say is
# treated as a pre-release by both.
#
# WHAT MAKES A TAG A PRE-RELEASE. The hyphen, which is the test the image job's step always used and
# semantic versioning's own rule: the pre-release identifiers are what follows the first hyphen.
# This script does not validate the name and does not decide whether a tag is a release tag at all;
# the workflow's `v*.*.*` trigger decides that, and this answers only which kind.

set -u -o pipefail

usage() {
	cat >&2 <<'EOF'
usage: release-kind.sh TAG

  prints `prerelease` for a tag name carrying a hyphen (v1.2.0-rc1) and `release` for one that does
  not (v1.2.0). Exits 2, printing nothing on stdout, for anything it cannot answer.
EOF
}

# die exits 2 and prints nothing on stdout, because the callers read stdout and compare it with
# `release`: a usage error that printed a word would be an answer, and one that exited 1 would be
# indistinguishable from an answer carried in the status, which is the thing this script refuses to
# do.
die() {
	printf 'release-kind: %s\n' "$1" >&2
	usage
	exit 2
}

[ "$#" -eq 1 ] || die "takes exactly one argument, the tag name, and got $#"
[ -n "$1" ] || die "the tag name is empty"

case "$1" in
*-*) echo prerelease ;;
*) echo release ;;
esac
