#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Run a browser test suite under a bounded retry, deciding what the failure WAS before deciding
# whether to try again (task THE-GATE-REFUSAL-EARNS-A-SECOND-ATTEMPT).
#
# It replaces the loop that lived inline in ci.yml, twice, in the two browser jobs. Those two copies
# differed in four things and in nothing else -- the suite command, the label the messages print, the
# number of attempts, and whether the warnings said "retrying" -- and that file's own comment said
# nothing kept them in agreement and that lifting the loop somewhere single was the version that
# could not drift. The four differences are the four arguments below. A loop nothing tested was
# tolerable while all it did was count; adding a condition to it in two copies is not.
#
# WHAT THE CONDITION IS. internal/browsergate decides, once per test binary, whether a browser can
# be started at all, and under PEART_REQUIRE_BROWSER it fails every test in the package with one
# message instead of skipping them. On 2026-12-01 the browser-webtest job died in three minutes with
# 458 of those lines and not one assertion: that runner's first browser launch did not come up, while
# browser-portal, on the same image and the same Chromium 158.0.8127.0, was green at the same moment.
# That is a transient of the machine, it is recognisable by its own signature, and it costs minutes
# rather than the twenty-one to thirty-one an attempt of the suite costs. So it earns ONE more
# attempt beyond what the job declares, and nothing else does: a failure that got as far as running
# tests keeps exactly the attempts the job asked for, which is the objection that kept
# browser-webtest at one.
#
# The extra attempt is granted once, and the second refusal reports itself instead of buying a
# third. What the cap protects against is the mode where the refusal becomes permanent -- a new
# Chromium the probe cannot start -- in which an unbounded conditional retry would turn a hard red
# into an intermittent one. What it does not protect against is nobody reading the warnings.
#
# The cap does NOT rest on two refusals in a row being something other than a transient, and the
# warning below used to say that they were. On 2026-12-02 browser-portal refused on attempts 1 and
# 2 and came back green on attempt 3, ok internal/portaltest 139.156s, so the claim measured false
# in the first run able to test it, and "another attempt would answer nothing" was answered by the
# next attempt. What the second refusal observes is that this failure is not taking its usual
# shape; what the attempt after it will do is not something either of them knows (task
# THE-PROBE-SAYS-HOW-LONG-IT-TOOK).
#
# WHY THE SUITE IS A COMMAND LINE. --suite takes a shell command, run with `bash -c`, because the
# portal job runs two `go test` invocations in sequence and keeps the worse of the two statuses,
# which no single argv expresses. The string comes from the job's own arguments in ci.yml, written by
# hand and read in the diff; nothing in it is derived from test output, from a payload, or from
# anything this script reads. The deadlines inside those commands stay there and are not moved in
# here, because job-ceiling-guard sums them from the workflow.
#
# WHAT IT DOES NOT DECIDE. The attempt count is the job's, passed in and never defaulted here, so
# the arithmetic that sized it stays beside the ceiling it has to fit under. A deadline panic still
# spends an attempt, deliberately: it is a different failure from this one, at a different cost, and
# it is its own task.

set -u -o pipefail

# The signature of the gate's refusal, in two halves that have to appear together. The first is what
# internal/browsergate prints in either mode; the second is what it adds when the refusal is fatal
# rather than a skip, which is the only mode a browser job runs in. Matching both is what keeps a log
# full of ordinary skips, on a machine that never set the variable, from reading as a refusal.
#
# They are literals here, and that coupling is not left to hope: internal/browserretry builds its
# fixtures from browsergate.Verdict itself and asserts that both of these strings appear in what it
# returns, so rewording the Go side fails a test instead of silently switching the retry off.
readonly gate_cause='no working Chrome/Chromium found'
readonly gate_fatal='PEART_REQUIRE_BROWSER is set, so this run requires a browser'

usage() {
	cat >&2 <<'EOF'
usage: browser-suite.sh --label NAME --attempts N [--retrying] --suite COMMAND [--suite COMMAND]...

  --label NAME      what the warnings and the final line call this suite
  --attempts N      how many attempts the job declares; the gate's extra one is the only other
  --retrying        the warnings say "retrying", for a job whose count makes that word true
  --suite COMMAND   a command line, run once per attempt in the order given; repeatable
EOF
}

# die exits 2 and not 1, because a wrong invocation is not a failing suite. A job that mistyped an
# argument and reported it as a red test would send whoever reads the red to the wrong question.
die() {
	printf 'browser-suite: %s\n' "$1" >&2
	usage
	exit 2
}

