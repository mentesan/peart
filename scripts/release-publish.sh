#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Publish one release's artefacts: create the release when it is absent, complete it when an earlier
# run of the same job left it half built, and refuse to replace anything already published.
#
# WHY NOT `gh release create` ALONE. That is what the binaries job ran, and a second run of the same
# job dies on it with "release already exists". The only way forward was to delete the published
# release and recut the tag, which is what was done once and which is cheap while this repository is
# private. It stops being cheap the moment it is public: deleting a published release changes the
# checksums somebody has already downloaded, and the keyless signatures are not reproducible byte
# for byte, so the same version rebuilt yields a different bundle, with another certificate and
# another Rekor entry. A second run therefore has to finish what the first one started rather than
# start over. The trigger is not hypothetical -- a release run has already died on an `EOF` from
# ghcr.io in the image job, and the natural reaction to a transient is to press the button again
# (task A-SECOND-RELEASE-RUN-COMPLETES-WHAT-THE-FIRST-LEFT).
#
# WHY IT REFUSES INSTEAD OF OVERWRITING. The two halves weigh the same, and idempotence that
# overwrites is worse than failing: it would swap an artefact under a digest somebody has already
# recorded, with nothing in the log saying so. `--clobber` is the flag that does precisely that, and
# it is why no call below passes it. That flag's own help is the argument against it: "Delete and
# re-upload existing assets of the same name", and "If the upload fails, the original assets will be
# lost". The one flag that would make a second run idempotent is therefore also the one that can
# leave the release carrying neither version of an artefact.
#
# What `gh` does with an existing asset when the flag is absent is not stated in that help and is
# not measured anywhere here, so nothing below leans on it. The decision this script makes before it
# acts is the defence; gh's own behaviour is not a second one being counted on.
#
# If the binaries turn out not to be reproducible between runs of the same commit, the
# present-and-different case fires and this script stops the job. That is information and not a
# defect here: it turns a question nobody in this tree has answered -- is the build reproducible? --
# into a fact measured the first time it matters. Report the two digests rather than loosening the
# comparison.
#
# WHY THE SIGNATURE BUNDLES ARE AN EXCEPTION. A keyless signature is never identical between runs,
# so comparing a bundle with the published one would refuse every second run for the one reason that
# proves nothing about it. What a bundle has to agree with is the artefact it signs: while that
# artefact is published and unchanged the published bundle still verifies it and stands, and if
# either the signed artefact or the bundle itself is missing, this run's bundle is uploaded.
#
# WHAT IT DOES TO A RELEASE SOMEBODY BUILT BY HAND. It completes it. A release created outside this
# workflow carrying half its artefacts is finished by the next run instead of being refused, and
# that is a chosen effect rather than an oversight: the alternative is a release nobody can complete
# without deleting it, which is the position this script exists to get out of.
#
# WHERE THE LIST OF ARTEFACTS COMES FROM. The directory, read once, and nowhere else. A second copy
# written in here would be a list to keep in agreement with the build step, and the two would
# disagree the day somebody adds an artefact.
#
# WHAT IT DOES NOT DECIDE. Whether the tag names a pre-release: that is scripts/release-kind.sh,
# which the calling step asks, and this script only carries the answer through to the one call that
# can act on it. The title, the generated notes and --prerelease are create-time arguments and are
# passed on no other path, so a second run neither regenerates notes nor inverts the pre-release
# mark.

set -u -o pipefail

usage() {
	cat >&2 <<'EOF'
usage: release-publish.sh --tag TAG --dir DIR [--prerelease]

  --tag TAG      the release to create or complete, which is also its title on creation
  --dir DIR      the directory holding every artefact of this release, read as the whole list
  --prerelease   mark the release as a pre-release; create-time only, ignored by a release that
                 already exists, and decided by scripts/release-kind.sh in the calling step
EOF
}

# die exits 2 and not 1, because a wrong invocation is not a refusal. Exit 1 means this script read
# what is published and declined to replace it, which is the status whoever reads the red has to
# investigate differently from a mistyped argument or a directory with nothing in it.
die() {
	printf 'release-publish: %s\n' "$1" >&2
	usage
	exit 2
}