label=''
attempts=''
retrying=''
suites=()
while [ "$#" -gt 0 ]; do
	case "$1" in
	--label)
		[ "$#" -ge 2 ] || die "--label needs a value"
		label="$2"
		shift 2
		;;
	--attempts)
		[ "$#" -ge 2 ] || die "--attempts needs a value"
		attempts="$2"
		shift 2
		;;
	--retrying)
		retrying=yes
		shift
		;;
	--suite)
		[ "$#" -ge 2 ] || die "--suite needs a value"
		suites+=("$2")
		shift 2
		;;
	*)
		die "unknown argument '$1'"
		;;
	esac
done

[ -n "$label" ] || die "--label is required"
[ -n "$attempts" ] || die "--attempts is required"
case "$attempts" in
*[!0-9]*) die "--attempts takes a positive integer, not '$attempts'" ;;
0) die "--attempts 0 would run nothing and report success" ;;
esac
[ "${#suites[@]}" -gt 0 ] || die "--suite is required at least once"

log=$(mktemp)
trap 'rm -f "$log"' EXIT

# run_attempt runs every suite in order and returns the worse status, which is what the portal job's
# own function did: the second invocation runs even when the first failed, because internal/portaltest
# and the five httpapi tests answer about different code and one red must not hide the other.
run_attempt() {
	local rc=0 suite
	for suite in "${suites[@]}"; do
		bash -c "$suite" || rc=1
	done
	return "$rc"
}

# gate_refused reports whether this attempt never got as far as running a test. It is asked BEFORE
# the FAIL lines are read, and that order is the defect this script was written for: a refusal fails
# every test in the package, so the log carries hundreds of FAIL lines whose names are true to the
# letter and useless in practice -- 458 of them in the run that named the task.
gate_refused() {
	grep -qF "$gate_cause" "$log" && grep -qF "$gate_fatal" "$log"
}

# failing_tests collects the per-test FAIL lines go test prints without -v, joined with %0A, which is
# how one GitHub annotation carries more than one line. Leading space is trimmed because a subtest's
# line is indented, and the pattern spells the class out rather than using \s, which is not every
# grep's.
failing_tests() {
	local names='' line trimmed
	while IFS= read -r line; do
		[ -z "$line" ] && continue
		trimmed="${line#"${line%%[![:space:]]*}"}"
		if [ -n "$names" ]; then names="$names%0A$trimmed"; else names="$trimmed"; fi
	done < <(grep -E '^[[:space:]]*--- FAIL: ' "$log" || true)
	printf '%s' "$names"
}

if [ -n "$retrying" ]; then
	verb='failed; retrying'
else
	verb='failed'
fi

# The wait between attempts, five seconds as the inline loop had it, taken from the environment so
# that internal/browserretry, which feeds canned logs and decides in milliseconds, does not spend it.
# A knob here is harmless where one on the attempt count would not be: nothing about the verdict
# depends on it, and the CI sets nothing, so the loop in production waits exactly as it did.
pause="${BROWSER_SUITE_PAUSE_SECONDS:-5}"

n=0
budget="$attempts"
gate_extra=''
while [ "$n" -lt "$budget" ]; do
	n=$((n + 1))
	: >"$log"
	if run_attempt 2>&1 | tee "$log"; then
		exit 0
	fi
	if gate_refused; then
		# No test names here, and that is the whole point: naming 458 of them said the truth and
		# told nobody anything. The count is not printed as n/attempts either, because the budget
		# this failure moves is no longer the one the job declared.
		if [ -n "$gate_extra" ]; then
			echo "::warning::$label attempt $n failed before any test ran: the browser gate refused" \
				"again, the second refusal in a row, which is not the usual shape of this failure." \
				"The runner's browser is what needs looking at. No further extra attempt is granted:" \
				"any attempt after this one is one the $attempts this job declares already paid for."
		else
			gate_extra=yes
			budget=$((budget + 1))
			echo "::warning::$label attempt $n failed before any test ran: the browser gate refused" \
				"to start a browser, so no assertion was reached. That is the machine and not the" \
				"tree, so it earns one extra attempt beyond the $attempts this job declares."
		fi
	else
		names=$(failing_tests)
		if [ -n "$names" ]; then
			echo "::warning::$label attempt $n/$attempts $verb -- failing test(s):%0A$names"
		else
			echo "::warning::$label attempt $n/$attempts $verb (no per-test FAIL line in the output -- a" \
				"build error or panic, not a test assertion)"
		fi
	fi
	# Nothing to wait for after the last attempt, and the budget above is already final here.
	if [ "$n" -lt "$budget" ]; then
		sleep "$pause"
	fi
done

echo "$label failed after $n attempts"
exit 1