# finish ends a path with the outcome of the one mutating gh call that path is for, so that this
# script's status is gh's whenever gh is what decided.
#
# It exists because the create path used to end in an unconditional `exit 0` after `gh release
# create`, with no `set -e` to stop it: a creation that failed for a transient, for a token without
# the scope, for anything at all, left this script reporting success with no release published and
# the job moving on to the image. The upload path happened not to have the defect, only because its
# gh call was the last command of the file and the shell's status was already gh's. That asymmetry
# was an accident and not a design, and one helper is what keeps the next call from inheriting it
# (addendum to A-SECOND-RELEASE-RUN-COMPLETES-WHAT-THE-FIRST-LEFT).
#
# The status that leaves here is gh's own, unchanged. The two numbers this script defines keep their
# meanings -- 2 for a call it cannot act on, 1 for a refusal -- and a gh failure is neither of those,
# so it needs no third number invented for it.
#
# `|| status=$?` and not `if ! gh ...`, because inside `if ! cmd` the `$?` of the taken branch is the
# status of `!` and therefore zero: the obvious spelling would report every failure as a success.
finish() {
	local what="$1"
	shift
	local status=0
	"$@" || status=$?
	if [ "$status" -ne 0 ]; then
		printf 'release-publish: %s failed with status %d, so this run finished nothing beyond what is\n' \
			"$what" "$status" >&2
		printf 'release-publish: printed above, and %s is in whatever state that failure left it\n' "$tag" >&2
	fi
	exit "$status"
}

tag=''
dir=''
create_flags=()
while [ "$#" -gt 0 ]; do
	case "$1" in
	--tag)
		[ "$#" -ge 2 ] || die "--tag needs a value"
		tag="$2"
		shift 2
		;;
	--dir)
		[ "$#" -ge 2 ] || die "--dir needs a value"
		dir="$2"
		shift 2
		;;
	--prerelease)
		create_flags+=(--prerelease)
		shift
		;;
	*)
		die "unknown argument '$1'"
		;;
	esac
done

[ -n "$tag" ] || die "--tag is required"
[ -n "$dir" ] || die "--dir is required"
[ -d "$dir" ] || die "--dir '$dir' is not a directory"

# Linux runners carry sha256sum, which is what the checksum step of this same job uses; a macOS
# machine running `make check` carries shasum instead. Resolved once, here, so that a machine with
# neither says so rather than producing an empty digest that would compare unequal to everything.
if command -v sha256sum >/dev/null 2>&1; then
	sha256_of() { sha256sum -- "$1" | cut -d' ' -f1; }
elif command -v shasum >/dev/null 2>&1; then
	sha256_of() { shasum -a 256 -- "$1" | cut -d' ' -f1; }
else
	die "neither sha256sum nor shasum is on PATH, so nothing here could be compared with what is published"
fi

# normalise_digest takes either form -- the bare hex a checksum tool prints, or the `sha256:` form
# the GitHub API answers with -- and yields the bare lowercase hex, so that the comparison below is
# between two digests and never between two spellings of one.
normalise_digest() {
	local digest="${1#sha256:}"
	printf '%s' "$digest" | tr 'A-Z' 'a-z'
}

files=()
while IFS= read -r path; do
	[ -n "$path" ] || continue
	files+=("$path")
done < <(find "$dir" -maxdepth 1 -type f | LC_ALL=C sort)

# Zero artefacts is refused rather than published, for the reason every sweep in this tree refuses
# when it reads no file: creating a release with nothing in it is the one outcome from which there is
# no second run, since the release would then exist and every artefact after it would be an upload
# onto a release whose notes and mark were decided by an empty build.
[ "${#files[@]}" -gt 0 ] || die "--dir '$dir' holds no artefact, and a release is not created empty"

# built is the whole list, one artefact per line as name, digest and path. It is computed in full
# before anything is asked of GitHub and before anything is decided, because every decision below
# needs to look up an artefact other than the one it is about: the bundle rule asks about the
# artefact it signs.
built=''
for path in "${files[@]}"; do
	name=$(basename -- "$path")
	built+="$name	$(normalise_digest "$(sha256_of "$path")")	$path"$'\n'
done

# The three lookups below compare with awk's string equality and never with a pattern, because an
# asset name answered by the API is untrusted input: a name carrying a regular expression's
# metacharacters would match the wrong line, or no line, under grep.
is_built() { awk -F'\t' -v n="$1" '$1 == n { f = 1 } END { exit !f }' <<<"$built"; }
built_digest() { awk -F'\t' -v n="$1" '$1 == n { print $2; exit }' <<<"$built"; }
is_published() { awk -F'\t' -v n="$1" '$1 == n { f = 1 } END { exit !f }' <<<"$published"; }
published_digest() { awk -F'\t' -v n="$1" '$1 == n { print $2; exit }' <<<"$published"; }

view_err=$(mktemp)
trap 'rm -f "$view_err"' EXIT

# Asking for name and digest as TSV, through gh's own --jq, keeps JSON out of this script and keeps
# jq out of the runner's requirements. `digest` is a per-asset field of the releases API and is the
# only thing here that can answer "is what is published the same bytes".
#
# Measured, not assumed, because the whole comparison rests on the field arriving: on 2026-12-03,
# against this repository's own published v0.9.0-rc1 (the rehearsal of 2026-12-02) with gh 2.106.0,
# this exact query answered a `sha256:` digest for all ten of its assets and an empty one for none.
# An asset GitHub reports no digest for yields the empty string, which compares unequal to every real
# digest and therefore refuses, which is the safe direction but is also the direction that would
# refuse a correct release: if a runner's gh ever stops carrying the field, this reading moves to
# `gh api repos/{owner}/{repo}/releases/tags/<tag>`, whose assets carry it too, and the decision
# below does not change.
#
# A release that is absent and a release this script could not read are different facts and are not
# allowed to collapse into one. `gh` exits 1 for both, so the stderr decides: the exact line
# `release not found` is absence, and anything else -- a connection that failed, a token without the
# scope, a rate limit -- is a read this script did not get, after which creating the release would
# be publishing over a state nobody looked at.
published=''
if published=$(gh release view "$tag" --json assets \
	--jq '.assets[] | [.name, (.digest // "")] | @tsv' 2>"$view_err"); then
	release_exists=yes
elif grep -qx 'release not found' "$view_err"; then
	release_exists=''
else
	printf 'release-publish: cannot read what %s already publishes, so nothing was changed: %s\n' \
		"$tag" "$(tr '\n' ' ' <"$view_err")" >&2
	exit 1
fi

if [ -z "$release_exists" ]; then
	printf 'release-publish: create %s with %d artefact(s)\n' "$tag" "${#files[@]}"
	finish "creating $tag" \
		gh release create "$tag" "${files[@]}" --title "$tag" --generate-notes "${create_flags[@]}"
fi

# Everything is decided before anything is uploaded, so that a refusal leaves the release exactly as
# it was found. Deciding and acting in one pass would upload the artefacts read before the refusal
# and then stop, which is the half-finished state this script exists to resolve rather than create.
uploads=()
keeps=()
refusals=()
while IFS=$'\t' read -r name digest path; do
	[ -n "$name" ] || continue
	signed="${name%.bundle}"
	if [ "$signed" != "$name" ] && is_built "$signed"; then
		if is_published "$name" && is_published "$signed" &&
			[ "$(normalise_digest "$(published_digest "$signed")")" = "$(built_digest "$signed")" ]; then
			keeps+=("$name, because $signed is published unchanged and the published bundle still verifies it")
		else
			uploads+=("$path")
		fi
		continue
	fi
	if ! is_published "$name"; then
		uploads+=("$path")
		continue
	fi
	publishedd=$(normalise_digest "$(published_digest "$name")")
	if [ "$publishedd" = "$digest" ]; then
		keeps+=("$name, because what is published is already this run's bytes")
	else
		refusals+=("$name: published sha256:${publishedd:-<none, and GitHub reported no digest for it>}, this run built sha256:$digest")
	fi
done <<<"$built"

if [ "${#refusals[@]}" -gt 0 ]; then
	for refusal in "${refusals[@]}"; do
		printf 'release-publish: refuse %s\n' "$refusal" >&2
	done
	printf 'release-publish: %d artefact(s) already published under %s differ from this run, and nothing was uploaded\n' \
		"${#refusals[@]}" "$tag" >&2
	exit 1
fi

for keep in "${keeps[@]}"; do
	printf 'release-publish: keep %s\n' "$keep"
done

if [ "${#uploads[@]}" -eq 0 ]; then
	printf 'release-publish: %s already carries every artefact of this run, and nothing was uploaded\n' "$tag"
	exit 0
fi

for path in "${uploads[@]}"; do
	printf 'release-publish: upload %s\n' "$(basename -- "$path")"
done
finish "uploading to $tag" gh release upload "$tag" "${uploads[@]}"
