# PEART build and check targets.
# `make check` is what CI runs. Run it before opening a PR.

SHELL := /bin/bash
.DEFAULT_GOAL := help

GO       ?= go
BIN      := bin
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS  := -X main.version=$(VERSION)
CONFIG   ?= ./config.yaml

# go.mod's own toolchain line, task TOOLCHAIN-PARITY: lint and vuln (below) force GOTOOLCHAIN to this
# exact value rather than trust GOTOOLCHAIN=auto, which never downgrades a `go` on PATH that is
# already newer -- see go.mod's own comment above the `toolchain` line for why that matters here.
# Read via `go mod edit -json`, the same parser `go` itself uses, rather than grepping go.mod by hand.
GO_TOOLCHAIN_PIN := $(shell $(GO) mod edit -json 2>/dev/null | sed -n 's/.*"Toolchain": "\(go[0-9.]*\)".*/\1/p')

# The golangci-lint pin, in a file of its own so that both sides read it instead of one of them
# parsing the other. It used to be extracted from ci.yml with awk, because the action only took a
# literal version in YAML; with the action replaced by a go install of this version, the YAML is no
# longer the only place it can live, and a pin that lives in a workflow dies with the workflow.
CI_GOLANGCI_LINT_VERSION := $(shell sed -n '1s/^v*//p' .golangci-lint-version 2>/dev/null)
GOLANGCI_LINT_VERSION_FILE := .golangci-lint-version

# The gitleaks pin, in a file of its own and read by both sides, exactly as the one above is. Secret
# detection is a moved-to-code check -- the `secrets` target's own comment is where that phrase comes
# from -- and the whole content of that classification is that the result changes when the code
# changes; installed at @latest it also changed when the tool did, on a run nobody triggered, and a red
# with no commit behind it is read as a flake before it is read as a finding (task
# A-MOVED-TO-CODE-CHECK-CHANGES-ONLY-WHEN-THE-CODE-DOES).
#
# Unlike golangci-lint, the binary does not report its own version: 'gitleaks version' prints "version
# is set by build process" for a build that did not come from the project's release pipeline, which is
# every build a `go install` produces. So secrets-tool-check compares against the module version in the
# binary's own Go build info, which is the version `go install` resolved and therefore the thing the pin
# actually pins.
CI_GITLEAKS_VERSION := $(shell sed -n '1s/^v*//p' .gitleaks-version 2>/dev/null)
GITLEAKS_VERSION_FILE := .gitleaks-version

.PHONY: help
help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

# ----------------------------------------------------------------- build

.PHONY: build
# Compiled under the pin, not under whatever the environment offers (task
# THE-BUILD-COMPILES-UNDER-THE-PIN-IT-DECLARES). lint and vuln already forced GOTOOLCHAIN to go.mod's
# own toolchain line; build did not, so a GOTOOLCHAIN=local in the environment produced a binary from
# the local go and said nothing, diverging in silence from the version the gate measures two targets
# away. It is the same asymmetry the sidecar's interpreter had: the dependency pinned and whoever
# executes it not.
#
# The consequence is deliberate and worth knowing before it bites: on a machine without the pinned
# toolchain cached and without network to fetch it, build now refuses instead of compiling with
# something else. toolchain-pin-check says the one command that caches it.
#
# This does not make the build reproducible byte for byte. -trimpath removes the one obvious source
# of difference and the pin removes another; full reproducibility needs more than both and is not
# claimed here.
build: toolchain-pin-check ## Build both binaries with -trimpath, under go.mod's pinned toolchain
	@mkdir -p $(BIN)
	@echo "build: compiling with GOTOOLCHAIN=$(GO_TOOLCHAIN_PIN)"
	GOTOOLCHAIN=$(GO_TOOLCHAIN_PIN) $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN)/peart        ./cmd/peart
	GOTOOLCHAIN=$(GO_TOOLCHAIN_PIN) $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN)/peart-portal ./cmd/peart-portal

.PHONY: clean
clean: ## Remove build output
	rm -rf $(BIN) coverage.out coverage.browser.out sbom.json

# ----------------------------------------------------------------- checks

# WINDOW_BASE is the base of the window the two commit sweeps read, `secrets` and `sign-off-guard`,
# and it is one name for both because it is one window (task THE-SWEEP-READS-THE-COMMITS-THE-PUSH-BRINGS).
#
# The default is what both targets did before it existed, so local use does not change: the range is
# origin/main..HEAD, what is about to be offered, and its cost is proportional to the queue rather
# than to the age of the repository.
#
# It exists because the window cannot be deduced from a ref the event has already moved. On a push
# to main, refs/remotes/origin/main IS the tip that was just pushed, so origin/main..HEAD is empty by
# construction and both sweeps passed having read nothing -- measured in the Go job's log of
# 2026-12-01 16:56, a push to main: "secrets: reading the 0 commit(s) in origin/main..HEAD" and
# "sign-off-guard: 0 commit(s) in origin/main..HEAD, every one carrying Signed-off-by". This tree
# pushes straight to main and opens almost no pull request, so that was almost all of the traffic:
# the secret sweep over commits had never read a commit in the CI. The CI now says the window
# instead, from the event's own payload -- github.event.before on a push, the pull request's base sha
# on a pull request -- which is the window the DCO job in the same file already builds.
#
# A base that does not resolve is a red, and that is unchanged on purpose: it is what the two targets
# already answer in a fresh clone or with the remote ref pruned, and it now covers two more cases. A
# force-push to main makes github.event.before name a commit the remote no longer has, and a branch's
# first push makes it all zeros; an empty value does the same. All of them are a range nobody built,
# and reporting every commit clean over a set that was never read is the one answer a secret sweep
# must not give. The repair is to look, not to switch the check off.
WINDOW_BASE ?= refs/remotes/origin/main

# One list, split into groups, and the groups are what the CI jobs run. The split is by what a runner
# has to install beyond the repository, which is the only thing that forced the CI to enumerate
# targets by hand in the first place: check-go needs the Go toolchain plus golangci-lint and gitleaks,
# check-vuln needs govulncheck, check-spec needs Python's openapi-spec-validator, check-render needs
# pytest, and check-docs needs the pinned mkdocs of .venv-docs. check-render is its own group and not part
# of check-go for exactly that reason: check-go's own help text says what it needs, and that sentence
# has to stay true. The count is not written here: this comment said 'three groups' while four
# existed, because a number in prose is a second place for the list to live.
#
# check is the concatenation of the groups plus the suite, so a target cannot be in the gate and
# outside a group: there is nowhere else for it to be. ci-parity-guard, inside check-go, is the other
# half -- it fails when a group this list depends on is not invoked by any workflow, so deleting a job
# cannot quietly shrink what the CI runs.
#
# The browser suite is the one deliberate exception, and it does run in the CI: through the browser
# jobs' own wrapper, which retries the attempt and names an explicit list of internal/httpapi browser
# tests, neither of which any Makefile target expresses. How many attempts each job makes is declared
# in ci.yml, beside the ceiling arithmetic that decides the number, and is not copied here. `test` in
# this list is the local full suite, and the browser jobs are not expected to call it.
.PHONY: check-go
check-go: fmt-check line-length vet lint js-syntax dead-css click-guard wait-guard chain-guard mount-guard render-isolation-guard portal-isolation-guard deployment-isolation-guard portal-import-guard wordmark-home-guard licence-header-guard catalogue-licence-guard group-contract-guard handbook-modes-guard handbook-methodology-guard documented-procedure-guard emdash-guard secrets portal-guard vendor-guard i18n-check severity-rank-guard problem-vocabulary-guard doc-comment-guard guard-list-guard binary-guard undeclared-guard ci-parity-guard scheduled-group-guard job-ceiling-guard action-pin-guard checkout-credential-guard go-install-pin-guard store-mode-guard cli-escape-guard browser-run-guard python-series-guard weasyprint-floor-guard image-platform-guard native-library-guard route-assembly-guard route-authorization-guard site-address-guard subcommand-reach-guard support-promise-guard pull-request-reach-guard sign-off-guard ## Everything the gate checks with only the Go toolchain, golangci-lint and gitleaks

.PHONY: check-vuln
# Two scanners, one group, because what decides a group here is the tool the runner has to install
# beyond the repository, and these two are the vulnerability tools: govulncheck for the Go side and
# pip-audit for the sidecar's pinned Python tree. The sidecar had no scanner at all until
# THE-PYTHON-SIDECAR-GETS-ITS-OWN-VULNERABILITY-GATE, and the cost of that was measured rather than
# imagined: five advisories, three of them critical, sat pinned in render/requirements.txt with no
# run of `make check` able to notice, and what reported them was a setting in a vendor's web
# interface that runs on nobody's machine.
check-vuln: vuln vuln-python ## The gate's share that needs govulncheck and pip-audit

.PHONY: check-spec
check-spec: spec ## The gate's share that needs Python's openapi-spec-validator

.PHONY: check-render
check-render: render-tests ## The gate's share that needs pytest, for the sidecar's own refusals

# The third case of the family check-spec and check-render already established, and the one that had
# no group: nothing in the gate builds the handbook, so `make check` is green on a tree whose site
# does not build. With publication by hand, the first reader of that breakage is whoever is
# publishing, in the `mkdocs build --strict` of the moment it is being published, after the merge.
#
# It invokes `docs` rather than restating it. The parity rule that forbids ci.yml from reimplementing
# a target in shell is the same rule here: a copy checks less than the target and the drift does not
# show.
#
# In `check`, since the addendum to the ticket that created it. It was born outside, for one commit,
# and the reason was mechanical rather than preferred: ci-parity-guard refuses a group of `check` that
# no file under .github/workflows invokes as `make <group>`, and docs.yml invoked `make docs`. The
# token that made the group legal was out of that ticket's scope, so the group waited; the addendum
# authorised the token and docs.yml now invokes the group, which is what the other four workflows
# already did. A workflow calling a bare target was the exception, and it existed only because the
# group did not.
#
# What it costs every gate reading from here on: 1.6 s with .venv-docs built, against the 1115 s of a
# full run, which is 0.14%, and 10.9 s on the run that builds the venv. What it buys is the breakage
# being read before the merge rather than by whoever is publishing: with an unclosed Jinja brace in
# handbook_theme/main.html, check-go passes whole and this group refuses naming file, line and defect.
#
# And a consequence that is the intent and not a side effect: a refusal from the stamp's own recipe
# now fails the whole `make check`, not just a documentation command. The stamp is what lets this tree
# notice the site has fallen behind, so a stamp that cannot be computed is a gate failure and never a
# note.
.PHONY: check-docs
check-docs: docs ## The gate's share that needs mkdocs, for the handbook the tree ships

.PHONY: check
check: check-go check-vuln check-spec check-render check-docs test ## Everything CI runs

.PHONY: check-fast
check-fast: check-go check-vuln check-spec check-render check-docs test-short ## Same gates as check, browser suite left to the browser job

# The local safety net while CI is suspended (task LOCAL-FULL-SUITE-ROUTINE): `make check`, fired by
# hand when the machine is about to be left alone, read afterwards from one line. Everything the run
# prints goes to a timestamped log instead of the terminal, so the verdict is not buried under twenty
# minutes of output -- a result that costs scrolling to read is a routine that stops being run.
#
# What a log may never be is versioned: inside the tree and tracked, it shows up in `git status`, one
# distracted `git add -A` away from a commit. So the question the guard asks is that one, and it asks
# git (`git check-ignore`) rather than comparing paths: a directory the tree ignores -- `Claude
# outputs/` among them -- carries the log where whoever reviews the run can read it, with no way for it
# to reach a commit. Asked on every run, so a .gitignore that stops ignoring that directory tomorrow
# brings the refusal back by itself. The wall time goes into every log on its own line, so the suite's
# growth, which the longer test timeout would otherwise hide, stays a series anyone can grep.
#
# CHECK_LOG_CMD is what runs; it exists so the verdict itself can be proven against a small package
# with a failure planted in it, without paying for the whole browser suite each time. What is written
# in it is expanded by make before the shell ever sees it, so `$(pwd)` becomes make's own (empty)
# variable of that name and `$$(pwd)` is what reaches the shell -- measured, and worth saying here
# because a command that silently lost half of itself looks like a run that simply did nothing.
#
# A run measures one tree or it measures nothing (task CHECK-LOG-MEASURES-ONE-TREE). web/embed.go
# embeds the whole front-end, so each `go test` invocation exercises the files that were on disk when
# that package was compiled: a tree that changes mid-run produces two measurements mixed together,
# attributable to no commit. So an uncommitted change refuses the run before anything compiles, and
# HEAD and the working tree are compared at the end against what they were at the start.
# CHECK_LOG_ALLOW_DIRTY=1 measures the tree as it is, which is a legitimate thing to want; the verdict
# then says so, because the reader of one line is the one who has to know what was measured.
#
# That case exits 3 rather than 0, and make prints "Error 3", but make's own exit status is 2 like any
# failed recipe: the 3 is readable in what make says and is not what a caller testing $? receives.
# MEASURED-TWO-TREES in the verdict is the signal that survives to whoever reads the line, which is
# why it is there and why nothing downstream branches on the number. SUITE-NOT-REACHED is the same
# shape for the other thing a reader of one line has to know: that the run stopped before part of the
# suite. On that path the seconds leave the wall= field and the wall-time-seconds: log line, appearing
# only inside the token, because the series is assembled by grep and a number that merely carries a
# warning beside it is still a number grep collects.
#
# The gate run measures (task GATE-RUN-SHOWS-ITS-TIMES): it asks `go test` for a line per test, not
# only per failure, because a suite whose every recent red is a clock needs the times of what passes
# to say anything at all about the budget. The verbosity belongs to this run and not to the shared
# target: TEST_VERBOSE is empty everywhere else, so `make test` in a terminal reads as it always did.
# The five slowest go into the verdict, ordered by time, because the tail is what approaches the
# ceiling and nobody greps a log of megabytes to find it; the names of what failed stay last, where
# whoever reads one line after a red looks first.
# How much of the suite a run reached (task THE-VERDICT-SAYS-WHAT-DID-NOT-RUN). The `test` target is
# two go test invocations, the second being the browser suite, and make abandons the recipe at the
# first that fails. That fail-fast is wanted: a red unit test should not cost eleven hundred seconds
# of browser first. What was not wanted is the verdict staying silent about it. The run of 2026-10-01
# at 20:35 failed in internal/report and reported `wall=426s` beside four PASS lines, with nothing
# anywhere saying that internal/webtest and internal/portaltest had not been executed at all -- and
# that wall time then joins the series CLAUDE.md names as the thing that decides whether the suite
# must shrink, mixed in with complete runs of about 1700s.
#
# Zero invocations counts as not reached too (task THE-GATE-CLOSES-ITS-LAST-FOUR-GAPS): a red in
# check-go, check-vuln, check-spec or check-render aborts before the test target is ever entered, so
# none of its go test runs happen and the whole wall time used to go back into the series. It happened
# on 2026-10-02, in a five-second red on a line over 120 columns. A run that reached none of the two is
# at least as incomparable as one that reached one of them, and both numbers are already measured, so
# nothing here needs to know which groups check has. The neighbouring case keeps its own treatment:
# runs_wanted == 0 is SUITE-REACH-UNKNOWN, the recipe could not be counted, which is a different thing
# from the recipe not being reached.
#
# That first arm asks about runs_wanted alone, and the three arms together are exhaustive with no
# free fall (task THE-GUARD-READS-THE-ORDER-NOT-THE-SET): runs_wanted == 0 for any runs_had,
# runs_wanted > 0 with fewer reached, and the rest. It used to also require runs_had > 0, which left
# both counters at zero matching no arm at all, so the wall time came out raw. Both at zero is the
# worst combination to go quiet on, because it means the recipe could not be counted and nothing ran.
# One message for both, because the repair is the same either way, go and find out why the recipe
# cannot be counted, and two wordings for one repair is noise.
#
# How many invocations there should be is asked of the recipe, with `make -n test`, and never written
# down here: a third browser package added to the second invocation changes nothing, and a third
# invocation is counted without this target learning about it. Package names are never read, which is
# the defect three guards in this repository have already been fixed for.
#
# The pattern is anchored on -coverprofile= rather than matching `go test ` alone, and that anchor is
# load-bearing: internal/webtest/chrome.go's own skip message prints the text "(go test -short)", so a
# loose pattern counts a line of test output as an invocation. Both counts come from this one pattern,
# applied to the recipe and to the log, so a pattern that missed a real invocation would miss it on
# both sides and still compare correctly.
CHECK_LOG_RUN_PATTERN ?= go test .*-coverprofile=

# Which of those runs were served from the go test cache (task THE-LOG-SAYS-WHICH-RUNS-RAN). A cached
# result prints its own result line, so CHECK_LOG_RUN_PATTERN counts it like any other and `exit: 0`
# alone never said whether the suite executed or was reused. The validity of a cached result is not in
# question -- Go keys the cache on the test binary and the inputs it read, so a reused result belongs
# to the tree that was measured -- but an acceptance criterion that asks for the browser suite
# executed cannot be judged from a log that does not say. Twice the answer was a `go clean -testcache`
# re-run by hand; this counts instead.
#
# Counted and never judged: a fully cached run stays exit 0, and no target gains -count=1. Forcing
# execution would spend the two browser suites' time on every gate, about twenty-three minutes, to fix
# what is a reading problem in the log.
#
# This string is the one new coupling to another tool's output format, which is why it is a named
# variable beside the other one rather than a grep buried in the recipe: the day `go test` spells it
# differently, it changes here.
CHECK_LOG_CACHED_PATTERN ?= ^ok[[:space:]].*\(cached\)

# Where a run record lands when nobody says otherwise (task THE-RUN-RECORD-LANDS-WHERE-IT-IS-READ).
# The default is the directory the series already lives in, because being read beside the others is
# the whole job of a run record: the window of 31/10 wrote into `$HOME/peart-check-runs` while the
# 171 runs before it sat in `Claude outputs/check-runs`, and whoever homologated that run had the
# one-line verdict and no log. The old default only landed where the series is when the variable was
# set in the shell of whoever happened to fire the gate, which makes it a practice and not a default,
# and a practice is exactly what is missing on the run nobody prepared for.
#
# Inside the tree, and that is not the weaker position: the path is ignored (.gitignore), and the
# refusal below asks git on every run instead of trusting it, so the day that line goes the run is
# refused rather than the log becoming committable. Setting the variable still wins, which is how the
# directory outside the tree keeps working for whoever prefers it -- the same way this one worked
# until today, in the other direction.
CHECK_LOG_DIR ?= Claude outputs/check-runs
CHECK_LOG_CMD ?= $(MAKE) --no-print-directory check TEST_VERBOSE=-v
CHECK_LOG_ALLOW_DIRTY ?=
TEST_VERBOSE ?=

# Whether this invocation asked for one of make's three previews. GNU make treats a recipe line
# containing $(MAKE) as if it carried a '+' prefix, so it runs even under -n, -t and -q ("How the
# MAKE Variable Works"), and this target's whole recipe is one such line. Measured here before the
# refusal existed: `make -n check-log` created a timestamped log in CHECK_LOG_DIR, wrote 45 KB to it
# and printed `PASS exit=0 wall=1s commit=12a7192 go-test-runs=2/2`. The suite itself did not run --
# -n reaches the inner $(MAKE) through MAKEFLAGS, so that one only printed its recipes -- and that is
# what makes it worse rather than better: the preview leaves behind a run record claiming the gate
# passed in a second, with both go test runs counted off the printed recipe lines that the
# go-test-runs pattern happens to match. A comment would reach whoever reads this file, and
# whoever typed -n is exactly the person who did not; hence a refusal.
#
# All three letters, not only -n, because the sentence above is true of all three and the first
# version of this refusal read only the one somebody types by mistake. Measured on GNU Make 3.81,
# with CHECK_LOG_CMD set to an echo and CHECK_LOG_DIR pointed at an empty directory: `-t` and `-q`
# each ran the recipe and left a timestamped log behind printing `PASS exit=0`. Nobody previews a
# gate with -t or -q on purpose; what is at stake is not the session of whoever typed it but the
# record, because a stamped file saying PASS for a suite that never ran is the one thing this log
# must never contain.
#
# What is searched is the short-option bundle alone, and it is read out of MFLAGS and never out of
# MAKEFLAGS. The distinction is the whole of this extraction, so here is why.
#
# make exports both, from the same set of switches, and they differ in one way that decides this:
# MFLAGS is built before the command-line variable definitions are appended, and MAKEFLAGS after.
# The comment in make's own source says so at the line that defines it, "Define MFLAGS before
# appending variable definitions", in src/main.c of 4.3 and of 4.4.1 alike. So MFLAGS carries
# options and nothing else, in every version, and that is a property of how it is built rather than
# of a layout somebody measured once.
#
# MAKEFLAGS used to be safe to read here and stopped being. Through 4.3 the makefiles were parsed
# with a MAKEFLAGS holding only one-letter options, and the `-- $(MAKEOVERRIDES)` tail that carries
# the command-line variables was appended only for the recipes. GNU Make 4.4 made that tail
# unconditional: its NEWS says "Previously only simple (one-letter) options were added to the
# MAKEFLAGS variable that was visible while parsing makefiles. Now, all options are available in
# MAKEFLAGS", and in 4.4.1's src/main.c the append lost the `if (all)` that still guards it in 4.3.
# From 4.4 on, `make check-log CHECK_LOG_CMD='... -timeout 30m ...'` puts a word beginning with one
# dash and carrying a t into MAKEFLAGS at parse time, and a reader looking for n, t or q finds the t
# of -timeout. That is not a hypothesis: four check-log tests failed on the CI runner, whose image
# is ubuntu-26.04 and whose make is therefore the 4.4 series, and they are exactly the four whose
# CHECK_LOG_CMD carries such a word, while the seven whose commands carry none all passed
# (task THE-CHECK-LOG-MEASURES-THE-RUNNER). The earlier measurement on a GNU Make 4.3 did not
# reproduce it because the command it used, an echo, had no dash-prefixed word to leak.
#
# One pattern covers every shape, because MFLAGS keeps the bundle's own dash wherever the bundle
# sits. Measured on GNU Make 3.81: `-n` for -n, `-sn` for -s -n, and `- --no-print-directory -q` when
# a long option sorts first, where the lone `-` reduces to the empty string and the bundle is still
# read. A long option is excluded by its second dash.
CHECK_LOG_SHORT_FLAGS := $(patsubst -%,%,$(filter-out --%,$(filter -%,$(MFLAGS))))
CHECK_LOG_DRY_RUN := $(strip $(foreach letter,n t q,$(findstring $(letter),$(CHECK_LOG_SHORT_FLAGS))))

.PHONY: check-log
check-log: ## make check into a timestamped log git will not track; verdict names the slowest and any failure
	@if [ -n "$(CHECK_LOG_DRY_RUN)" ]; then \
		echo "check-log: no dry run for this target -- nothing was run and nothing was written;" \
			"a recipe line containing \$$(MAKE) runs even under -n, -t and -q, so without this" \
			"refusal the preview wrote a log and printed a PASS verdict for a run that never happened"; \
		exit 0; \
	fi; \
	dirty=$$(git status --porcelain); \
	if [ -n "$$dirty" ] && [ -z "$(CHECK_LOG_ALLOW_DIRTY)" ]; then \
		echo "check-log: the working tree is dirty, so this run could not be attributed to any commit:"; \
		echo "$$dirty"; \
		echo "check-log: commit first, or set CHECK_LOG_ALLOW_DIRTY=1 to measure the tree as it is"; \
		exit 2; \
	fi; \
	head_before=$$(git rev-parse --short HEAD 2>/dev/null); \
	tree_state=clean; [ -n "$$dirty" ] && tree_state=dirty; \
	mkdir -p "$(CHECK_LOG_DIR)" || exit 2; \
	dir=$$(cd "$(CHECK_LOG_DIR)" && pwd -P); repo=$$(pwd -P); \
	case "$$dir/" in "$$repo"/*) \
		if ! git check-ignore -q "$$dir"; then \
			rmdir "$(CHECK_LOG_DIR)" 2>/dev/null; \
			echo "check-log: CHECK_LOG_DIR ($$dir) is versioned, so a log there would be committed;" \
				"point it at a directory the repository ignores, or outside it"; exit 2; \
		fi;; \
	esac; \
	log="$$dir/$$(date +%Y%m%d-%H%M%S).log"; \
	echo "check-log: running '$(CHECK_LOG_CMD)', output in $$log"; \
	{ echo "commit: $$(git describe --always --dirty 2>/dev/null)"; \
		echo "tree-at-start: $$tree_state"; \
		echo "started: $$(date '+%F %T')"; } > "$$log"; \
	start=$$(date +%s); \
	( $(CHECK_LOG_CMD) ) >> "$$log" 2>&1; status=$$?; \
	wall=$$(( $$(date +%s) - start )); \
	head_after=$$(git rev-parse --short HEAD 2>/dev/null); dirty_after=$$(git status --porcelain); \
	moved=""; \
	if [ "$$head_after" != "$$head_before" ]; then moved="HEAD went from $$head_before to $$head_after"; fi; \
	if [ "$$dirty_after" != "$$dirty" ]; then \
		moved="$${moved:+$$moved, and }the working tree changed while the run was going"; \
	fi; \
	runs_wanted=$$($(MAKE) -n test 2>/dev/null | grep -cE '$(CHECK_LOG_RUN_PATTERN)' || true); \
	runs_had=$$(grep -cE '$(CHECK_LOG_RUN_PATTERN)' "$$log" || true); \
	cached=$$(grep -cE '$(CHECK_LOG_CACHED_PATTERN)' "$$log" || true); \
	cached_field=""; \
	if [ "$$cached" -gt 0 ]; then cached_field=" cached=$$cached"; fi; \
	reached=""; wall_field="wall=$${wall}s"; wall_line="wall-time-seconds: $$wall"; \
	if [ "$$runs_wanted" -eq 0 ]; then \
		reached=" SUITE-REACH-UNKNOWN: the test target's own go test runs could not be counted"; \
	elif [ "$$runs_wanted" -gt 0 ] && [ "$$runs_had" -lt "$$runs_wanted" ]; then \
		wall_field="wall=partial"; \
		wall_line="wall-time-seconds: partial $$wall ($$runs_had of $$runs_wanted go test runs reached)"; \
		reached=" SUITE-NOT-REACHED: $$runs_had/$$runs_wanted go test runs produced results, $${wall}s is partial"; \
	elif [ "$$runs_wanted" -gt 0 ]; then \
		reached=" go-test-runs=$$runs_had/$$runs_wanted"; \
	fi; \
	echo "$$wall_line" >> "$$log"; \
	echo "go-test-runs: $$runs_had/$$runs_wanted" >> "$$log"; \
	echo "cached-test-runs: $$cached" >> "$$log"; \
	echo "tree-at-end: $${moved:-unchanged}" >> "$$log"; \
	echo "exit: $$status" >> "$$log"; \
	mark="commit=$$head_before$${dirty:+ DIRTY-TREE}"; \
	slowest=$$(grep -E '^--- (PASS|FAIL): ' "$$log" \
		| sed -E 's/^--- (PASS|FAIL): ([^ ]+) \(([0-9.]+)s\)/\3 \2/' \
		| sort -rn | head -5 | awk '{ printf "%s%s %ss", (NR>1 ? ", " : ""), $$2, $$1 }'); \
	slow="$${slowest:+ slowest: $$slowest}"; \
	if [ $$status -eq 0 ]; then \
		verdict="check-log: PASS exit=0 $$wall_field $$mark log=$$log$$reached$$cached_field$$slow"; \
	else \
		failed=$$(grep -E '^[[:space:]]*--- FAIL: ' "$$log" | sed -E 's/^[[:space:]]*--- FAIL: ([^ ]+).*/\1/' \
			| sort -u | tr '\n' ' ' | sed 's/ $$//'); \
		failed=$${failed:-(no --- FAIL line: a build, lint or timeout failure, see the log)}; \
		verdict="check-log: FAIL exit=$$status $$wall_field $$mark log=$$log$$reached$$cached_field$$slow failed: $$failed"; \
	fi; \
	if [ -n "$$moved" ]; then \
		echo "$$verdict MEASURED-TWO-TREES: $$moved -- this run says nothing about either"; \
		if [ $$status -eq 0 ]; then exit 3; fi; \
		exit $$status; \
	fi; \
	echo "$$verdict"; \
	exit $$status

# The vulnerability database changes under a tree that is standing still. Three times in October the
# check-vuln group went red on an advisory nobody here had caused, and all three were discovered by
# collision with whatever task was in flight. Each was detectable in the sixty-one seconds that group
# costs, and the last one spent a full 1892-second gate to deliver the same two advisory ids
# (task THE-DATABASE-CHANGES-UNDER-THE-TREE). Three occurrences of one shape in one month is a
# missing mechanism, not inattention.
#
# Asking on a cadence is not the same as asking more often. What is wanted is that the answer already
# exists when a task begins, and that going stale is visible. So this is not a target somebody has to
# remember to run; it is a target that says when it last ran.
#
# A scheduled CI workflow is the obvious instrument and is the wrong one here: this tree pushes rarely
# and works locally, so a nightly run would answer about a commit that is not the one on the desk. The
# cadence has to be local, which is why the record is local too.
#
# Outside check, and check-vuln is untouched: the gate goes on asking exactly what it asked. The risk
# this carries is becoming ritual, because a target nobody runs is worse than none at all -- it reads
# as coverage. Two things answer that. The empty state announces itself instead of printing zero days,
# since "never asked" and "asked today" are opposite facts and zero is the reading that loses the
# difference, the same distinction merge-screen's exit 2 exists for. And the age is printed before the
# scan runs, where whoever typed the command is still looking.
#
# The age comes from a plain YYYY-MM-DD date converted by a days-from-civil routine in awk, not from
# an epoch stamp and not from `date -d`. Two reasons, and they point the same way: `date -d` is GNU
# and this tree is developed on macOS, and the date is the field a person reads, so it is the field
# they can edit when they want to exercise the staleness path.
#
# One surprise worth writing down, met while building this: `make -n vuln-watch` runs the recipe
# instead of printing it. That is make's documented treatment of any recipe line containing $(MAKE),
# which it executes even under -n so that a recursive build can be dry-run end to end. check-log has
# the same property through CHECK_LOG_CMD. So -n is not the way to inspect this target, and a run
# that looks like a dry run still writes the record.
VULN_WATCH_DIR ?= $(HOME)/peart-vuln-watch

.PHONY: vuln-watch
vuln-watch: ## Ask the vulnerability database on its own cadence, printing how long since the last time
	@mkdir -p "$(VULN_WATCH_DIR)" || exit 2; \
	dir=$$(cd "$(VULN_WATCH_DIR)" && pwd -P); repo=$$(pwd -P); \
	case "$$dir/" in "$$repo"/*) \
		if ! git check-ignore -q "$$dir"; then \
			rmdir "$(VULN_WATCH_DIR)" 2>/dev/null; \
			echo "vuln-watch: VULN_WATCH_DIR ($$dir) is versioned, so the record would be committed;" \
				"point it at a directory the repository ignores, or outside it"; exit 2; \
		fi;; \
	esac; \
	record="$$dir/last-run"; \
	today=$$(date '+%Y-%m-%d'); \
	here=$$(git rev-parse --short HEAD 2>/dev/null); \
	if [ ! -f "$$record" ]; then \
		echo "vuln-watch: nothing on record, so there is no age to report. This is the first time the"; \
		echo "  question is asked here, which is not the same fact as having asked it today."; \
	else \
		was=$$(sed -n 's/^last-run: //p' "$$record"); \
		was_commit=$$(sed -n 's/^commit: //p' "$$record"); \
		was_verdict=$$(sed -n 's/^verdict: //p' "$$record"); \
		case "$$was" in \
		[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]) \
			age=$$(awk -v a="$$was" -v b="$$today" \
				'function days(s,   y,m,d,era,yoe,doy,doe) { \
					y = substr(s,1,4)+0; m = substr(s,6,2)+0; d = substr(s,9,2)+0; \
					if (m <= 2) { y--; m += 12 } \
					era = int((y >= 0 ? y : y - 399) / 400); \
					yoe = y - era * 400; \
					doy = int((153 * (m - 3) + 2) / 5) + d - 1; \
					doe = yoe * 365 + int(yoe / 4) - int(yoe / 100) + doy; \
					return era * 146097 + doe - 719468; \
				} \
				BEGIN { print days(b) - days(a) }'); \
			echo "vuln-watch: last asked $$age day(s) ago, on $$was at $${was_commit:-an unrecorded commit}," \
				"verdict $${was_verdict:-unrecorded}";; \
		*) \
			echo "vuln-watch: there is a record at $$record but its last-run field does not read as a"; \
			echo "  YYYY-MM-DD date, so the age is unknown. Saying so beats computing an age from it.";; \
		esac; \
	fi; \
	echo "vuln-watch: asking now, at $${here:-an unknown commit}"; \
	$(MAKE) --no-print-directory check-vuln; status=$$?; \
	verdict=pass; [ $$status -eq 0 ] || verdict=fail; \
	{ echo "# Written by 'make vuln-watch'; the repository does not track this file."; \
		echo "# last-run is the field the age is computed from, and the one to edit by hand to"; \
		echo "# exercise the staleness path."; \
		echo "last-run: $$today"; \
		echo "commit: $${here:-unknown}"; \
		echo "verdict: $$verdict"; } > "$$record"; \
	echo "vuln-watch: recorded $$today at $${here:-unknown}, verdict $$verdict, in $$record"; \
	exit $$status

# Pre-merge triage, and deliberately outside check (task THE-TRIAL-MERGE-RUNS-THE-GUARDS). On
# 2026-10-15 two branches that were green apart failed together: one added a bare chromedp.Run in a
# test file, the other added the guard that refuses exactly that, and neither could see the other.
# Two parallel greens do not add up to one green, and the rule that follows from it was prose, which
# depends on someone remembering.
#
# It runs the real target rather than extracting each guard's pattern, for two reasons. Three of
# check-go's guards are not grep at all -- ci-parity-guard and store-mode-guard are Go programs, and
# emdash-guard compares against a baseline no pattern expresses -- so a pattern-based triage reaches
# only some of them and cannot say which. And extracting patterns needs a guard-to-pattern registry
# kept by hand, which is the thing that failed silently twice on the same day.
#
# check-go and not check: it is the group that needs only the Go toolchain, golangci-lint and
# gitleaks, so it runs in a worktree created a second ago with no preparation, and it is where the
# guards live. About a minute per branch against the full gate's twenty-seven, which is what decides
# whether anyone runs it.
#
# It does not replace the full gate on the merged tree before accepting a merge: interaction at the
# test level does not show up in check-go.
#
# The inner check-go gets a golangci-lint cache of its own, inside the scratch directory the trap
# already removes, and that is not tidiness: without it this target poisons the cache of whoever ran
# it. golangci-lint keys results by package content, and the worktree's content is byte-identical to
# the real tree for every package a branch does not touch, so a later run in the real tree is served
# the cached diagnostics of the worktree, carrying absolute paths into a directory that no longer
# exists. The nolint processor then cannot open those files to read the //nolint directives, and the
# suppressed findings come back. Observed on 2026-10-16: `make lint` in the working tree reporting six
# G204 the source had silenced for months, each one positioned in a deleted /var/folders/.../tree
# path, and green again after `golangci-lint cache clean`.
#
# Three exit statuses, because the target has three results and two statuses would hide one of them
# (task THE-TRIAL-MERGE-RUNS-THE-GUARDS, addendum): 0 when every branch outside main was screened and
# passed, 1 when at least one was screened and failed a check, 2 when nothing screened failed but at
# least one branch could not be screened at all, which is a conflicting trial merge or a worktree that
# could not be created. A failure outranks a branch that was not screened, so a run with both is 1.
#
# The distinction is the point. "I measured and it is clean" and "I could not measure" are opposite
# facts, and a caller reading 0 for a conflicting branch would be told the guards had cleared code no
# guard ever saw. This repository has paid for that confusion once already, when the browser census
# spent six weeks printing zero and nobody could tell an absent browser from an uncounted one.
#
# The universe screened is refs/heads/, because that is what `git branch --no-merged` reads: local
# branches, no remote ones. Today that is everything, since nothing here is pushed. The day origin
# carries someone else's branch, screening it needs a `git fetch` run by hand first, by whoever runs
# this: a triage target does not reach the network on its own.
#
# The other limit, in the same spirit: each branch is trial-merged against main and never against
# another branch, so a conflict between two open branches is invisible here by construction. Two
# greens say both merge cleanly into main, one at a time, and say nothing about merging both. The
# answer to that is the order they are rebased in, not this target, and `git log --oneline
# main..<branch>` for each open branch is what tells a chain (one fast-forward brings all of them)
# from a fan (rebase from the second onwards).
.PHONY: merge-screen
merge-screen: ## Trial-merge every branch not yet in main and run check-go on each result
	@set -u; \
	branches=$$(git branch --no-merged main --format='%(refname:short)'); \
	if [ -z "$$branches" ]; then \
		echo "merge-screen: no branch outside main, nothing to screen"; \
		exit 0; \
	fi; \
	total=$$(printf '%s\n' "$$branches" | wc -l | tr -d ' '); \
	echo "merge-screen: $$total branch(es) outside main, screening each against main in a throwaway worktree"; \
	scratch=$$(mktemp -d) || exit 2; \
	wt="$$scratch/tree"; \
	trap 'git worktree remove --force "$$wt" >/dev/null 2>&1; rm -rf "$$scratch"' EXIT INT TERM HUP; \
	n=0; failed=0; unscreened=0; green=0; \
	for branch in $$branches; do \
		n=$$((n + 1)); \
		rm -rf "$$wt"; \
		if ! git worktree add --detach "$$wt" main >/dev/null 2>&1; then \
			echo "merge-screen: [$$n/$$total] $$branch -- could not create the worktree, not screened"; \
			unscreened=$$((unscreened + 1)); continue; \
		fi; \
		if ! ( cd "$$wt" && git merge --no-ff --no-commit "$$branch" ) >/dev/null 2>&1; then \
			files=$$(cd "$$wt" && git diff --name-only --diff-filter=U | sed 's/^/      /'); \
			echo "merge-screen: [$$n/$$total] $$branch -- CONFLICTS with main, not screened"; \
			printf '%s\n' "$${files:-      (the merge stopped for a reason git did not list as a conflicted path)}"; \
			unscreened=$$((unscreened + 1)); \
			git worktree remove --force "$$wt" >/dev/null 2>&1; \
			continue; \
		fi; \
		log="$$scratch/$$n.log"; \
		start=$$(date +%s); \
		( cd "$$wt" && MAKEFLAGS= MAKELEVEL= GOLANGCI_LINT_CACHE="$$scratch/lintcache" \
			make --no-print-directory check-go ) > "$$log" 2>&1; \
		status=$$?; \
		wall=$$(( $$(date +%s) - start )); \
		if [ $$status -eq 0 ]; then \
			echo "merge-screen: [$$n/$$total] $$branch -- green (check-go in $${wall}s)"; \
			green=$$((green + 1)); \
		else \
			culprit=$$(sed -nE 's/^g?make(\[[0-9]+\])?: \*\*\* \[([^]]*)\].*/\2/p' "$$log" | head -1); \
			culprit=$${culprit:-(make named no target, see the lines below)}; \
			echo "merge-screen: [$$n/$$total] $$branch -- FAILED $$culprit (check-go in $${wall}s)," \
				"last 15 lines of its output:"; \
			tail -n 15 "$$log" | sed 's/^/      /'; \
			failed=$$((failed + 1)); \
		fi; \
		git worktree remove --force "$$wt" >/dev/null 2>&1; \
	done; \
	echo "merge-screen: $$green green, $$failed failed, $$unscreened not screened, of $$total"; \
	if [ $$failed -gt 0 ]; then exit 1; fi; \
	if [ $$unscreened -gt 0 ]; then exit 2; fi; \
	exit 0

.PHONY: fmt
fmt: ## Format the code
	gofmt -w .
	goimports -w .

.PHONY: fmt-check
fmt-check: ## Fail if the code is not formatted, or if gofmt is not there to say
	@command -v gofmt >/dev/null 2>&1 || { \
		echo "gofmt is not in PATH, so the formatting was not checked -- which is not the same thing"; \
		echo "as being formatted. This target used to pass here: the command substitution came back"; \
		echo "empty, the emptiness read as 'nothing unformatted', and a machine without Go ran the"; \
		echo "whole gate green with nobody checking. A missing tool is a red, never a pass."; \
		exit 1; \
	}
	@out=$$(gofmt -l .); \
	if [ -n "$$out" ]; then echo "not gofmt'd:"; echo "$$out"; exit 1; fi

.PHONY: line-length
# 120 columns, enforced rather than requested (see CLAUDE.md) -- but only on a line whose own
# signature (relative path + raw text, never line number, which shifts on an unrelated edit) is
# not already grandfathered in .line-length-allow. That file is 708 pre-existing violations as of
# task CI-GREEN, committed once rather than reformatted; this target only fails on a genuinely new
# violation, or a legacy line whose content changed (touching it drops its old signature, so it
# must then meet the same 120-column bar any new line does -- the ratchet). Excludes .claude/,
# absent from the CI's own clean checkout, so a local scratch file there never desyncs the two.
#
# It asks in both directions, which it did not until task THE-BASELINE-SHRINKS-OR-THE-GATE-SAYS-SO.
# Asking only the first question let the baseline hold signatures matching no line in the tree: 90
# of 658 by the time anyone counted, because fixing a legacy line retires its signature and nothing
# made anyone delete it. A ratchet nothing measures is a description, not a mechanism, and the cost
# is paid twice over: the number stops being the real debt, and whoever writes that exact line again
# is forgiven for a decision nobody took. emdash-guard has had the second question since it was
# written; this is the same question in the same shape, and the 90 went out in the same change.
line-length: ## 120 columns on every .go line not grandfathered in .line-length-allow
	@current=$$(grep -rn '.\{121,\}' --include='*.go' . 2>/dev/null \
		| grep -v '^\./\.claude/' \
		| sed 's|^\./||' \
		| awk -F: '{ file=$$1; content=$$0; sub(/^[^:]*:[^:]*:/, "", content); print file "\t" content }' \
		| sort -u); \
	baseline=$$(grep -v '^#' .line-length-allow 2>/dev/null | sort -u); \
	if [ -z "$$current" ]; then new=""; \
	else new=$$(comm -23 <(printf '%s\n' "$$current") <(printf '%s\n' "$$baseline")); fi; \
	dead=$$(comm -13 <(printf '%s\n' "$$current") <(printf '%s\n' "$$baseline")); \
	held=$$(grep -vc '^#' .line-length-allow 2>/dev/null || echo 0); \
	if [ -n "$$new" ]; then \
		echo "lines above 120 columns, not grandfathered in .line-length-allow:"; \
		printf '%s\n' "$$new"; \
		echo "fix the line to <=120 columns, or if it is genuine pre-existing debt you only touched"; \
		echo "in passing, run 'make line-length-baseline' to re-grandfather it."; \
	fi; \
	if [ -n "$$dead" ]; then \
		[ -n "$$new" ] && echo; \
		echo "a signature in .line-length-allow that no longer covers any line:"; \
		printf '%s\n' "$$dead"; \
		echo "nothing is broken and this is not about column width: the line this forgave was shortened,"; \
		echo "renamed or deleted, so the forgiveness is spent. Delete the signature above from"; \
		echo ".line-length-allow in the same commit, and the baseline shrinks, which is the only promise"; \
		echo "its header makes ($$held signature(s) right now). Left in place it costs twice: the number"; \
		echo "stops measuring the real debt, and anyone writing that exact line again passes unchallenged."; \
		echo; \
		echo "'make line-length-baseline' regenerates the file, which is the quickest way when several"; \
		echo "signatures retired at once. It only ever removes a signature, never adds one, as long as"; \
		echo "the first list above is empty."; \
	fi; \
	if [ -n "$$new" ] || [ -n "$$dead" ]; then exit 1; fi

.PHONY: emdash-baseline
emdash-baseline: ## Regenerate .emdash-allow from the current tree (only ever to shrink it)
	@{ \
		echo "# Grandfathered em-dashes in the Portuguese prose under docs/, docs/adr/ included"; \
		echo "# (see the Makefile's 'emdash-guard')."; \
		echo "# One signature per inherited line, <relative path>\t<raw line text>, sorted and unique --"; \
		echo "# never by line number, which shifts on any unrelated edit. This list only shrinks, and the"; \
		echo "# guard now holds it to that in both directions: editing an inherited line changes its text"; \
		echo "# and so retires its signature, putting the line under the rule like any other, and a"; \
		echo "# signature left here covering no line fails the gate until it is deleted."; \
		echo "# They were not converted in bulk: the right replacement differs sentence by sentence, so"; \
		echo "# whoever edits a paragraph converts that paragraph's dash."; \
		grep -n '—' $(EMDASH_DOCS) 2>/dev/null \
			| awk -F: '{ file=$$1; content=$$0; sub(/^[^:]*:[^:]*:/, "", content); print file "\t" content }' \
			| sort -u; \
	} > $(EMDASH_ALLOW)
	@echo "emdash-baseline: $$(grep -vc '^#' $(EMDASH_ALLOW)) signature(s) in $(EMDASH_ALLOW)"

.PHONY: line-length-baseline
line-length-baseline: ## Regenerate .line-length-allow from the current tree
	@{ \
		echo "# Grandfathered pre-existing line-length debt (see the Makefile's 'line-length' target)."; \
		echo "# One signature per legacy violation, <relative path>\t<raw line text>, sorted and unique --"; \
		echo "# never by line number, which shifts on any unrelated edit. This list only shrinks: fixing"; \
		echo "# or merely touching a legacy line removes its signature here, so it must then be <=120"; \
		echo "# columns like any new line (the ratchet). Regenerate after such a fix with this target."; \
		echo "# The guard holds the list to that in both directions: a signature here covering no line in"; \
		echo "# the tree fails the gate until it is deleted, so the list only ever shrinks."; \
		grep -rn '.\{121,\}' --include='*.go' . 2>/dev/null \
			| grep -v '^\./\.claude/' \
			| sed 's|^\./||' \
			| awk -F: '{ file=$$1; content=$$0; sub(/^[^:]*:[^:]*:/, "", content); print file "\t" content }' \
			| sort -u; \
	} > .line-length-allow

.PHONY: vet
vet: ## go vet
	$(GO) vet ./...

.PHONY: toolchain-pin-check
# golangci-lint and govulncheck are prebuilt binaries with their own go/types, compiled against one
# specific toolchain. Pointed, via `go list`, at a GOROOT from a newer minor version -- the ordinary
# state of a dev machine whose own `go` on PATH is ahead of go.mod's toolchain line -- they panic
# instead of just analysing fresher code, rather than fail cleanly or skip. Forcing GOTOOLCHAIN to the
# exact pin avoids that (go.mod's own comment above `toolchain` has the full story); this preflight is
# what stops either target from silently not running at all when the pinned toolchain cannot be
# resolved, which is the failure task TOOLCHAIN-PARITY exists to close: `make check` passing green
# without lint or vuln ever actually executing.
#
# This half is what both of them need and neither owns, so it is its own target and each tool's own
# preflight depends on it. The split is task THE-PREFLIGHT-ASKS-ONLY-FOR-ITS-OWN-TOOL, and the defect
# it repairs is that there was no split: one preflight demanded the pin, golangci-lint AND govulncheck,
# unconditionally, and both `lint` (in check-go) and `vuln` (in check-vuln) depended on it. A CI job
# installs the tool its own group uses, which is the right arrangement, so the job running
# `make check-go` failed for the missing govulncheck and the job running `make check-vuln` failed for
# the missing golangci-lint -- each one refused by the other group's tool, before executing what it
# came to execute. From ca9701c (2026-09-08), which introduced the preflight already asking for both,
# until this split, no push passed CI and the vulnerability job never reached govulncheck once. It
# stayed invisible locally because a dev machine has both installed, and ci-parity-guard does not see
# it either: that guard asks whether every gate group is named as `make <group>` by some workflow,
# which was true throughout. Naming is not executability.
#
# The principle, stated so the next preflight follows it: a preflight asks for what its own target
# needs. Demanding another group's tool turns every specialised environment -- and a CI job is exactly
# that -- into a guaranteed refusal, and it was only ever convenient because one laptop has everything.
toolchain-pin-check: ## Preflight shared by lint/vuln: go on PATH and go.mod's toolchain pin resolvable
	@command -v $(GO) >/dev/null 2>&1 || { \
		echo "$(GO) is not in PATH. The pinned toolchain is read out of go.mod with '$(GO) mod edit',"; \
		echo "so without the binary there is nothing to read it with -- this is a missing tool, not a"; \
		echo "missing line in go.mod."; \
		exit 1; \
	}
	@if [ -z "$(GO_TOOLCHAIN_PIN)" ]; then \
		echo "go.mod has no 'toolchain' line; lint/vuln have no pinned Go version to run under"; \
		exit 1; \
	fi
	@if ! GOTOOLCHAIN=$(GO_TOOLCHAIN_PIN) $(GO) version >/dev/null 2>&1; then \
		echo "cannot resolve pinned toolchain $(GO_TOOLCHAIN_PIN): no network to download it, and it"; \
		echo "is not already cached. Run 'GOTOOLCHAIN=$(GO_TOOLCHAIN_PIN) go version' once with"; \
		echo "network access to cache it, then retry."; \
		exit 1; \
	fi

.PHONY: lint-tool-check
# The version check here is a narrower gap the same gate-integrity review found: a local
# golangci-lint newer or older than CI's own pin can enable or disable whole linters CI never runs (or
# vice versa) -- a passing local `make lint` that still disagrees with CI, silently, because nothing
# ever compared the two. Comparing against CI_GOLANGCI_LINT_VERSION (read from .golangci-lint-version,
# the one place both sides read) closes that the same way the toolchain pin closes the Go version one.
lint-tool-check: toolchain-pin-check ## Preflight for lint: golangci-lint present, at the pinned version
	@command -v golangci-lint >/dev/null 2>&1 || { \
		echo "golangci-lint not found in PATH; see CONTRIBUTING.md's dev environment section"; \
		exit 1; \
	}
	@if [ -z "$(CI_GOLANGCI_LINT_VERSION)" ]; then \
		echo "$(GOLANGCI_LINT_VERSION_FILE) is missing or empty; there is no pin to compare against,"; \
		echo "and not having checked is not the same as agreeing. Restore it: one version, first line."; \
		exit 1; \
	fi
	@golangci_binary=$$(command -v golangci-lint 2>/dev/null); \
	local_version=$$(golangci-lint version 2>/dev/null | sed -n 's/.*has version \([0-9][0-9.]*\).*/\1/p'); \
	if [ "$$local_version" != "$(CI_GOLANGCI_LINT_VERSION)" ]; then \
		echo "golangci-lint version mismatch: local=$$local_version from $$golangci_binary,"; \
		echo "CI pins $(CI_GOLANGCI_LINT_VERSION)"; \
		echo "($(GOLANGCI_LINT_VERSION_FILE)); a different linter set locally than in CI is exactly the"; \
		echo "silent drift this preflight exists to catch. Install golangci-lint $(CI_GOLANGCI_LINT_VERSION)"; \
		echo "to match: https://golangci-lint.run/welcome/install/"; \
		echo "  PATH order is what decided that file: another copy of the tool can sit further"; \
		echo "  along PATH, and an install that writes to a different directory leaves this"; \
		echo "  reading unchanged."; \
		exit 1; \
	fi

.PHONY: vuln-tool-check
# govulncheck has no pinned version to compare: it is installed at @latest (CONTRIBUTING.md, and the
# CI job's own install step), because a vulnerability scanner older than its own database is the one
# tool in this gate whose newest version is always the right one. Presence is therefore the whole
# check, and it is not a formality: without it `make vuln` would be a target that cannot run, and the
# whole point of a preflight here is that a gate which cannot run must say so instead of passing.
vuln-tool-check: toolchain-pin-check ## Preflight for vuln: govulncheck on PATH
	@command -v govulncheck >/dev/null 2>&1 || { \
		echo "govulncheck not found in PATH; run: go install golang.org/x/vuln/cmd/govulncheck@latest"; \
		exit 1; \
	}

.PHONY: vuln-python-tool-check
# pip-audit is not pinned, and that is the same classification that keeps govulncheck at @latest
# rather than an oversight to repair: this is a check moved to the world, whose result changes when
# the world changes instead of when the code does. A vulnerability scanner older than its own
# database is the one kind of tool in this gate whose newest version is always the right one, and a
# pinned one would report a quiet, stale green. Presence is therefore the whole check, and it is not
# a formality: without it `make vuln-python` would be a target that cannot run, and a gate which
# cannot run must say so instead of passing.
vuln-python-tool-check: ## Preflight for vuln-python: pip-audit on PATH
	@command -v pip-audit >/dev/null 2>&1 || { \
		echo "pip-audit not found in PATH; run: pipx install pip-audit (or pip install pip-audit)"; \
		echo; \
		echo "It audits render/requirements.txt, the sidecar's pinned Python tree, against the"; \
		echo "advisory databases. It is deliberately unpinned: a scanner older than its own data"; \
		echo "reports a stale green, which is the one answer a vulnerability gate must not give."; \
		exit 1; \
	}

.PHONY: toolchain-check
# Every tool preflight at once, which is what a dev machine wants to ask and what CONTRIBUTING.md
# tells a newcomer to run. No CI job depends on it, deliberately: a job that asked for all five would
# be back to the defect the split above repairs, a target refused for a requirement that is not its
# own.
#
# The principle, which is what decides the sixth tool without anybody having to ask: this target asks
# for every tool the gate needs installed. Adherence is NOT the shared dependency on
# toolchain-pin-check any more. That used to be the rule, and it stopped being one the day
# vuln-python-tool-check joined by convenience, with the rule left behind: three of these five need
# no pin at all, because gitleaks reads files while the validator and pip-audit are Python, and none
# of the three analyses a GOROOT, which is the only thing the pin exists for.
#
# What survives is the argument that put vuln-python here, and it never was about pins: this target
# exists to be the thing worth running before starting, so a gate needing more tools than it vouches
# for answers a newcomer with a green followed by a red from the next command. It was two against
# three, then three against five, and the same sentence was true both times. The list being the
# gate's own is what makes it false for good.
#
# So a sixth tool the gate needs goes here, with its own preflight, and whether it shares the pin
# decides nothing. Each target still asks only for the tool it uses; this one is the union, and the
# union is not a shortcut any of them may take.
toolchain-check: lint-tool-check vuln-tool-check vuln-python-tool-check secrets-tool-check spec-tool-check ## Preflight for every tool the gate needs installed, for a dev machine

.PHONY: lint
lint: lint-tool-check ## golangci-lint
	GOTOOLCHAIN=$(GO_TOOLCHAIN_PIN) golangci-lint run

.PHONY: js-syntax
# EDITOR-ADJUST (e78d7a0) shipped a module a stray backtick inside a template literal's own raw
# content had invalidated -- every screen that imported it rendered blank, caught by the browser
# suite but only after a full run. cmd/peart's js-syntax subcommand parses every web/js and
# web/portal/js module as an ES module (import/export included) in about a second, failing on the
# first one that does not parse and naming it -- not lint, not style, only "is this JavaScript at
# all." web/vendor and web/portal/vendor are third-party and never walked: they sit outside both
# directories this checks, not filtered out of them.
js-syntax: ## Parse every application JS module (ESM), catching a syntax error before the browser suite
	$(GO) run ./cmd/peart js-syntax

# STRIP_CSS_COMMENTS blanks /* ... */ across lines, so dead-css reads selectors and never a class
# name a comment merely mentions. Three names in this stylesheet are only ever written in prose
# (.peart-field-hint, .peart-finding-create-actions, .peart-row--expanded), and a sweep that counted
# those as declared would demand the deletion of rules that do not exist.
define STRIP_CSS_COMMENTS
{
  line = $$0; out = ""
  while (length(line) > 0) {
    if (incomment) {
      p = index(line, "*/")
      if (p == 0) { line = ""; break }
      line = substr(line, p + 2); incomment = 0
    } else {
      p = index(line, "/*")
      if (p == 0) { out = out line; line = ""; break }
      out = out substr(line, 1, p - 1); line = substr(line, p + 2); incomment = 1
    }
  }
  print out
}
endef
export STRIP_CSS_COMMENTS

.PHONY: dead-css
# A class selector in web/*.css whose name nothing emits. Commit 5061d4e renamed the severity bar's
# classes to drop a "cockpit" prefix that no longer fitted and stopped halfway: five background
# rules kept the old name, matched nothing, and the bar rendered as an empty outline on two screens
# for weeks. Both screens' tests passed throughout, because they asserted the classes and the widths
# and never the computed colour. A rule that matches nothing is invisible to every test there is,
# which is why it needs a gate of its own rather than a better test.
#
# Interpolation is understood, and has to be: a name emitted as class="peart-foo--$${severity}"
# leaves only "peart-foo--" in the source, so every variant is covered by that prefix. Without this
# the sweep reports 64 names on a clean tree, about 86% of them that same correct pattern, and a
# gate whose output is mostly noise is one people learn to skip.
#
# What it cannot see: a name built by concatenation ("peart-" + kind), or held in a constant and
# passed to classList.add. Neither exists for a peart- class today -- checked when this was written,
# and nav-state.js's own two constants are app--*, not peart-* -- but a rule reachable only that way
# would be reported here as dead. Emit class names as literals, or as a literal prefix plus an
# interpolation, and this stays accurate.
#
# The other half of the idea, "a class emitted with no rule to style it", is deliberately NOT here.
# Measured on the same tree: 63 findings, and almost all of them structural, because this codebase
# uses unstyled classes as test addresses on purpose -- .peart-finding-edit, .peart-evidence-save,
# .peart-findings-clear-filters and their kind take their look from .peart-button and carry their own
# name only so a test can click them. A gate that fails a deliberate pattern is wrong by
# construction.
#
# No allowlist, on purpose. .line-length-allow exists because 708 inherited violations left a
# ratchet as the only realistic route; this started at nine names -- twenty rule blocks, deleted in
# the commit before this one -- and a file of exceptions born with nine lines is a file born to
# grow. One rule, no exceptions: a CSS rule that matches nothing does not go in.
dead-css: ## Fail on a class selector in web/*.css that nothing in web/js or web/*.html emits
	@sources=$$(find web/js web/portal -name '*.js' 2>/dev/null; ls web/*.html web/portal/*.html 2>/dev/null); \
	if [ -z "$$sources" ]; then \
		echo "dead-css found no source to read: no .js under web/js or web/portal, and no .html beside"; \
		echo "them. With nothing emitting class names, every selector in the stylesheets would look"; \
		echo "dead, so this is a broken sweep and not a clean tree -- and an empty list would otherwise"; \
		echo "leave 'cat' with no argument, reading stdin and hanging the gate instead of failing it."; \
		exit 1; \
	fi; \
	emitted=$$(cat $$sources | grep -o 'peart-[A-Za-z0-9_-]*' | sort -u); \
	prefixes=$$(cat $$sources | grep -o 'peart-[A-Za-z0-9_-]*\$${' | sed 's/\$${$$//' | sort -u); \
	declared=$$(awk "$$STRIP_CSS_COMMENTS" web/*.css web/portal/*.css 2>/dev/null \
		| grep -o '\.peart-[A-Za-z0-9_-]*' | sed 's/^\.//' | sort -u); \
	if [ -z "$$declared" ]; then \
		echo "dead-css found no declared selector to judge: nothing matching .peart-* in web/*.css or"; \
		echo "web/portal/*.css. This is the same broken sweep the source list refuses above, from the"; \
		echo "other side -- a glob that matches nothing is passed through literally, the 2>/dev/null"; \
		echo "swallows awk's complaint about the file that is not there, and an empty list would walk"; \
		echo "a loop with no iterations and approve. Nothing to judge is not the same as nothing dead."; \
		exit 1; \
	fi; \
	dead=""; \
	for name in $$declared; do \
		printf '%s\n' "$$emitted" | grep -qx "$$name" && continue; \
		covered=no; \
		for prefix in $$prefixes; do \
			case "$$name" in $$prefix*) covered=yes; break;; esac; \
		done; \
		[ "$$covered" = yes ] || dead="$$dead.$$name\n"; \
	done; \
	if [ -n "$$dead" ]; then \
		echo "CSS class selectors nothing emits (see the Makefile's 'dead-css' target):"; \
		printf "$$dead" | sed 's/^/  /'; \
		echo "delete the rule, fix the name it was renamed away from, or -- if the class is emitted in a"; \
		echo "way this sweep cannot read, such as a concatenated name or a constant handed to"; \
		echo "classList.add -- teach the sweep: give the emitting code the literal prefix it looks for."; \
		exit 1; \
	fi

.PHONY: secrets-tool-check
# gitleaks is the one tool check-go uses that is neither the Go distribution nor golangci-lint, and
# until task EVERY-GROUP-DECLARES-THE-TOOL-IT-USES it was the group's one undeclared requirement:
# secrets simply ran the binary, so ci-parity-guard could not see that check-go needs it and a job
# without it would have failed on "command not found" instead of on a secret.
#
# Not a prerequisite of toolchain-pin-check, deliberately. That pin exists for the prebuilt binaries
# that analyse a GOROOT (golangci-lint, govulncheck) and gitleaks reads files, not Go types; demanding
# the pin resolve here would be the same defect THE-PREFLIGHT-ASKS-ONLY-FOR-ITS-OWN-TOOL undid, one
# target refused for a requirement that is not its own.
secrets-tool-check:
	@command -v gitleaks >/dev/null 2>&1 || { \
		echo "gitleaks not found in PATH, and the secret sweep is not skipped when it cannot run:"; \
		echo "a gate that passes without having looked reads as a verdict that there is no secret."; \
		echo "Install it with: go install github.com/zricethezav/gitleaks/v8@v$(CI_GITLEAKS_VERSION)"; \
		exit 1; \
	}
	@if [ -z "$(CI_GITLEAKS_VERSION)" ]; then \
		echo "$(GITLEAKS_VERSION_FILE) is missing or empty, so there is no pin to compare against, and"; \
		echo "not having checked is not the same as agreeing. Restore it: one version, first line."; \
		exit 1; \
	fi
	@gitleaks_binary=$$(command -v gitleaks 2>/dev/null); \
	local_version=$$($(GO) version -m "$$gitleaks_binary" 2>/dev/null | \
		sed -n 's|^[[:space:]]*mod[[:space:]]*github.com/zricethezav/gitleaks/v8[[:space:]]*\(v[^[:space:]]*\).*|\1|p'); \
	if [ -z "$$local_version" ]; then \
		echo "cannot read which gitleaks is on PATH: $$gitleaks_binary carries no Go build info"; \
		echo "naming github.com/zricethezav/gitleaks/v8, and 'gitleaks version' reports nothing"; \
		echo "usable for a build that did not come from the project's release pipeline. Not knowing"; \
		echo "the version is not the same as it matching, so this is a red. The pin is a go install"; \
		echo "pin, so install it that way:"; \
		echo "  go install github.com/zricethezav/gitleaks/v8@v$(CI_GITLEAKS_VERSION)"; \
		echo "  PATH order is what decided that file: another copy of the tool can sit further"; \
		echo "  along PATH, and an install that writes to a different directory leaves this"; \
		echo "  reading unchanged."; \
		exit 1; \
	fi; \
	if [ "$$local_version" != "v$(CI_GITLEAKS_VERSION)" ]; then \
		echo "gitleaks version mismatch: local=$$local_version from $$gitleaks_binary, this tree"; \
		echo "pins v$(CI_GITLEAKS_VERSION)"; \
		echo "($(GITLEAKS_VERSION_FILE)). A newer gitleaks brings rules the pinned one does not have, so"; \
		echo "a local green over one version says nothing about the gate over the other, and a check"; \
		echo "whose result moves with the tool is no longer the moved-to-code check this one claims to"; \
		echo "be. Install the pinned version to match:"; \
		echo "  go install github.com/zricethezav/gitleaks/v8@v$(CI_GITLEAKS_VERSION)"; \
		echo "  PATH order is what decided that file: another copy of the tool can sit further"; \
		echo "  along PATH, and an install that writes to a different directory leaves this"; \
		echo "  reading unchanged."; \
		exit 1; \
	fi

.PHONY: secrets
# SAST (gosec, above) and secret detection are both moved-to-code checks: they only change result
# when the code does, so both belong in every commit's own check, not a schedule -- unlike the
# dependency CVE scanner (vuln, below), which is moved to the world and belongs in the nightly
# instead. .gitleaks.toml's own allowlist explains what it excludes and why.
#
# Two sweeps, because they answer different questions and the tree cannot answer the second
# (task THE-SECRET-SCAN-READS-THE-COMMITS-TOO). `dir` reads what is on disk, which is what the
# installation would ship. `git` reads the commits being offered, which is what a published
# repository exposes: a secret added in one commit and removed in the next is gone from the tree and
# permanent in the history, and until this target read commits nothing in the gate would have seen
# it. After publication this is the last check before a secret becomes public and irreversible.
#
# The window is WINDOW_BASE..HEAD, the same one sign-off-guard reads and for the same reason: it is
# what is about to be merged and pushed, and its cost is proportional to the queue rather than to the
# age of the repository. The base defaults to origin/main, which is what this read before the
# variable existed; why the CI has to state the window instead of deducing it from a ref the event
# has already moved is written above that variable. The full history is not in the gate; it is a
# measurement, run once before publication and recorded in that task's report (908 commits read
# without -m, 914 with, 0 findings).
#
# -m is what makes the sweep read a merge. `git log -p` shows no patch for a merge commit, so the
# content of a conflict resolution is invisible without it: measured on this history, the default
# invocation reads 908 of the 914 commits, and four of the six merges carry files that differ from
# both parents. A queue is normally one branch with no merge in it, so this costs nothing today and
# closes the hole on the day a queue has one.
#
# The config is passed explicitly rather than left to gitleaks' fourth precedence rule, which would
# resolve the same file from the target path. The contract is that both sweeps read the same
# configuration, and a contract that holds by coincidence of resolution order is not auditable.
#
# -v is what makes a red say where: without it gitleaks prints 'leaks found: 1' and nothing else,
# so the operator has to re-run by hand to learn which file or commit it meant, and this target's
# whole output goes into a check-log nobody re-reads. --redact comes with it and is not optional:
# the finding line would otherwise carry the secret itself into that log file, which is one more
# copy of it on disk, written by the check that exists to stop copies of it.
secrets: secrets-tool-check ## gitleaks over the working tree and over the commits in WINDOW_BASE..HEAD
	gitleaks dir . --no-banner --config .gitleaks.toml -v --redact
	@name='$(WINDOW_BASE)'; window="$${name#refs/remotes/}"; \
	if ! base=$$(git rev-parse --verify --quiet "$$name^{commit}"); then \
		echo "secrets: the window could not be determined, so no commit was read."; \
		echo "  '$$name' does not resolve to a commit, and $$window..HEAD is the"; \
		echo "  range this sweep reads. An unresolved boundary makes that range empty, and an empty"; \
		echo "  range would report every commit clean without having read one, so this is a red."; \
		echo "  With the default base, fix it with 'git fetch origin main'. With a base given through"; \
		echo "  WINDOW_BASE, the name above is what does not exist here, and the fix is to look at why:"; \
		echo "  after a force-push the event's own 'before' names a commit the remote no longer has."; \
		exit 1; \
	fi; \
	count=$$(git rev-list --count "$$base..HEAD"); \
	echo "secrets: reading the $$count commit(s) in $$window..HEAD, merges included"; \
	gitleaks git . --no-banner --config .gitleaks.toml -v --redact --log-opts "$$base..HEAD -m"

.PHONY: vuln
# The scan runs with -format json and its verdict is taken by vuln-exception-check, not by
# govulncheck's own exit code, because the gate now has one escape hatch: a dated exception in
# .govulncheck-exceptions. The checker is the thing that fails, and it fails three ways -- an
# unexcused finding, an exception past its date, and an exception for a finding that is gone.
#
# No pipe: govulncheck's status is captured into a variable before anything decides on it, and a
# scanner that did not run is a red of its own rather than an empty result that reads as green.
# -format json exits 0 even when findings exist, so the only nonzero status here is the scanner
# genuinely failing, which is exactly the case this branch exists to catch.
vuln: vuln-tool-check ## Known vulnerabilities in dependencies, minus the dated exceptions. Blocks the merge.
	@out=$$(mktemp); err=$$(mktemp); \
	GOTOOLCHAIN=$(GO_TOOLCHAIN_PIN) govulncheck -format json ./... > "$$out" 2> "$$err"; \
	scan=$$?; \
	if [ $$scan -ne 0 ]; then \
		echo "vuln: govulncheck exited $$scan, so there is no scan to judge:"; \
		sed 's/^/  /' "$$err"; \
		rm -f "$$out" "$$err"; \
		exit 1; \
	fi; \
	$(GO) run ./cmd/peart vuln-exception-check -json "$$out" -exceptions .govulncheck-exceptions; \
	verdict=$$?; \
	rm -f "$$out" "$$err"; \
	exit $$verdict

.PHONY: vuln-python
# The sidecar's half, in the shape the vuln target above established: JSON to a file, the scanner's
# status captured before any decision, no pipe, and the verdict belonging to a subcommand rather
# than to the scanner.
#
# Two inputs since task THE-DOCS-TOOLCHAIN-IS-RESOLVED-OR-DECLARED-OUT: render/requirements.txt,
# which is what the sidecar image installs by --require-hashes inside an image pinned by digest,
# and requirements-docs.txt, which is what builds the published handbook. Both are fully pinned and
# hash-locked, and the two sets are disjoint -- 13 distributions and 30, measured 2026-12-10 -- so a
# finding names a package that belongs to one of the files and not to both.
#
# One invocation with two -r rather than two invocations, and the reason is the shared exceptions
# file and not brevity. .pip-audit-exceptions is judged in three directions, and the third of them,
# an exception whose id the scanner no longer reports, is only correct over the union: judged per
# file, an exception written for an advisory in the docs tree would read as orphaned while the
# sidecar's file was the input, and the list that may only shrink would start refusing its own lines.
#
# render/requirements-test.txt is still left out, and the absence stays documented rather than
# silent: the sidecar's .txt is the only Python content that reaches production, while the test
# dependency (pytest, and nothing else) never leaves the machine that reads the gate. The line is
# harder to hold now that the handbook's toolchain is in, since that one does not reach production
# either; what separates them is that the docs tree builds an artefact which is published, and the
# test runner builds nothing. What the exclusion costs is measured and not guessed: PYSEC-2026-1845
# against pytest 8.4.2 was found by hand, in task THE-TEST-TOOLING-ADVISORY-CLOSES, and never by
# this gate.
#
# What this gate does not read, named here because a vulnerability gate that passes in silence is
# the one failure it cannot afford: pip-audit 2.10.1 drops a requirement that its own bootstrap
# environment already satisfies, and does not report it as skipped. It audits by building an
# isolated venv, upgrading pip, wheel and setuptools inside it, then running
# `pip install --dry-run --report` for the requirement files and reading that report's `install`
# array -- and pip omits from that array whatever the environment already has. setuptools pulls in
# packaging, so `packaging` is never audited: a file holding nothing but `packaging==26.4` and its
# two hashes audits as `{"dependencies": [], "fixes": []}` and prints "No known vulnerabilities
# found", under --strict too. Measured on 2026-12-10, down to pip's own report, which is also why
# the census below reads 42 distributions where the two files pin 43. The rule is the general one
# and not that package: anything pip, wheel or setuptools drag in is outside this gate. The
# document arrives well-formed, so none of the three refusals below can see it, and the defence --
# a census comparing pinned requirements against audited dependencies -- is not written yet.
#
# --require-hashes is what production uses, so it is what gets audited; it also implies no dependency
# resolution, which is correct for a fully pinned file and keeps the audit off the network for
# anything but the advisory database itself.
#
# pip-audit's status cannot be the verdict, and that is not a style choice: it exits 1 both when it
# finds advisories and when it fails to run, measured on 2026-12-09 against this file (findings: 1,
# missing input: 1, bad flag: 2). What separates the two is whether a readable document arrived, so
# an empty stdout is its own red with the scanner's stderr transcribed, a status outside its two
# documented outcomes is likewise red, and everything else is handed to the checker, whose fourth
# refusal covers a document that is present but not the shape this gate reads.
vuln-python: vuln-python-tool-check ## Known advisories in the pinned Python trees, minus the dated exceptions. Blocks the merge.
	@out=$$(mktemp); err=$$(mktemp); \
	pip-audit --require-hashes -r render/requirements.txt -r requirements-docs.txt -f json \
		> "$$out" 2> "$$err"; \
	scan=$$?; \
	if [ $$scan -gt 1 ]; then \
		echo "vuln-python: pip-audit exited $$scan, so there is no scan to judge:"; \
		sed 's/^/  /' "$$err"; \
		rm -f "$$out" "$$err"; \
		exit 1; \
	fi; \
	if [ ! -s "$$out" ]; then \
		echo "vuln-python: pip-audit exited $$scan and wrote no output, so there is no scan to judge:"; \
		sed 's/^/  /' "$$err"; \
		rm -f "$$out" "$$err"; \
		exit 1; \
	fi; \
	$(GO) run ./cmd/peart vuln-python-exception-check -json "$$out" -exceptions .pip-audit-exceptions; \
	verdict=$$?; \
	rm -f "$$out" "$$err"; \
	exit $$verdict

.PHONY: test
# Browser tests (chromedp) each launch a real Chrome. Running internal/webtest and
# internal/portaltest concurrently, as `go test ./...` does by default, makes them fight
# for CPU under -race and intermittently blow the per-test 20s deadline. Everything else
# stays parallel; the two browser packages run last, serialized with -p 1; their coverage
# is folded back into the same profile (both are -race, so both are covermode=atomic, and
# the two package sets are disjoint, so a single-header concatenation is a valid profile).
# -timeout 20m, on both invocations, replaced go test's 600s default, which internal/httpapi and
# internal/store cross on a two core runner purely on setup cost (a temporary SQLite file plus every
# migration under migrations/ per test, under -race -- `ls migrations/*.sql | wc -l` says how many
# that is on the day you ask). That was a band-aid, deliberately, and it is no longer what keeps
# those two packages inside the limit: task PROFILE-SLOW-TESTS cut the setup cost itself for the two
# that had crossed the default (internal/store and internal/httpapi), and task
# THE-TEMPLATE-MOVES-TO-A-LEAF did the same for internal/webtest, internal/portaltest and
# internal/report, through internal/storetest, which migrates once per test binary instead of once
# per test. What still migrates per test is internal/portal and the two cmd packages, none of which
# was ever near the default. Task THE-SECOND-WAVE-GETS-MEASURED measured what that costs, on
# 2026-11-26, one package at a time on an idle laptop under -race: internal/portal creates 117
# migrated databases inside a 196.553s wall, 81% of it; cmd/peart creates 48 inside 86.980s, of which
# 16 come through runMigrate and loadSQLSchema and convert to nothing, those two being production
# code whose whole job is to apply the migrations; cmd/peart-portal creates 1 inside 3.562s. None of
# the three is converted, and the measurement was deliberately the whole deliverable: converting
# internal/portal would leave internal/store the longest package here, and that one cannot take the
# same cure, because its wall is test work rather than setup.
#
# So for every package this paragraph names the limit is headroom now rather than a requirement. The
# number stays as it is: what the second invocation spends it on is the browser suite's own wall,
# which check-log measures run by run, and nothing measured here asks for a different ceiling.
# Raised to 30m (task LOCAL-FULL-SUITE-ROUTINE): the browser packages took 1149s against the 1200s
# ceiling, so a slightly busier machine lost the whole run to a timeout that was not a failure. It
# hides the suite growing, knowingly; check-log records the wall time of every run to keep that seen.
#
# -count=1 on both, so the gate cannot pass on a result it did not produce (task
# THE-GATE-CANNOT-PASS-WITHOUT-RUNNING). Measured on 2026-10-20: a make check came back green in 267
# seconds with internal/webtest and internal/portaltest both "(cached)", and the same tree under
# GOFLAGS=-count=1 ran 1712 seconds and failed. The cache was not working around the gate, it was
# obeying go1.26.9's own documented rule: `go help test` lists -coverprofile among the cacheable
# flags, next to -outputdir and -skip, so neither invocation above had anything disqualifying in it.
# Older releases did not list it, which is why this reads as a surprise. -count=1 is the idiomatic
# way to opt out, and the only one that is a property of the target rather than of the caller's
# environment.
#
# test-short keeps the cache deliberately: it is the local loop, and reusing a result there is the
# whole reason it returns in seconds.
#
# Flag order here is free, and the recipe is left as it stands only because nothing asks it to move.
# It used to be constrained: check_log_test.go asserted the two invocations by a literal prefix, so
# inserting -count=1 between two flags failed a test whose message spoke of verbosity, and the
# Makefile yielded rather than the test. Task THE-ASSERTION-NAMES-THE-PROPERTY-NOT-THE-ORDER turned
# that into a per-invocation token check over the expanded command, which is why this paragraph no
# longer quotes the command: the old literal appeared in this very comment, so the assertion matched
# its own documentation and went on passing with the flag deleted from the recipe outright. Measured,
# not inferred. A check satisfied by prose about itself is not a check.
test: ## Unit and integration tests, never served from the test cache
	$(GO) test -race $(TEST_VERBOSE) -count=1 -timeout 30m -coverprofile=coverage.out \
		$$($(GO) list ./... | grep -vE '/internal/(webtest|portaltest)$$')
	$(GO) test -race -p 1 $(TEST_VERBOSE) -count=1 -timeout 30m -coverprofile=coverage.browser.out \
		./internal/webtest/... ./internal/portaltest/...
	@tail -n +2 coverage.browser.out >> coverage.out && rm -f coverage.browser.out

.PHONY: test-short
# Fast local loop for a busy developer machine: -short makes every browser test skip
# itself (RequireChrome and the httpapi browser tests all honor testing.Short()), so this
# runs only the unit and integration tests, still under -race for full data-race coverage,
# and returns in seconds. The full browser suite is the CI gate's job (a dedicated runner
# with low contention), not this loop's. js-syntax is a prerequisite, not folded into the
# go test run below, because it costs about a second and would otherwise only be caught by
# the browser suite this loop deliberately skips.
test-short: js-syntax ## Fast local loop: unit+integration under -race, browser tests skipped
	$(GO) test -short -race -timeout 20m ./...

.PHONY: test-payloads
test-payloads: ## Only the hostile content corpus, across every output context
	$(GO) test -race -run 'TestPayload' ./...

.PHONY: spec-tool-check
# openapi-spec-validator is the contract half of the gate, and the same reasoning as secrets-tool-check
# applies: the target ran the validator directly, so nothing declared that check-spec needs it.
#
# Not a prerequisite of toolchain-pin-check either. This one does not touch Go at all -- the validator
# is Python, and the spec-diff beside it runs through `go run`, which needs the Go on PATH and not the
# pinned toolchain the prebuilt analysers need.
spec-tool-check:
	@command -v openapi-spec-validator >/dev/null 2>&1 || { \
		echo "openapi-spec-validator not found in PATH. The contracts in api/ are what both surfaces"; \
		echo "are diffed against, so a gate that skipped it would be comparing nothing."; \
		echo "Install it with: pip install openapi-spec-validator"; \
		exit 1; \
	}

.PHONY: spec
spec: spec-tool-check ## Validate the OpenAPI contracts, diff them against the registered routes, check nullability
	openapi-spec-validator api/openapi.yaml
	openapi-spec-validator api/openapi-portal.yaml
	# Diffs both surfaces' real registered routes against their own contract, -strict (task
	# EVIDENCE-CAPTION-EDIT): a route registered in code but never declared in the spec was already
	# always blocking; -strict additionally blocks the reverse, a route the spec declares but no
	# handler ever registers, now that PATCH /evidence/{evidenceId} -- the one route that gap had let
	# through -- is implemented. Contract and implementation are enforced against each other in both
	# directions, permanently: writing a route in the spec without shipping the handler in the same
	# PR (or the other way around) fails this gate rather than pass quietly. The same invocation also
	# compares nullability between api/schema-map.yaml's declared fields and the schema every
	# migration produces (task 5.13), internal surface only; that half has no -strict gate and always
	# fails on a real divergence.
	$(GO) run ./cmd/peart spec-diff -spec api/openapi.yaml -portal-spec api/openapi-portal.yaml -strict

# Every click in the browser suite goes through ClickWhenStill (task WEBTEST-NO-BARE-CLICK).
#
# chromedp's own Click reads the element's box model and dispatches a mouse event at those
# coordinates, as two separate round trips: anything that reflows the page in between sends the click
# to whatever now occupies that point, and the gesture is lost with no error at all. The test then
# fails at whatever it waited for next, sixty seconds later, naming a deadline instead of the click
# that never landed. Three tasks in one week ended at that same mechanism before this became a rule.
#
# A rule rather than a judgement, because the two sweeps that tried to judge -- "clicks on drawer or
# modal surfaces" -- both leaked: the surface is not what decides, a control whose place or state is
# still settling is. And no exception list, for the reason dead-css's own comment gives: a rule with
# exceptions on its first day is a rule built to grow them. A click that genuinely cannot settle is a
# thing to report and look at, not to exempt.
#
# Only chromedp.Click: a click made with element.click() inside chromedp.Evaluate never goes through
# coordinates, so it cannot lose the race this is about.
.PHONY: browser-run-guard
# Every chromedp.Run in a test file of the three browser suites goes through browserrun.Run, which
# names the action that was in flight when a block fails (task
# THE-ACTION-IN-FLIGHT-NAMES-ITSELF-AT-THE-DEADLINE). Without it a deadline failure arrives as one
# line, `chromedp.Run: context deadline exceeded`, pointing at the t.Fatalf that covers five to
# fifteen actions: twenty-two such failures across fifteen test names in thirteen of a hundred and
# fifty gate logs, and three tasks that attacked the family by hypothesis because the datum that
# separates them was never recorded.
#
# Test files only. The fourteen sites in chrome.go, steps.go and watch.go stay as they are: those are
# helpers already running inside a context that carries the executor, several of them a chromedp.Run
# nested inside an ActionFunc, and to this helper each of them is one action. The call inside
# browserrun itself is the wrapper that supplies the executor and cannot be anything else.
browser-run-guard: ## Fail on a bare chromedp.Run in a test file of the three browser suites
	@files=$$(find internal/webtest internal/portaltest internal/httpapi -name '*_test.go' 2>/dev/null \
		| sort); \
	if [ -z "$$files" ]; then \
		echo "browser-run-guard found no test file in the three browser suites, so it judged nothing"; \
		echo "(see the Makefile's 'browser-run-guard' target). Nothing to read is not the same as nothing"; \
		echo "to refuse, and the empty list would otherwise reach awk, which reads standard input when it"; \
		echo "is given no file at all."; \
		exit 1; \
	fi; \
	hits=$$(awk -f scripts/flatten-go-continuations.awk $$files | grep 'chromedp\.Run(' || true); \
	if [ -n "$$hits" ]; then \
		echo "bare chromedp.Run in a browser-suite test (see the Makefile's 'browser-run-guard'):"; \
		printf '%s\n' "$$hits" | sed 's/^/  /'; \
		echo "use browserrun.Run(ctx, ...) instead, from internal/browserrun: same semantics, same"; \
		echo "context, no new deadline, and when one action fails the error names which of them it"; \
		echo "was, its Go type, how long it had been in flight, and what the ones before it cost."; \
		echo "A bare chromedp.Run reports only that the block as a whole did not finish, which is"; \
		echo "the report the ceiling family has been giving for twenty-two occurrences."; \
		exit 1; \
	fi

.PHONY: click-guard
click-guard: ## Fail on a bare chromedp.Click in any of the three browser suites; every click settles first
	@files=$$(find internal/webtest internal/portaltest internal/httpapi -name '*.go' 2>/dev/null | sort); \
	if [ -z "$$files" ]; then \
		echo "click-guard found no Go file in the three browser suites, so it judged nothing (see the"; \
		echo "Makefile's 'click-guard' target). Nothing to read is not the same as nothing to refuse,"; \
		echo "and the empty list would otherwise reach awk, which reads standard input when it is given"; \
		echo "no file at all."; \
		exit 1; \
	fi; \
	hits=$$(awk -f scripts/flatten-go-continuations.awk $$files \
		| grep 'chromedp\.Click(' \
		| grep -v '^internal/webtest/settle.go:' || true); \
	if [ -n "$$hits" ]; then \
		echo "bare chromedp.Click in a browser suite (see the Makefile's 'click-guard' target):"; \
		printf '%s\n' "$$hits" | sed 's/^/  /'; \
		echo "use ClickWhenStill(selector) instead: it waits for the element to hold the same box twice"; \
		echo "before clicking, so the gesture cannot be dispatched at coordinates the element has already"; \
		echo "left -- which is silent, and surfaces a minute later as some other step's timeout."; \
		exit 1; \
	fi

# EMDASH_DOCS is the internal Portuguese prose this guard reaches beyond the handbook, and
# EMDASH_ALLOW is the signature baseline that grandfathers what was already there.
#
# docs/ and docs/adr/, which is every Markdown file under docs: the ADRs are internal Portuguese
# prose by the same hands through the same path, and a scope narrower than the guard's own reason is
# the defect that extending it to docs/ came to fix in the first place. Listing the two directories
# rather than globbing recursively keeps the set a reader can see at a glance, and docs has exactly
# one level of subdirectory; a third would be added here, visibly, instead of appearing by accident.
#
# A signature baseline and never a count: a count per file would let one occurrence be swapped for
# another on the same line, or anywhere in the same file, with nobody failing. The signature is
# <relative path><tab><raw line text>, the same shape .line-length-allow uses and for the same
# reason -- a line number shifts on any unrelated edit, so a baseline keyed by one is a baseline
# that rots. Editing an inherited line changes its text, which removes its signature, which puts the
# line under the rule: that is the ratchet, and the list only shrinks.
#
# Both directions of that comparison are checked, and they are different failures. A dash in the
# tree with no signature is a new dash, and the repair is to punctuate differently. A signature
# covering no line is a forgiveness still on the books after the line it forgave was converted or
# deleted, and the repair is to delete the signature. Checking only the first is how the baseline
# shipped with four dead signatures: it was written against one tree, four of its lines were
# converted by another task before the merge, and the gate stayed green at 126 signatures over 122
# lines. Dead signatures cost twice, because the baseline stops measuring the debt, which is half of
# why it exists, and because the forgiveness is permanent: whoever writes that exact line again
# passes.
EMDASH_DOCS := docs/*.md docs/adr/*.md
EMDASH_ALLOW := .emdash-allow

.PHONY: emdash-guard
emdash-guard: ## Fail on an em-dash in Portuguese prose: the handbook outright, docs/ above its baseline
	@hits=$$(grep -rn '—' handbook --include='*.pt.md' || true); \
	if [ -n "$$hits" ]; then \
		echo "an em-dash in the handbook's Portuguese prose (see the Makefile's 'emdash-guard' target):"; \
		printf '%s\n' "$$hits" | sed 's/^/  /'; \
		echo "the Portuguese pages punctuate with a comma, a semicolon, parentheses or a colon, and every"; \
		echo "one of them says something the dash leaves to the reader: an aside in parentheses is an aside,"; \
		echo "a colon announces the reason that follows. A page that reaches for the dash reads as a"; \
		echo "translation, which is what the rest of this handbook does not."; \
		echo; \
		echo "English pages are not checked: they use both forms today, and settling that is its own"; \
		echo "discussion."; \
		exit 1; \
	fi
	@current=$$(grep -n '—' $(EMDASH_DOCS) 2>/dev/null \
		| awk -F: '{ file=$$1; content=$$0; sub(/^[^:]*:[^:]*:/, "", content); print file "\t" content }' \
		| sort -u); \
	baseline=$$(grep -v '^#' $(EMDASH_ALLOW) 2>/dev/null | sort -u); \
	if [ -z "$$current" ]; then unforgiven=""; \
	else unforgiven=$$(comm -23 <(printf '%s\n' "$$current") <(printf '%s\n' "$$baseline")); fi; \
	dead=$$(comm -13 <(printf '%s\n' "$$current") <(printf '%s\n' "$$baseline")); \
	held=$$(grep -vc '^#' $(EMDASH_ALLOW) 2>/dev/null || echo 0); \
	if [ -n "$$unforgiven" ]; then \
		echo "an em-dash in docs/ Portuguese prose, not grandfathered in $(EMDASH_ALLOW):"; \
		printf '%s\n' "$$unforgiven" | sed 's/^/  /'; \
		grep -n '—' $(EMDASH_DOCS) 2>/dev/null | grep -F -f <(printf '%s\n' "$$unforgiven" | cut -f2-) \
			| sed 's/^/  at /' || true; \
		echo "punctuate with a comma, a semicolon, parentheses or a colon: each says something the dash"; \
		echo "leaves to the reader, and the dash is a recognisable marker of generated prose, which is"; \
		echo "the whole reason this guard exists."; \
		echo; \
		echo "The dashes already in docs/ are inherited, one signature per line in $(EMDASH_ALLOW)"; \
		echo "($$held of them right now), and are not converted in bulk: the right replacement differs"; \
		echo "sentence by sentence. If the line above is one of those, you edited it, which retired its"; \
		echo "signature -- convert that one dash and the baseline shrinks by one. That ratchet is the"; \
		echo "design."; \
	fi; \
	if [ -n "$$dead" ]; then \
		[ -n "$$unforgiven" ] && echo; \
		echo "a signature in $(EMDASH_ALLOW) that no longer covers any line:"; \
		printf '%s\n' "$$dead" | sed 's/^/  /'; \
		echo "nothing is broken and this is not about punctuation: the line this forgave was converted"; \
		echo "or deleted, so the forgiveness is spent. Delete the signature above from $(EMDASH_ALLOW)"; \
		echo "in the same commit, and the baseline shrinks, which is the whole promise its header makes."; \
		echo "Left in place it would cost twice: the baseline stops measuring the real debt, and anyone"; \
		echo "writing that exact line again would pass unchallenged."; \
		echo; \
		echo "'make emdash-baseline' regenerates the file, which is the quickest way when several"; \
		echo "signatures retired at once. It only ever removes, so it is safe to run."; \
	fi; \
	if [ -n "$$unforgiven" ] || [ -n "$$dead" ]; then exit 1; fi

# What this judges is a command, not a number, and the difference is the whole target.
#
# It used to take any isolated four-digit octal token and compare it against whichever path appeared
# anywhere in the same section, longest one winning. Proximity is not grammar: ADR numbers and a CVE
# year were read as directory modes, a path cited thirty lines after a mode judged that mode, and every
# legitimate file mode became a finding because configuration.md declares directory modes only. Over
# the handbook, that rule reported 25 findings on 8 pages with 1 real; this one reports 2 over all 18
# pages that carry an octal token, and both are real.
#
# The rule: an introducer (chmod, -m, or the word mode), a four-digit octal immediately after it, and
# within the next four tokens a token that is EXACTLY one of configuration.md's install -d paths.
# Whole-token comparison, so /var/lib/peart/db/peart.db is not /var/lib/peart/db and a file's mode is
# never judged against its directory's.
#
# A mode asserted in prose with no command is deliberately NOT judged. That was measured too: judging
# it adds three false positives and no true finding. Whoever is tempted to widen this rule again should
# read that sentence first -- the noise is what kept the old guard pointed at two pages instead of all
# of them.
#
# Coverage comes from git ls-files, so a page new to the handbook is judged for existing, with no edit
# here. configuration.md and configuration.pt.md are the source and are checked against each other:
# they are one source in two languages, and a reader following either must end up with the same
# install. The repair for a finding is always the page, never the source.
.PHONY: handbook-modes-guard
handbook-modes-guard: ## Fail on a handbook command setting a governed directory to a mode the install does not create
	@$(GO) run ./cmd/peart handbook-modes-check

.PHONY: handbook-methodology-guard
handbook-methodology-guard: ## Fail on a handbook page adopting several methodologies, or fusing methodology with framework
	@$(GO) run ./cmd/peart handbook-methodology-check

.PHONY: pull-request-reach-guard
# A required check that never reports blocks the merge forever, and a path filter on pull_request is
# how a check comes to never report: GitHub neither runs nor reports a workflow the filter excludes,
# so the check stays pending for as long as the pull request is open. Both halves of this tree had
# it, in opposite forms -- ci.yml filtered with paths-ignore, docs.yml with a paths allowlist -- and
# the key is what this reads, never the sense of it. The push trigger keeps its filter, where nobody
# is waiting on the answer. There is no exception file: a filter somebody genuinely needs here is a
# divergence to report with the case.
pull-request-reach-guard: ## No workflow filters its pull_request trigger by path
	@$(GO) run ./cmd/peart pull-request-reach-check

.PHONY: support-promise-guard
# Policy restated in a second place comes to say two things, and here it did: the handbook's release
# page carried a pre-1.0 support window in both languages, long after SECURITY.md carried the current
# one, and the census that was supposed to find both pages searched four phrases none of which the
# Portuguese page uses. tools/handbook_check.py could not see it either -- it compares the section
# counts of a page pair, never their words. So this sweeps the known wordings, in both languages, and
# also asserts the declarant still states it once: a guard over one declarant that never reads the
# declarant is satisfied by the thing it judges.
support-promise-guard: ## The support window promise lives in SECURITY.md and nowhere else
	@$(GO) run ./cmd/peart support-promise-check

.PHONY: documented-procedure-guard
# The procedure a reader outside this repository copies into a script, written in twelve places. The
# population was measured before the guard was written -- seven copies of the blob command, five of
# the image one, one form each -- so this is born green and what it asserts is that a repair reaches
# every copy or none. What it CANNOT say is that the command is correct: twelve identical copies of a
# wrong command pass, and the refusal says so, because a reader who takes green for "the documented
# command works" was told something this never looked at.
documented-procedure-guard: ## Every copy of a release verification command says the same thing
	@$(GO) run ./cmd/peart documented-procedure-check

.PHONY: group-contract-guard
group-contract-guard: ## Fail if either deployment stops declaring the group peart and peart-render share
	@bad=0; \
	for unit in peart peart-render; do \
		if ! grep -q '^SupplementaryGroups=peart-work$$' deploy/systemd/$$unit.service; then \
			echo "deploy/systemd/$$unit.service no longer declares SupplementaryGroups=peart-work."; \
			bad=1; \
		fi; \
	done; \
	if ! grep -q '^SupplementaryGroups=peart-portal$$' deploy/systemd/peart.service; then \
		echo "deploy/systemd/peart.service no longer declares SupplementaryGroups=peart-portal."; \
		bad=1; \
	fi; \
	portal=$$(awk ' \
		/^services:[[:space:]]*$$/ { inserv = 1; next } \
		/^[^[:space:]#]/ { inserv = 0; svc = ""; key = "" } \
		inserv && /^  [^[:space:]#]/ { svc = $$1; sub(/:.*/, "", svc); key = "" } \
		inserv && /^    [a-z_]+:/ { key = $$1; sub(/:.*/, "", key); if (key == "group_add") declared[svc] = 1 } \
		END { print (declared["peart-portal"] ? "declared" : "absent") } \
	' compose.yaml); \
	if [ "$$portal" = declared ]; then \
		echo "compose.yaml: the peart-portal service declares group_add, and must not."; \
		bad=1; \
	fi; \
	gid=$$(sed -n 's/.*groupadd .*--gid[ =]\([^ ]*\)[ ]*peart-work.*/\1/p' render/Dockerfile | head -1); \
	case "$$gid" in \
		'') echo "render/Dockerfile declares no 'groupadd --system --gid <n> peart-work': the guard has"; \
		    echo "no source for the shared gid, and a guard that cannot find its own source must not pass."; \
		    bad=1;; \
		*[!0-9]*) echo "render/Dockerfile: the gid on its groupadd line is '$$gid', which is not a number."; \
		    bad=1;; \
		*) \
		compose_gid=$$(awk ' \
			/^services:[[:space:]]*$$/ { inserv = 1; next } \
			/^[^[:space:]#]/ { inserv = 0; svc = ""; key = "" } \
			inserv && /^  [^[:space:]#]/ { svc = $$1; sub(/:.*/, "", svc); key = "" } \
			inserv && /^    [a-z_]+:/ { key = $$1; sub(/:.*/, "", key) } \
			inserv && svc == "peart" && key == "group_add" && match($$0, /[0-9]+/) { \
				print substr($$0, RSTART, RLENGTH); exit \
			} \
		' compose.yaml); \
		user_gid=$$(sed -n 's/.*useradd .*--gid[ =]\([^ ]*\).*/\1/p' render/Dockerfile | head -1); \
		run_gid=$$(sed -n 's/.*chown [0-9][0-9]*:\([0-9][0-9]*\) \/work.*/\1/p' Dockerfile | head -1); \
		copy_gid=$$(sed -n 's/.*--chown=[0-9][0-9]*:\([0-9][0-9]*\).*\/work \/work.*/\1/p' Dockerfile | head -1); \
		for triple in "render/Dockerfile|the useradd that makes it the renderer's primary group|$$user_gid" \
			"compose.yaml|the peart service's group_add|$$compose_gid" \
			"Dockerfile|the chown that creates /work|$$run_gid" \
			"Dockerfile|the --chown on the COPY of /work|$$copy_gid"; do \
			file=$${triple%%|*}; rest=$${triple#*|}; what=$${rest%%|*}; found=$${rest##*|}; \
			if [ -z "$$found" ]; then \
				echo "$$file: $$what names no gid at all; render/Dockerfile creates peart-work with gid $$gid."; \
				bad=1; \
			elif [ "$$found" != "$$gid" ]; then \
				echo "$$file: $$what says gid $$found, but render/Dockerfile creates peart-work with gid $$gid."; \
				bad=1; \
			fi; \
		done;; \
	esac; \
	if [ "$$bad" -ne 0 ]; then \
		echo; \
		echo "(see the Makefile's 'group-contract-guard' target) The job directory under the work root is"; \
		echo "the one place two processes write to the same files: peart stages the HTML and the evidence"; \
		echo "copies, peart-render reads them and writes out.pdf back. Both halves have to hold the shared"; \
		echo "group or generation fails, and it fails at the first report rather than at start-up. On"; \
		echo "systemd that group is peart-work, declared in the unit so it is audited where the rest of the"; \
		echo "process's rights are; in the container path it is a gid, and three files have to agree on it:"; \
		echo "render/Dockerfile creates the group, is the source this guard reads, and makes it the render"; \
		echo "user's primary group; compose.yaml joins the distroless peart image to it through group_add,"; \
		echo "and the peart image gives it /work. Change the"; \
		echo "number where it is born and the other two follow; the guard holds the agreement, not the"; \
		echo "number itself. peart-portal is excluded on purpose: it has no work mount and no business in"; \
		echo "that group."; \
		echo; \
		echo "SupplementaryGroups=peart-portal on peart.service is the other direction, and it is about"; \
		echo "the database rather than the job directory. Both surfaces open peart.db in WAL mode, the"; \
		echo "companions peart.db-wal and peart.db-shm are created by whichever process opens it first,"; \
		echo "and the setgid bit on /var/lib/peart/db puts them in peart-portal whoever created them."; \
		echo "Without that membership, a boot where the portal opens first leaves the internal surface"; \
		echo "neither owner nor group of them, and it cannot open the database at all: a restart loop on"; \
		echo "some boots and not others, since nothing orders the two units."; \
		exit 1; \
	fi

.PHONY: portal-import-guard
portal-import-guard: ## Fail if internal/portal depends on internal/httpapi, tests included
	@out=$$(go list -deps -test ./internal/portal/... 2>&1); \
	if [ $$? -ne 0 ]; then \
		echo "portal-import-guard could not list the portal's dependencies, so it judged nothing:"; \
		printf '%s\n' "$$out" | head -5; \
		echo "a guard that cannot read its own input must not pass. Fix the build first."; \
		exit 1; \
	fi; \
	if printf '%s\n' "$$out" | grep -qx 'github.com/mentesan/peart/internal/httpapi'; then \
		echo "internal/portal depends on internal/httpapi (see the Makefile's 'portal-import-guard'"; \
		echo "target). CLAUDE.md states the rule and nothing checked it:"; \
		echo; \
		echo "  portal nunca importa httpapi. Se precisar de algo de la, o codigo vai para domain ou store."; \
		echo; \
		echo "The portal is the process exposed to the internet, and ADR 0007 keeps it from depending on"; \
		echo "the internal surface's package at all. If you need something from there, the answer is to"; \
		echo "move that something down into domain or store, which both surfaces already import."; \
		echo; \
		echo "This reads 'go list -deps -test', not 'go list -deps', and the difference is the whole"; \
		echo "point: the plain form does not see an import that exists only in a _test.go file, and a"; \
		echo "test file is exactly where this violation was written, compiled and passed before anyone"; \
		echo "noticed (task THE-GATE-ENFORCES-WHAT-THE-PROJECT-ALREADY-STATES). A test binary that links"; \
		echo "the internal surface is still internal/portal depending on it."; \
		exit 1; \
	fi

.PHONY: licence-header-guard
licence-header-guard: ## Fail if an authored .go or .js file carries no SPDX licence header
	@missing=$$(git ls-files '*.go' '*.js' \
		| grep -v '^web/vendor/' | grep -v '^web/portal/vendor/' \
		| while read -r f; do head -3 "$$f" | grep -q 'SPDX-License-Identifier: AGPL-3.0-only' || echo "$$f"; done); \
	if [ -n "$$missing" ]; then \
		echo "These authored files carry no licence header:"; \
		printf '%s\n' "$$missing" | sed 's/^/  /'; \
		echo; \
		echo "Add this as the first line of a .go file, followed by a blank line:"; \
		echo; \
		echo "  // SPDX-License-Identifier: AGPL-3.0-only"; \
		echo; \
		echo "The blank line is not cosmetic. A comment touching 'package x' becomes the package"; \
		echo "doc, and this repository has one almost everywhere. In a .js file the same line goes"; \
		echo "under the '// @ts-check' directive, which keeps line 1."; \
		echo; \
		echo "(see the Makefile's 'licence-header-guard' target) handbook/licensing/index.md tells"; \
		echo "anyone who downloads the tarball that code files carry SPDX headers, and ADR 0019"; \
		echo "decided it. The claim was false for every file in the tree until they were added,"; \
		echo "because nothing checked it -- which is what this target now does."; \
		echo; \
		echo "Nothing under web/vendor or web/portal/vendor is checked, and that is a boundary and"; \
		echo "not an exception: those files are other people's work, they already carry their own"; \
		echo "authors' SPDX, and web/vendor/SHA256SUMS breaks on any edit by design. Writing ours"; \
		echo "there would be claiming authorship we do not have. Do not 'fix' that gap."; \
		exit 1; \
	fi

.PHONY: wordmark-home-guard
wordmark-home-guard: ## Fail if a portal page carries the identity component without the wordmark link, or the reverse
	@pages=$$(ls web/portal/*.html 2>/dev/null); \
	if [ -z "$$pages" ]; then \
		echo "wordmark-home-guard found no page under web/portal, so it judged nothing (see the"; \
		echo "Makefile's 'wordmark-home-guard' target). Nothing to read is not the same as every page"; \
		echo "paired: the unexpanded glob used to reach grep as a filename, and the empty count it left"; \
		echo "behind reached the comparison as an empty string."; \
		exit 1; \
	fi; \
	bad=0; \
	for f in $$pages; do \
		id=$$(grep -c '<peart-header-identity' "$$f" || true); \
		wm=$$(tr '\n' ' ' < "$$f" | grep -cE '<a[^>]*class="app-header-home"' || true); \
		if [ "$$id" -gt 0 ] && [ "$$wm" -eq 0 ]; then \
			echo "$$f carries <peart-header-identity> but its wordmark is not a link home."; \
			echo "Put the mark inside an anchor to /, in the header, like the other pages do:"; \
			echo; \
			echo '  <h1><a class="app-header-home" href="/"><img src="/assets/peart-wordmark-white.png" alt="PEART"></a></h1>'; \
			echo; \
			bad=1; \
		fi; \
		if [ "$$wm" -gt 0 ] && [ "$$id" -eq 0 ]; then \
			echo "$$f links its wordmark home but carries no <peart-header-identity>."; \
			echo "A page without a session must not offer the way back: the mark would send someone who"; \
			echo "is not signed in to a page they cannot read. Either drop the anchor and leave the mark"; \
			echo "as a bare <img>, the way the portal's pages without a session carry it:"; \
			echo; \
			echo '  <h1><img src="/assets/peart-wordmark-white.png" alt="PEART"></h1>'; \
			echo; \
			echo "or add <peart-header-identity> to the header, if this page does have a session."; \
			echo; \
			bad=1; \
		fi; \
	done; \
	if [ "$$bad" -ne 0 ]; then \
		echo "(see the Makefile's 'wordmark-home-guard' target) Every portal page that shows who is"; \
		echo "signed in also carries the mark as the way back, and every page that does not, does not."; \
		echo "It held on all six pages when PORTAL-WORDMARK-GOES-HOME measured it, by consequence and"; \
		echo "not by rule; the defect that task fixed was a page written with no navigation at all,"; \
		echo "which nobody noticed until a reader reached the end of a finding and was stuck."; \
		echo; \
		echo "This ties two things that travel together rather than by definition: carrying the identity"; \
		echo "component, and being a page with a session. A page that genuinely breaks the pairing -- an"; \
		echo "authenticated page without that component, or a public page that has it -- will fail here"; \
		echo "although it is legitimate. That is the design, not an oversight: it fails, a person reads"; \
		echo "this, and the decision goes back to a person. Do not add an exception list. A guard with"; \
		echo "one stops protecting, and its first entry is the door the next missing header walks in"; \
		echo "through -- which is how the original defect arrived."; \
		exit 1; \
	fi

.PHONY: catalogue-licence-guard
catalogue-licence-guard: ## Fail if a catalogue file carries the wrong CC identifier for its directory
	@bad=0; \
	for f in $$(git ls-files 'catalogs/*.yaml' 'catalogs/*.yml'); do \
		case "$$f" in \
			catalogs/crosswalks/*) want=CC-BY-4.0 ;; \
			*) want=CC-BY-SA-4.0 ;; \
		esac; \
		got=$$(head -1 "$$f" | sed -n 's|^# SPDX-License-Identifier: ||p'); \
		if [ -z "$$got" ]; then \
			echo "$$f carries no licence header; expected: # SPDX-License-Identifier: $$want"; \
			bad=1; \
		elif [ "$$got" != "$$want" ]; then \
			echo "$$f says $$got, expected $$want for its directory."; \
			bad=1; \
		fi; \
	done; \
	if [ "$$bad" -ne 0 ]; then \
		echo; \
		echo "(see the Makefile's 'catalogue-licence-guard' target) ADR 0019, decision 2, draws this"; \
		echo "boundary and says why. Content under catalogs/ is CC-BY-SA-4.0 because part of it derives"; \
		echo "from the OWASP WSTG 4.2 and ASVS 5.0, which are CC-BY-SA-4.0 and carry that obligation"; \
		echo "forward. The crosswalks under catalogs/crosswalks/ are the declared exception: original"; \
		echo "work of this project, CC-BY-4.0, so another tool can cite them without inheriting a"; \
		echo "share-alike condition they have no source to owe."; \
		echo; \
		echo "The directory IS the declaration. A crosswalk kept anywhere else gets stamped with the"; \
		echo "wrong licence and this guard agrees with the mistake, so put a new one in"; \
		echo "catalogs/crosswalks/ rather than discovering that later."; \
		echo; \
		echo "A wrong identifier is worse than a missing one: it is a false legal claim shipped in the"; \
		echo "tarball, while a missing one is only a gap. That is why this checks the value and not"; \
		echo "merely the presence."; \
		echo; \
		echo "Go and JavaScript under catalogs/ are code and belong to licence-header-guard, which"; \
		echo "expects AGPL-3.0-only. This target judges content only."; \
		exit 1; \
	fi

# Two boundaries, and each of them declared at both ends of the two deployment artefacts this
# repository publishes, so that hardening one end cannot leave the asymmetry pointing at the other.
#
# The portal boundary: the internet-facing service must not mount the original evidence or the master
# key, and the peart service must pin the evidence volume on top of /var/lib/peart/evidence, because
# without that one line the evidence lands inside the data volume the portal mounts read-write.
#
# The job boundary: the render sidecar opens HTML derived from hostile content and may only read the
# job directory. compose.yaml says that with a read-only mount, peart-render.service says it with
# ReadOnlyPaths=, and the two disagreed for as long as both existed.
#
# Read with the YAML parser and never with grep: a mount is read-only in short syntax with a mode
# option and in long syntax with read_only, and a key that moves files in by another route is refused
# rather than skipped, in every service this check draws a conclusion from.
# The gate and the CI are one list, and this is the half the Makefile cannot guarantee by
# construction. `check` being the concatenation of groups means a target cannot sit in the gate and
# outside a group; nothing in the Makefile, though, can notice that a job stopped invoking a group. The
# list used to diverge exactly that way: nine targets enumerated by hand in ci.yml, six reimplemented
# in shell, and twelve that no job ran at all.
#
# Textual and without an exception list. A group is a prerequisite of `check` named check-<something>,
# which is a construction rule; the browser suite is not a group and is not demanded of a workflow,
# because the CI runs it through its own wrapper with retries and a list of internal/httpapi tests that
# no Makefile target expresses.
.PHONY: ci-parity-guard
ci-parity-guard: ## Every gate group is named as `make <group>` by some workflow under .github/workflows
	@$(GO) run ./cmd/peart ci-parity-check

.PHONY: scheduled-group-guard
# The complement of ci-parity-guard, which asks whether some workflow names each gate group and never
# when it runs. The gap was measured and not supposed: with .github/workflows/vuln-nightly.yml deleted
# outright that guard stays green, because ci.yml still invokes `make check-vuln` on push. Deleting the
# file does not shrink the gate, it shrinks the clock, and nothing noticed. The requirement arrives
# from .scheduled-groups, because which groups answer about the world rather than about this tree is a
# decision and not a property of the tree; a group on a schedule with no line there is not refused.
#
# It asserts that the trigger exists and never that a run happened. GitHub disables scheduled workflows
# in a public repository after 60 days without activity, and a scheduled run is blind to its own
# silence: Actions unavailable is indistinguishable from a green morning. A green here is not "the
# nightly ran", and nothing in this tree can say that.
scheduled-group-guard: ## Every group declared in .scheduled-groups is invoked by a workflow with a cron schedule
	@$(GO) run ./cmd/peart scheduled-group-check

.PHONY: job-ceiling-guard
# The other half of the same acquaintance between this file and .github/workflows. The parity guard
# asks which targets a job runs; this one asks whether the job has time to finish them. Both numbers
# it compares are written down -- the ceiling in the workflow, the deadline in a step's script or in
# the recipe of a target that step invokes -- and the term it deliberately leaves out, the rest of
# the job measured from a run's step timings, is in no file and stays in the job comments.
job-ceiling-guard: ## Every CI job declares a ceiling, and one pass through its steps fits inside it
	@$(GO) run ./cmd/peart job-ceiling-check

.PHONY: action-pin-guard
# The third acquaintance between this file and .github/workflows, and the only one about what runs
# rather than about whether it finishes. A tag of an action is a pointer its own owner reaims, and
# release.yml is the single workflow here that writes outside this tree: contents, packages and
# id-token write. Pinned by commit, what runs with those three cannot change without a commit here.
# A program and not a recipe for the reason the ceiling family already carries: two workflows mention
# `uses:` inside a comment, so a sweep by text has to carve them out by hand, while a parse never sees
# them. The tag beside the pin is read from the YAML line comment, which is the one thing a parse of
# the plain document throws away, and .github/dependabot.yml is what keeps the pins from going stale.
action-pin-guard: ## Every third-party action a workflow runs is pinned to a commit, with its tag beside it
	@$(GO) run ./cmd/peart action-pin-check

.PHONY: checkout-credential-guard
# The fourth acquaintance with .github/workflows, and a guard of its own rather than a second arm of
# the pin: the name is what a reader sees in the red, and an action-pin-guard failing over a credential
# sends them to investigate the wrong question. Only the parse is shared, through readWorkflowDocs.
# actions/checkout writes the job's token into the runner's .git/config by default, and nothing here
# reads it: no workflow runs git push, fetch, pull or remote, and the two steps that do write outward
# take their token by parameter, as GH_TOKEN for `gh release create` and as `password:` for
# docker/login-action. In release.yml's binaries job that unused credential sits beside contents: write.
# It judges the value and never the presence of the key, because `persist-credentials: true` is the
# default written out loud rather than removed, and a guard measuring presence would call it green.
checkout-credential-guard: ## Every actions/checkout step declares persist-credentials: false
	@$(GO) run ./cmd/peart checkout-credential-check

.PHONY: go-install-pin-guard
# The fifth acquaintance with .github/workflows, and the sibling of action-pin-guard one layer down:
# that one freezes the action, this one the tool a step installs by hand. The Makefile divides this
# gate's checks into moved-to-code and moved-to-the-world, and an @latest install contradicts the
# first classification at the point of installation -- the result changes when the tool changes, on a
# run nobody triggered. The exception that is right (govulncheck, whose newest version is always the
# correct one) is declared in .go-install-pin-exceptions with its reason, where this guard reads it,
# rather than commented in the YAML where nothing could.
go-install-pin-guard: ## Every tool a workflow installs with go install names a version, not @latest
	@$(GO) run ./cmd/peart go-install-pin-check

.PHONY: weasyprint-floor-guard
# A program and not a recipe, and assertion 1 is the whole reason: the Go side is read by parsing Go,
# because a constant commented out leaves the text in the file and the declaration gone, and no
# `grep` tells those two apart. The other readings would fit in shell, and they stay beside it rather
# than in a second language, since one agreement split across two implementations is how the copies of
# this number got out of step to begin with. Four declarations and not three: the pip source and the
# resolved file it generates are both read, so the first failure names the file to edit.
weasyprint-floor-guard: ## The WeasyPrint floor agrees across render.go, app.py and both pip pins, and no workflow names one
	@$(GO) run ./cmd/peart weasyprint-floor-check

.PHONY: image-platform-guard
# A program and not a recipe, and the stage decides it rather than preference: judging the three
# assertions needs the file split into stages, each instruction's backslash continuations joined, and
# three diagnostics plus four refusals for shapes it cannot read. The precedent for reading this file
# with `sed` is group-contract-guard, which lifts one number out of one line; three passes of `sed`
# across a stage boundary would read less and say less.
image-platform-guard: ## The Dockerfile's build stage cross compiles for the destination instead of emulating it
	@$(GO) run ./cmd/peart image-platform-check

# The agreement between the four declarants of the renderer's native library list used to be prose,
# and the step comment in ci.yml said so: "it is prose and not a mechanism, so the two move together
# only if whoever edits one reads this line". It failed twice in consecutive tasks, and the second
# time cost a red CI run whose cause took a round of investigation. The refusal names both sets and
# decides neither, like site-address-guard: which of two lists is the stale one is intent, and no
# sweep holds the evidence for it.
native-library-guard: ## Every declarant of the renderer's native library list names the same packages
	@$(GO) run ./cmd/peart native-library-check

.PHONY: route-authorization-guard
route-authorization-guard: ## Every route's declared authorization matches the reviewed baseline
	@$(GO) run ./cmd/peart route-authz-check

.PHONY: route-authorization-baseline
route-authorization-baseline: ## Regenerate the route authorization baseline, after reviewing the change
	@$(GO) run ./cmd/peart route-authz-check -write

.PHONY: store-mode-guard
store-mode-guard: ## Every file write in internal/store names its mode instead of an octal literal
	@$(GO) run ./cmd/peart store-mode-check

.PHONY: cli-escape-guard
cli-escape-guard: ## A CLI file that can reach the database writes only through the sanitising writers
	@files=$$(grep -rl 'peart/internal/store"' --include='*.go' cmd/ | grep -v '_test\.go$$' | sort); \
	if [ -z "$$files" ]; then \
		echo "cli-escape-guard found no non-test file under cmd/ importing internal/store, so it judged"; \
		echo "nothing (see the Makefile's 'cli-escape-guard' target). Nothing to read is not the same as"; \
		echo "nothing to refuse: the import is how this guard knows which file can reach a value that came"; \
		echo "from the database, and an empty list means the query broke, not that the rule holds."; \
		exit 1; \
	fi; \
	hits=$$(grep -n 'fmt\.Fprint\|fmt\.Print' $$files || true); \
	if [ -n "$$hits" ]; then \
		echo "a CLI file that can reach the database prints without passing through writef/writeln"; \
		echo "(see the Makefile's 'cli-escape-guard' target):"; \
		printf '%s\n' "$$hits" | sed 's/^/  /'; \
		echo "writef and writeln (cmd/peart/output.go, cmd/peart-portal/output.go) run content.Terminal"; \
		echo "over the rendered bytes, which is what docs/security.md section 4.2 asks for before content"; \
		echo "from the database reaches a terminal: a display name carrying ANSI sequences can clear the"; \
		echo "screen and print a fake prompt to whoever runs an administrative command. The sanitisation"; \
		echo "sits at the write boundary precisely so that no call site has to remember it."; \
		exit 1; \
	fi

.PHONY: deployment-isolation-guard
deployment-isolation-guard: ## compose.yaml for the portal, and compose.yaml plus the render unit for the job directory
	@$(GO) run ./cmd/peart deployment-isolation-check

.PHONY: portal-isolation-guard
portal-isolation-guard: ## Fail if the portal unit stops denying itself the evidence directory or the master key
	@bad=0; \
	for path in /var/lib/peart/evidence /etc/peart/master.key; do \
		if ! grep -q "^InaccessiblePaths=$$path$$" deploy/systemd/peart-portal.service; then \
			echo "deploy/systemd/peart-portal.service no longer declares InaccessiblePaths=$$path."; \
			bad=1; \
		fi; \
	done; \
	if [ "$$bad" -ne 0 ]; then \
		echo; \
		echo "(see the Makefile's 'portal-isolation-guard' target) The portal is the process exposed to"; \
		echo "the internet, and it is the one that must never reach the original evidence or the key that"; \
		echo "decrypts it. The filesystem says so through ownership and modes, and the unit says it again"; \
		echo "here: two statements of one boundary, so that losing either one still leaves the other."; \
		echo "This rule used to live only in .github/workflows/deploy-artifacts.yml, where a developer"; \
		echo "never ran it."; \
		exit 1; \
	fi

.PHONY: render-isolation-guard
render-isolation-guard: ## Fail if the render sidecar loses its network isolation or its socket unit
	@bad=0; \
	if ! grep -q '^PrivateNetwork=yes' deploy/systemd/peart-render.service; then \
		echo "deploy/systemd/peart-render.service no longer declares PrivateNetwork=yes."; \
		bad=1; \
	fi; \
	if ! grep -q '^IPAddressDeny=any' deploy/systemd/peart-render.service; then \
		echo "deploy/systemd/peart-render.service no longer declares IPAddressDeny=any."; \
		bad=1; \
	fi; \
	if ! grep -q 'internal: true' compose.yaml; then \
		echo "compose.yaml: the render network is no longer marked internal: true."; \
		bad=1; \
	fi; \
	if ! grep -q '^ListenStream=' deploy/systemd/peart-render.socket 2>/dev/null; then \
		echo "deploy/systemd/peart-render.socket is missing, or declares no ListenStream."; \
		bad=1; \
	fi; \
	if [ "$$bad" -ne 0 ]; then \
		echo; \
		echo "(see the Makefile's 'render-isolation-guard' target) The sidecar reads HTML derived from"; \
		echo "hostile content and must not reach the network: PrivateNetwork=yes with IPAddressDeny=any on"; \
		echo "bare metal, and an internal network in compose, are the third defence"; \
		echo "layer against the SSRF of CVE-2025-68616. It is reachable anyway because"; \
		echo "peart-render.socket opens the listening socket in the host's namespace and hands it over."; \
		echo "Removing either half breaks one of the two: without the socket the sidecar listens on a"; \
		echo "loopback nobody dials, and without PrivateNetwork it can reach every service on the host's."; \
		exit 1; \
	fi

.PHONY: mount-guard
mount-guard: ## Fail on a systemd unit path under /var/lib/peart that no RequiresMountsFor covers
	@uncovered=$$(for unit in deploy/systemd/*.service; do \
		awk -v unit="$$unit" ' \
			function under(p) { return p == "/var/lib/peart" || index(p, "/var/lib/peart/") == 1 } \
			function covered(p,   i) { \
				for (i = 1; i <= nreq; i++) if (p == req[i]) return 1; \
				return 0 \
			} \
			function values(line,   rest, n, i, v) { \
				rest = substr(line, index(line, "=") + 1); \
				n = split(rest, parts, /[ \t]+/); \
				for (i = 1; i <= n; i++) { v = parts[i]; sub(/^[-+]+/, "", v); if (v != "") out[++nout] = v } \
				return nout \
			} \
			/^RequiresMountsFor=/ { \
				nout = 0; delete out; values($$0); \
				for (i = 1; i <= nout; i++) req[++nreq] = out[i]; \
				next \
			} \
			/^(WorkingDirectory|ReadWritePaths|ReadOnlyPaths)=/ { \
				key = substr($$0, 1, index($$0, "=") - 1); \
				nout = 0; delete out; values($$0); \
				for (i = 1; i <= nout; i++) if (under(out[i])) { \
					nused++; used[nused] = out[i]; uline[nused] = FNR; ukey[nused] = key \
				} \
			} \
			END { \
				for (i = 1; i <= nused; i++) if (!covered(used[i])) \
					printf "  %s:%d: %s=%s\n", unit, uline[i], ukey[i], used[i] \
			} \
		' "$$unit"; \
	done); \
	if [ -n "$$uncovered" ]; then \
		echo "a systemd unit names a path under /var/lib/peart that no RequiresMountsFor covers (see the"; \
		echo "Makefile's 'mount-guard' target):"; \
		printf '%s\n' "$$uncovered"; \
		echo "add RequiresMountsFor= to that unit's [Unit] block, naming exactly the path above. A directory"; \
		echo "above it does not do: the mounts needed to reach an ancestor do not include a volume mounted"; \
		echo "below it, so an ancestor never covered a descendant's own mount -- it only looked as though"; \
		echo "it did. Without the right one, the service may start before the volume mounts, write into the"; \
		echo "empty mount point on the root filesystem, and have the later mount hide what it wrote: the"; \
		echo "installation looks empty while the data is still there, unreachable, and the operator reaches"; \
		echo "for a restore."; \
		echo; \
		echo "InaccessiblePaths= is not checked: a path a unit forbids itself needs no mount, and requiring"; \
		echo "one would tie a surface's availability to a disk it must never read."; \
		exit 1; \
	fi

.PHONY: chain-guard
chain-guard: ## Fail on a browser expression chaining off a search by predicate, in all three browser suites
	@files=$$(ls internal/webtest/*.go internal/portaltest/*.go 2>/dev/null; \
		grep -l chromedp internal/httpapi/*.go 2>/dev/null || true); \
	if [ -z "$$files" ]; then \
		echo "chain-guard found no Go file in the three browser suites, so it judged nothing (see the"; \
		echo "Makefile's 'chain-guard' target). Nothing to read is not the same as nothing to refuse,"; \
		echo "and both sweeps below hand this list to awk, which reads standard input when it is given"; \
		echo "no file at all: the hang, or the silent emptiness, instead of a red."; \
		exit 1; \
	fi; \
	hits=$$(awk ' \
		FNR == 1 { if (NR > 1) scan(); src = ""; nm = FILENAME } \
		{ src = src $$0 "\n" } \
		function scan(   n, i, c, depth, want, line, j) { \
			n = length(src); depth = 0; line = 1; \
			for (i = 1; i <= n; i++) { \
				c = substr(src, i, 1); \
				if (c == "\n") { line++; continue } \
				if (c == "(") { \
					depth++; \
					want[depth] = (substr(src, i - 8, 8) ~ /\.closest$$/ || substr(src, i - 5, 5) == ".find") \
						? line : 0; \
					continue \
				} \
				if (c == ")") { \
					if (depth > 0 && want[depth] > 0) { \
						for (j = i + 1; j <= n; j++) { \
							c = substr(src, j, 1); \
							if (c != " " && c != "\t" && c != "\n" && c != "\r") break \
						} \
						if (substr(src, j, 1) == ".") printf "  %s:%d\n", nm, want[depth] \
					} \
					if (depth > 0) depth-- \
				} \
			} \
		} \
		END { scan() } \
	' $$files); \
	clicks=$$(awk -f scripts/flatten-go-continuations.awk $$files \
		| grep -E '\+ ?("\.([^"]*\.)?click\(\)|`\.([^`]*\.)?click\(\))' \
		| sed 's/^/  /' || true); \
	if [ -n "$$hits" ]; then \
		echo "a browser expression chains straight off a search by predicate (see the Makefile's"; \
		echo "'chain-guard' target):"; \
		printf '%s\n' "$$hits"; \
		echo "a predicate search is the one kind this suite cannot wait for: CSS matches no text content,"; \
		echo "so no WaitVisible, ClickWhenStill or selector poll can promise the node is there. .find and"; \
		echo ".closest hand back undefined instead, and the next link in the chain throws TypeError, which"; \
		echo "is a red test and not a wait. Optional-chain the step (?.) so a missing node yields undefined,"; \
		echo "and reach it through internal/webtest/find_by_text.go -- ClickFound, ClickRowButton or"; \
		echo "EvalFound -- so the wait says what it wanted and what it last saw."; \
	fi; \
	if [ -n "$$clicks" ]; then \
		echo "a .click() appended to a browser expression by Go string concatenation (see the Makefile's"; \
		echo "'chain-guard' target):"; \
		printf '%s\n' "$$clicks"; \
		echo "the expression builders in this package return undefined when they find nothing, on purpose."; \
		echo "Appending .click() to one throws on undefined, and appending it to a builder that already"; \
		echo "ends in ?. clicks nothing at all and says nothing -- the mute failure that is worse than the"; \
		echo "TypeError. Use ClickFound(what, expr), which waits for the element and clicks it in the same"; \
		echo "evaluation."; \
	fi; \
	if [ -n "$$hits" ] || [ -n "$$clicks" ]; then exit 1; fi

.PHONY: wait-guard
wait-guard: ## Fail on a private poll deadline in any of the three browser suites; waits use the shared limit
	@hits=$$(grep -rn 'WithPollingTimeout' internal/webtest internal/portaltest internal/httpapi \
		--include='*.go' || true); \
	if [ -n "$$hits" ]; then \
		echo "a wait with its own deadline in the browser suite (see the Makefile's 'wait-guard' target):"; \
		printf '%s\n' "$$hits" | sed 's/^/  /'; \
		echo "use WaitFor(what, expr) instead: it waits waitHelperLimit, the package's own limit, and on"; \
		echo "giving up says what it was waiting for and what it last saw -- where a private deadline"; \
		echo "reports only that a function never became true, and each new number invites the next."; \
		exit 1; \
	fi

# The reviewed list of every write api/openapi-portal.yaml may declare; see its own header.
PORTAL_WRITE_ALLOWLIST := api/portal-write-allowlist.txt

.PHONY: portal-guard
# Two guards over api/openapi-portal.yaml: no field name outside a reviewed allowlist appears
# anywhere in the portal's own contract, and the portal is read-only save for its one legitimate
# write, DELETE /auth/session (logout).
#
# The field-name half (task PORTAL-ALLOWLIST) used to be a denylist of specific already-known
# internal names (exploitation_steps, reproduction_checklist, objection_draft, presentation_notes,
# content_hash, storage_path, token_hash, data_key) -- fine for catching a leak already given a
# name, useless against a brand-new internal field under any other name, which could enter the
# portal contract with the guard never noticing. api/portal-field-allowlist.txt inverts that: a
# fail-closed, person-reviewed list of every field name the portal contract is allowed to declare,
# the same "lista conferida por pessoa" api/schema-map.yaml's own header already argues for.
# go run ./cmd/peart portal-fieldcheck parses the real YAML (properties nested inside "items", a
# schema reached only through allOf or $ref, an inline response schema declared straight under
# paths with no $ref at all -- an awk pass distinguishing a property name from a YAML structural
# keyword at every one of those shapes would itself be a denylist-of-keywords, fragile and ironic
# for a check whose whole point is not trusting a denylist) rather than grep/awk, so a route naming
# a schema this way is checked exactly like every other. Adding a field to the portal on purpose
# means adding its name to the allowlist in the same PR -- deliberate friction for this specific
# boundary, not an oversight; CONTRIBUTING.md's own "Antes de abrir o PR" section names it too, so
# it is not a surprise the first time someone hits it.
#
# The write-scope half is unchanged: it used to be a bare `grep -v 'auth'` over the write-operation
# line itself -- but 'auth' lives in that line's own path and tag, never on the
# `delete:`/`put:`/`patch:` line grep matched, so the exclusion never actually excluded anything and
# the legitimate logout was a permanent false positive (task CI-GREEN). This awk tracks the current
# path (the last `^  /...` line seen) so the exclusion is judged against the path a write operation
# actually belongs to, not the text of the operation line alone.
portal-guard: ## Portal contract fields and write operations both come from reviewed allowlists
	@$(GO) run ./cmd/peart portal-fieldcheck
# The control file is checked before awk is asked to read it, because awk cannot check it.
#
# The two-file idiom below tells the files apart with FNR==NR, and that test has no information to
# work with when the first file has no records at all: NR never leaves zero, so FNR==NR stays true
# for the whole of the second file, every route in the contract is filed as allowed, and the guard
# reports success having checked nothing. An allowlist of zero bytes did exactly that.
#
# -s and not -f: the question is whether awk will get at least one record, and a file holding a
# single newline gets one. A file of comments alone already refuses every route, correctly -- comment
# lines are records, so the idiom works and the table simply comes out empty. Zero bytes is the one
# case where the mechanism itself stops working, and it is the one this catches.
#
# handbook-modes-guard refuses its own empty source the same way, now from Go rather than from awk in
# this file: the pattern predates this target, and what carried over is the rule, not the mechanism.
	@if [ ! -e $(PORTAL_WRITE_ALLOWLIST) ]; then \
		echo "$(PORTAL_WRITE_ALLOWLIST) is missing: it is the reviewed list of every write the portal"; \
		echo "contract may declare, and without it nothing here is checked. Restore it rather than"; \
		echo "removing this check."; \
		exit 1; \
	fi
	@if [ ! -r $(PORTAL_WRITE_ALLOWLIST) ]; then \
		echo "$(PORTAL_WRITE_ALLOWLIST) cannot be read: the reviewed write list exists and this gate"; \
		echo "cannot open it, so nothing here is checked."; \
		exit 1; \
	fi
	@if [ ! -s $(PORTAL_WRITE_ALLOWLIST) ]; then \
		echo "$(PORTAL_WRITE_ALLOWLIST) is empty: not \"no write is allowed\", which would refuse every"; \
		echo "route, but a file with nothing in it for this gate to read. An empty control file makes the"; \
		echo "two-file awk below file every declared route as allowed, so the guard would pass having"; \
		echo "checked nothing. If you emptied it by accident, restore it; if you meant to allow no"; \
		echo "writes at all, leave a comment line in it and every route will be refused."; \
		exit 1; \
	fi
	@awk ' \
		FNR==NR { if ($$0 !~ /^[[:space:]]*(#|$$)/) { allowed[$$1 " " $$2]=1 } ; next } \
		/^  \//        { p=$$1; sub(/:$$/,"",p) } \
		/^    (post|put|patch|delete):/ { \
			v=$$1; sub(/:$$/,"",v); \
			if (!((v " " p) in allowed)) { \
				print "write not in api/portal-write-allowlist.txt: " v " " p; bad=1 \
			} \
		} \
		END { exit bad } \
	' $(PORTAL_WRITE_ALLOWLIST) api/openapi-portal.yaml

.PHONY: portal-allowlist
# Lists every field name api/openapi-portal.yaml currently declares -- the review aid the ticket
# that added this asked for, deliberately not a target that regenerates api/portal-field-
# allowlist.txt unread: unlike vendor-guard-baseline, blindly accepting this output back into the
# allowlist would erase the fail-closed boundary the whole mechanism exists to keep. Diff this
# against the committed file by eye (or `diff <(make -s portal-allowlist) api/portal-field-
# allowlist.txt`) when adding a field on purpose, and edit the allowlist yourself.
portal-allowlist: ## List every field name the portal contract currently declares (review aid, not a regenerator)
	@$(GO) run ./cmd/peart portal-fieldcheck -list

.PHONY: vendor-guard
# Byte-integrity tripwire over the vendored front-end dependencies (web/vendor/, web/portal/vendor/),
# task S-02. web/vendor/MANIFEST.md documents provenance -- each file's own npm dist.integrity,
# re-derivable by hand with `npm pack <name>@<version>` -- but until this target, nothing enforced
# that the committed bytes still match what that file records; an unreviewed edit would only ever
# have surfaced in a diff someone happened to read closely. Deliberately offline, no npm and no
# network: the same ADR-0014 "no build step" boundary line-length and secrets already respect, and
# not a substitute for MANIFEST.md's own provenance record -- this is a tripwire against drift, not
# proof the bytes trace back to upstream, and does not defend against a single commit that edits a
# vendored file and SHA256SUMS together.
#
# Three failure modes, all checked: sha256sum -c catches a changed hash ("FAILED") and a manifest
# entry whose file is gone ("No such file or directory"); neither catches a new vendored file with no
# manifest entry at all, since -c only ever checks what is already listed -- the find/comm below is
# what that third case needs. web/vendor/SHA256SUMS covers both vendor trees in one file: two
# physically separate copies of the same dependency (ADR 0007's "nada compartilhado além dos tokens
# CSS"), one manifest, the same choice MANIFEST.md's own prose already made for documenting them.
vendor-guard: ## Byte-integrity check for web/vendor and web/portal/vendor against SHA256SUMS
	@sha256sum -c --quiet web/vendor/SHA256SUMS
	@current=$$(find web/vendor web/portal/vendor -type f ! -name MANIFEST.md ! -name SHA256SUMS | sort); \
	listed=$$(awk '{ sub(/^[^ ]+  /, ""); print }' web/vendor/SHA256SUMS | sort); \
	extra=$$(comm -23 <(printf '%s\n' "$$current") <(printf '%s\n' "$$listed")); \
	if [ -n "$$extra" ]; then \
		echo "vendored file(s) not covered by web/vendor/SHA256SUMS:"; \
		printf '%s\n' "$$extra"; \
		echo "run 'make vendor-guard-baseline' and commit the regenerated SHA256SUMS."; \
		exit 1; \
	fi

# The handbook has a gate of its own, and it is deliberately not in `check`.
#
# `check` runs on a machine carrying the Go toolchain and the tools the repository already pins;
# building the handbook needs Python, a venv and three pip packages, and making every contributor
# install those to compile a Go change would widen the dependency for a case the CI covers better.
# Same reasoning as `guards-selftest`. What makes the omission safe is the docs workflow, which runs
# exactly where ci.yml's paths-ignore stops it: on a commit that changes only Markdown.
#
# The venv is created once and reused. The stamp depends on requirements-docs.txt, so a changed pin
# reinstalls and an unchanged one does not: this target is meant to be run in a loop by whoever is
# writing, and a target that reinstalled three packages every time would stop being run.
# The sidecar's own tests, in a throwaway venv built from a pinned requirements file, modelled on the
# docs venv below. weasyprint is deliberately not installed: app.py touches it only inside functions, so
# test_app.py imports the module with a stand-in and the venv stays one wheel instead of cairo, pango and
# their system libraries. The real version floor is enforced at runtime by check_version, which these
# tests exercise through that same stand-in, and in CI against render/requirements.txt.
# Both Python environments the gate depends on are rebuilt when the interpreter that built them is
# no longer the interpreter on PATH (task THE-GATE-REPAIRS-WHAT-IT-DEPENDS-ON).
#
# Their stamps used to depend on the requirements file alone, so an interpreter upgrade left a stamp
# newer than its only prerequisite, make believed the environment current, and the venv went on
# pointing at a base interpreter that no longer existed. What failed then was pytest, with a bare
# "No such file or directory", and what failed was not the test. It happened on 2026-10-02, when
# Homebrew moved python@3.14 to 3.14.8 and dropped the previous revision from the Cellar.
#
# python-id is the pair a venv built by $(1) would record in its own pyvenv.cfg: the version and the
# base executable, with the path resolved. One definition for every interpreter this Makefile
# compares, because the two it compares were two nearly identical expressions and the difference
# between them was a defect that sat latent for a release (task
# THE-DRIFT-MEASURES-BOTH-SIDES-THE-SAME-WAY).
#
# The pair is measured and not assumed: `-m venv` writes sys._base_executable there, not
# sys.executable, and the two genuinely differ whenever the interpreter is itself inside a venv.
#
# realpath, for every interpreter and not for some of them. What decides whether it is needed is not
# which measurement this is, it is whether that machine's interpreter sits behind a symlink: `-m venv`
# writes the fully resolved path into pyvenv.cfg while sys._base_executable stops at the first link,
# so on a Homebrew python3 the same binary is /opt/homebrew/opt/python@<series>/bin/... on one side
# and the Cellar path underneath it on the other. Comparing those two reads a correctly built venv as
# drift on every parse of this file and reinstalls on every invocation, which is the exact failure the
# "do not rebuild when nothing changed" half of this guards against. Measured both ways: on the render
# venv it happened for real, and on the handbook venv it was reproduced with a python3 symlink ahead of
# the PATH, which is all it takes. The two sides of a comparison have to be measured the same way.
python-id = $(shell command -v $(1) >/dev/null 2>&1 && $(1) -c 'import os, sys; print(sys.version.split()[0], os.path.realpath(getattr(sys, "_base_executable", sys.executable)))' 2>/dev/null)

PYTHON_ID := $(call python-id,python3)

# venv-drift drops $(1)'s requirements stamp when $(1) exists and records an interpreter other than
# PYTHON_ID, and expands to a sentence naming both sides; it expands to nothing otherwise, which is
# what the recipes test to decide whether to explain themselves.
#
# It runs while make parses, and it has to: make decides whether a stamp is up to date before any
# recipe of ours could run, so a check placed inside the recipe would never execute on the one path
# that matters. The cost is reading one small file per venv, and the only thing it ever deletes is a
# stamp, and only on real drift. The stamp's dependency on the requirements file is untouched: this
# is an extra reason to rebuild, never a replacement for that one.
#
# An empty PYTHON_ID concludes nothing, which is the line right after the pyvenv.cfg test. It is
# empty when python3 is not on PATH, or when the python3 -c fails for any reason, and what the
# comparison would then be reading is the absence of a measurement rather than a changed
# interpreter: every venv ever built differs from "", so the stamp would be deleted on every parse
# of this file, for every target, make help included. A measurement that could not be taken is not a
# conclusion, which is the principle check-log's own verdict already follows when it answers
# SUITE-REACH-UNKNOWN rather than deciding the suite went unreached. Nothing else about a machine
# without python3 changes: whoever actually needs a venv still reaches the recipe below and still
# gets the long message that says what to install.
#
# One definition for both environments on purpose. Repairing one and leaving the other would leave
# the trap armed for whoever touches the documentation next, which is how .venv-docs came to be found
# already stale, at 3.14.7, while .venv-render had been repaired by hand.
# The expected id is the second argument and no longer PYTHON_ID for everyone, because the two
# environments stopped having the same interpreter: check-render pins its series to what production
# declares, while the handbook venv still follows python3. Comparing the render venv against the
# python3 on PATH would read a correctly pinned render venv as drift on every parse of this file and
# rebuild on every gate, which is the exact failure the "do not rebuild when nothing changed" half of
# this exists to prevent. The logic is unchanged: same comparison, same "an absent measurement
# concludes nothing", same stamp as the only thing ever deleted.
venv-drift = $(shell \
	cfg="$(1)/pyvenv.cfg"; \
	[ -f "$$cfg" ] || exit 0; \
	[ -n "$(2)" ] || exit 0; \
	had=$$(awk -F' *= *' '/^version[ ]*=/ { v = $$2 } /^executable[ ]*=/ { e = $$2 } END { print v, e }' "$$cfg"); \
	[ "$$had" = "$(2)" ] && exit 0; \
	rm -f "$(1)/.requirements-stamp"; \
	printf 'built by python %s, and python %s is the expected one now' "$$had" "$(2)")

# The sidecar's interpreter series, read from where production declares it and never copied here
# (task THE-INTERPRETER-IS-PINNED-WHERE-THE-DEPENDENCIES-ALREADY-ARE). render/Dockerfile's FROM line
# is the only one of the three declarations that carries a digest, so it is the one that decides;
# python-series-guard is what keeps the workflows agreeing with it.
#
# The asymmetry this closes: render/requirements.txt and requirements-test.txt pin every dependency
# by version and by hash, and the Dockerfile installs with --require-hashes, while the interpreter
# that runs them was whatever the PATH offered. Measured on 2026-10-15, a real gate run rebuilt the
# venv because a brew upgrade moved python3 from 3.14.8 to 3.15.0 and the sidecar's 37 tests passed
# on 3.15, three minors above production, with nobody declaring it. Dependencies locked by hash on
# top of an interpreter chosen by accident is not a pin.
RENDER_PYTHON_SERIES := $(shell sed -nE 's/^FROM python:([0-9]+\.[0-9]+)-slim@sha256:[0-9a-f]+$$/\1/p' render/Dockerfile 2>/dev/null | head -1)
RENDER_PYTHON := python$(RENDER_PYTHON_SERIES)

# Measured from the pinned interpreter, by the same python-id every other interpreter here goes
# through, so a patch-level move still rebuilds. Empty when that interpreter is not on this machine,
# and empty concludes nothing: render-python-check is what refuses in that case, loudly and with
# instructions.
RENDER_PYTHON_ID := $(call python-id,$(RENDER_PYTHON))

RENDER_VENV := .venv-render
RENDER_STAMP := $(RENDER_VENV)/.requirements-stamp
RENDER_VENV_DRIFT := $(call venv-drift,$(RENDER_VENV),$(RENDER_PYTHON_ID))

# The environment the real-renderer proofs need: the production pin set, installed by hash, plus the
# pinned pytest. Deliberately NOT .venv-render, and that separation is the point of both. .venv-render
# exists to prove that `make check-render` costs one wheel and no native libraries, which is what lets
# the sidecar's own refusals be checked on any machine; installing WeasyPrint into it would take that
# property away and make the cheap half of the gate depend on pango. So there are two venvs because
# there are two questions: can app.py's decisions be read without a renderer, and does the renderer
# this tree pins behave the way those decisions assume.
SIDECAR_VENV := .venv-sidecar
SIDECAR_STAMP := $(SIDECAR_VENV)/.requirements-stamp
SIDECAR_VENV_DRIFT := $(call venv-drift,$(SIDECAR_VENV),$(RENDER_PYTHON_ID))

# The pip-compile environment, pinned on the two axes that decide the bytes of the generated file.
# pip-tools is the obvious one; pip is the less obvious one and is pinned for the same reason, since
# pip-tools resolves through pip's own internals, so the resolver that picks a version and a set of
# hashes is pip's. Both pins make this, in the classification .golangci.yml already uses, a check
# moved to the code: render-requirements can only write a different file when its own input changes.
# Unpinned, the first machine with another version produces a diff that means nothing, in the one
# file whose diff is read as a decision about what the sidecar installs.
#
# The interpreter is RENDER_PYTHON, the series render/Dockerfile declares, because the resolution is
# for the interpreter production runs. Measured on 2026-12-09: 3.12.16 and 3.15.2 resolved this tree
# byte for byte identically, so the choice is principled rather than load bearing today -- which is
# why it is written down instead of left to whatever the PATH offers.
PIP_VERSION := 26.2.2
PIP_TOOLS_VERSION := 7.7.0
PIP_COMPILE_VENV := .venv-pip-compile

# The preamble of render/requirements.txt, versioned on its own so that no line of the generated
# file is hand written. It used to live inside the generated file, where the documented regeneration
# command overwrote it on every run and nothing noticed, because the recipe was prose and prose does
# not run.
RENDER_PREAMBLE := render/requirements.txt.preamble

$(RENDER_STAMP): render/requirements-test.txt
	@command -v python3 >/dev/null 2>&1 || { \
		echo "make check-render needs python3, and this machine has none on PATH."; \
		echo; \
		echo "It is not skipped when it cannot run. This target is the only test of the rendering"; \
		echo "sidecar's own SSRF refusals -- the layer that decides whether a hostile <img src> reaches"; \
		echo "the network or a file outside the job -- so a green that came from never executing would"; \
		echo "be read as a verdict about security. Install Python 3 (macOS: brew install python;"; \
		echo "Debian/Ubuntu: apt install python3 python3-venv) and run it again."; \
		exit 1; \
	}
ifneq ($(RENDER_VENV_DRIFT),)
	@echo "check-render: rebuilding $(RENDER_VENV): $(RENDER_VENV_DRIFT)"
endif
	@echo "check-render: creating $(RENDER_VENV) from render/requirements-test.txt with $(RENDER_PYTHON) (pinned; this runs once)"
	@$(RENDER_PYTHON) -m venv --clear $(RENDER_VENV)
	@$(RENDER_VENV)/bin/pip install --quiet --disable-pip-version-check -r render/requirements-test.txt
	@touch $@

.PHONY: render-python-check
# Refuses rather than falling back to the python3 on PATH, and runs before the stamp so that no venv
# is built with the wrong interpreter, and before pytest so that a venv built earlier by the wrong
# one cannot be used in silence either. That second path is the one a preflight on the stamp alone
# would miss: an up-to-date stamp skips the stamp's recipe entirely.
#
# The probe is `$(RENDER_PYTHON) -c` and deliberately not `command -v`, which is the only form
# ci-parity-guard reads as a tool requirement: actions/setup-python is recorded there as providing
# `python3` and not the series-named binary, so a command -v on that name would fail the guard
# against a render job that does provide the right interpreter. The boundary is the documented one,
# a tool a target merely runs stays invisible to that guard.
render-python-check:
	@$(RENDER_PYTHON) -c 'import sys' >/dev/null 2>&1 || { \
		echo "make check-render and make render-requirements need $(RENDER_PYTHON), and this"; \
		echo "machine has none on PATH."; \
		echo; \
		echo "The series $(RENDER_PYTHON_SERIES) is not a choice made here: it is read from"; \
		echo "render/Dockerfile's own FROM line, which is what production runs, digest and all."; \
		echo "The sidecar's dependencies are pinned by version and by hash, and running them on"; \
		echo "whatever interpreter the PATH happens to offer would leave the one layer under those"; \
		echo "hashes unpinned, so this refuses instead of falling back."; \
		echo; \
		echo "Install it (macOS: brew install python@$(RENDER_PYTHON_SERIES); Debian/Ubuntu:"; \
		echo "apt install python$(RENDER_PYTHON_SERIES) python$(RENDER_PYTHON_SERIES)-venv) and run"; \
		echo "it again. To move the series instead, change render/Dockerfile and the workflows"; \
		echo "together; python-series-guard refuses them disagreeing."; \
		exit 1; \
	}

.PHONY: render-tests
render-tests: render-python-check $(RENDER_STAMP) ## The sidecar's url fetcher and version floor, under pytest
	@$(RENDER_VENV)/bin/pytest render -q


$(SIDECAR_STAMP): render/requirements.txt render/requirements-test.txt
ifneq ($(SIDECAR_VENV_DRIFT),)
	@echo "sidecar-proofs: rebuilding $(SIDECAR_VENV): $(SIDECAR_VENV_DRIFT)"
endif
	@echo "sidecar-proofs: creating $(SIDECAR_VENV) from render/requirements.txt with $(RENDER_PYTHON) (by hash; this runs once)"
	@$(RENDER_PYTHON) -m venv --clear $(SIDECAR_VENV)
	@$(SIDECAR_VENV)/bin/pip install --quiet --disable-pip-version-check --require-hashes -r render/requirements.txt
	@$(SIDECAR_VENV)/bin/pip install --quiet --disable-pip-version-check -r render/requirements-test.txt
	@touch $@

.PHONY: sidecar-proofs
# The two proofs this tree has about the renderer it actually ships, run where the renderer exists.
# Outside `check` on purpose, for the reason that keeps check-render cheap: these need pango and the
# native libraries under it, and a gate that demanded them on every machine would be a gate most
# contributors cannot read. The guarantee is the CI job's, which sets PEART_REQUIRE_SIDECAR so that a
# runner without the renderer fails instead of skipping; here the variable is NOT set, so running
# this target on a machine that cannot import weasyprint still skips, with the message it had.
#
# The Go half is the whole package and not a -run filter naming the sidecar tests. A filter is a
# second list of what the proofs are called, kept by hand, and its failure mode is that it stops
# matching and the target goes green having run nothing, which is the same shape as the skip this
# target exists to close, one level up.
#
# PATH carries the venv's bin so that sidecarPython's second candidate, `python3`, resolves to the
# interpreter this target built. Its first candidate stays render/.venv, the deployment's own, which
# is what a developer who has one wants used; on a runner that directory does not exist.
sidecar-proofs: render-python-check $(SIDECAR_STAMP) ## The two proofs against the real renderer: Go end to end, and the fetcher under pytest
	@echo "sidecar-proofs: $(RENDER_PYTHON), weasyprint $$($(SIDECAR_VENV)/bin/python -c 'import weasyprint; print(weasyprint.__version__)')"
	@PATH="$(CURDIR)/$(SIDECAR_VENV)/bin:$$PATH" go test -race -timeout 10m -count=1 ./internal/report/
	@$(SIDECAR_VENV)/bin/pytest render -q

.PHONY: render-requirements
# The regeneration of render/requirements.txt, which was prose in two comments and is now one place.
# The prose was wrong in two ways that only a target stops being wrong: run from the repository root,
# as it was written, pip-compile records `# via -r render/requirements.in` while the committed file
# says `-r requirements.in`, and it replaces the hand-written preamble with its own header. The fix
# for the first is the working directory, and the fix for the second is that the preamble is a file
# this target concatenates, instead of something that survived by not being overwritten.
#
# What keeps the recipe honest is mechanical and is not in this comment: on a clean tree, running the
# target changes nothing, so a hand edit of the generated file, or a tool at another version, shows
# up as a diff. Prose cannot be checked that way, which is why it was wrong for two commits.
#
# In place and never into a fresh file: pip-compile honours the pins already in its output file, and
# only there. Measured in the task before this one -- generating into a scratch path moved brotli
# from 1.2.0 to 1.2.1 with nothing in the input asking for it, because the output path, and not the
# new requirement, is what decides whether a transitive pin holds.
#
# The environment is rebuilt with --clear on every run, which is why nothing here checks it for
# drift: the two pins are reinstalled into an emptied venv, so the environment cannot be stale
# without being rebuilt. It needs the network anyway, to resolve and to fetch the hashes, so the
# seconds a persistent venv would save are worth less than the class of bug where a stale
# environment answers a question nobody asked it. UPGRADE_PACKAGE is the one way to move a pin;
# without it the target is idempotent, which is the property the no-diff check above depends on.
render-requirements: render-python-check ## Regenerate render/requirements.txt from requirements.in and the versioned preamble
	@case '$(UPGRADE_PACKAGE)' in \
		'') ;; \
		*[!A-Za-z0-9._-]*) \
			echo "render-requirements: UPGRADE_PACKAGE='$(UPGRADE_PACKAGE)' is not a distribution name."; \
			echo "It reaches pip-compile as --upgrade-package, which takes one name and nothing else."; \
			exit 1 ;; \
	esac
	@echo "render-requirements: $(RENDER_PYTHON), pip $(PIP_VERSION), pip-tools $(PIP_TOOLS_VERSION)"
	@$(RENDER_PYTHON) -m venv --clear $(PIP_COMPILE_VENV)
	@$(PIP_COMPILE_VENV)/bin/pip install --quiet --disable-pip-version-check \
		pip==$(PIP_VERSION) pip-tools==$(PIP_TOOLS_VERSION)
	@cd render && ../$(PIP_COMPILE_VENV)/bin/pip-compile --quiet --generate-hashes --no-header \
		$(if $(UPGRADE_PACKAGE),--upgrade-package $(UPGRADE_PACKAGE),) \
		--output-file=requirements.txt requirements.in
	@new=render/requirements.txt.new; \
	cat $(RENDER_PREAMBLE) render/requirements.txt > "$$new" || { rm -f "$$new"; exit 1; }; \
	mv "$$new" render/requirements.txt
	@echo "render-requirements: wrote render/requirements.txt from $(RENDER_PREAMBLE) and render/requirements.in"

.PHONY: route-assembly-guard
# Every exported Register...Routes of internal/httpapi is in RegisterAllRoutes (task
# THE-ROUTE-FAMILIES-HAVE-ONE-ASSEMBLY). A family declared and never assembled is a route that
# exists in the code and reaches no surface at all, which is the half of the old problem that
# unifying the four lists does not by itself prevent.
#
# Two names are skipped, by name and not by pattern. RegisterWebUIRoutes serves the static page
# tree onto a second Router, and assembling it with the API would put / and /locales/ into the
# API's own pattern set. RegisterAllRoutes is the assembly itself and not a family; without
# skipping it the guard found it inside its own signature line and called it assembled, which is
# the shape of a check that passes by reading itself.
#
# The body searched is the assembly's own, signature line dropped, for that same reason.
route-assembly-guard: ## Every exported Register...Routes of internal/httpapi is in RegisterAllRoutes
	@assembly=$$(sed -n '/^func RegisterAllRoutes(/,/^}/p' internal/httpapi/route_assembly.go | tail -n +2); \
	if [ -z "$$assembly" ]; then \
		echo "route-assembly-guard: RegisterAllRoutes was not found in"; \
		echo "internal/httpapi/route_assembly.go, and a guard that cannot read its own input cannot"; \
		echo "pass. If the assembly moved, this target has to move with it."; \
		exit 1; \
	fi; \
	declared=$$(grep -rhoE '^func Register[A-Za-z]*Routes?\(' internal/httpapi --include='*.go' \
		| grep -v '_test.go' | sed 's/^func //; s/($$//' | sort -u); \
	if [ -z "$$declared" ]; then \
		echo "route-assembly-guard: no exported Register...Routes function found in internal/httpapi."; \
		exit 1; \
	fi; \
	missing=""; \
	for fn in $$declared; do \
		if [ "$$fn" = "RegisterWebUIRoutes" ] || [ "$$fn" = "RegisterAllRoutes" ]; then continue; fi; \
		if ! printf '%s\n' "$$assembly" | grep -q "[^A-Za-z]$$fn("; then \
			missing="$$missing $$fn"; \
		fi; \
	done; \
	if [ -n "$$missing" ]; then \
		echo "route-assembly-guard: route family declared in internal/httpapi and absent from"; \
		echo "RegisterAllRoutes:"; \
		for fn in $$missing; do echo "  $$fn"; done; \
		echo "Add it to RegisterAllRoutes in internal/httpapi/route_assembly.go, which is the one"; \
		echo "list: the real server, AllRoutePatterns, internal/webtest's App and newTestMux all read"; \
		echo "it, so a family added there reaches all four and a family missing from it reaches none."; \
		exit 1; \
	fi; \
	families=$$(printf '%s\n' "$$declared" \
		| grep -vx -e RegisterWebUIRoutes -e RegisterAllRoutes | wc -l | tr -d ' '); \
	echo "route-assembly-check: $$families route family function(s) in internal/httpapi, every one" \
		"of them assembled by RegisterAllRoutes; RegisterWebUIRoutes (the other surface) and" \
		"RegisterAllRoutes (the assembly itself) are skipped by name"

.PHONY: python-series-guard
# The interpreter series agrees across the three places that declare it: render/Dockerfile's FROM
# line, every python-version: in .github/workflows/, and, when it is on this machine, the binary
# check-render would actually run.
#
# render/Dockerfile decides, because it is the only one of the three carrying a digest and the only
# one that is production. The workflows hold four literal copies of the number and nothing compared
# them to anything until this guard; ci-parity-guard reads which tool a job provides, never which
# version.
#
# The third comparison is skipped, not failed, when the interpreter is absent, and that is not the
# "not screened is not green" mistake: an absent interpreter already fails the gate, loudly, in
# render-python-check, which is where the refusal belongs. Failing here too would put a Python
# requirement inside check-go, the group whose whole definition is that it needs only the Go
# toolchain, golangci-lint and gitleaks.
python-series-guard: ## The sidecar interpreter series agrees between the Dockerfile, the workflows and the venv
	@series='$(RENDER_PYTHON_SERIES)'; \
	if [ -z "$$series" ]; then \
		echo "python-series-guard: no series could be read from render/Dockerfile's FROM line."; \
		echo "That line is where the series is declared, and a guard that cannot read its own input"; \
		echo "cannot pass. Expected a line like: FROM python:<series>-slim@sha256:<digest>"; \
		exit 1; \
	fi; \
	declared=$$(grep -rn "python-version:" .github/workflows/ \
		| sed -E "s/^([^:]+):([0-9]+):.*python-version:[[:space:]]*['\"]?([0-9]+\.[0-9]+)['\"]?.*/\1:\2 \3/"); \
	if [ -z "$$declared" ]; then \
		echo "python-series-guard: no python-version: found under .github/workflows/, and the"; \
		echo "workflows are one of the three declarations this compares. Either they stopped"; \
		echo "setting up Python, in which case this guard needs rewriting, or the search broke."; \
		exit 1; \
	fi; \
	bad=$$(printf '%s\n' "$$declared" | awk -v want="$$series" '$$2 != want { print "  " $$1 " declares " $$2 }'); \
	if [ -n "$$bad" ]; then \
		echo "python-series-guard: a workflow declares a python series other than $$series, which is"; \
		echo "what render/Dockerfile's FROM line declares and therefore what production runs:"; \
		printf '%s\n' "$$bad"; \
		echo "Change them together, or change the Dockerfile if the move is deliberate; the digest"; \
		echo "on that FROM line has to be re-resolved when the series moves."; \
		exit 1; \
	fi; \
	if $(RENDER_PYTHON) -c 'import sys' >/dev/null 2>&1; then \
		got=$$($(RENDER_PYTHON) -c 'import sys; print("%d.%d" % sys.version_info[:2])'); \
		if [ "$$got" != "$$series" ]; then \
			where=$$(IFS=:; for d in $$PATH; do [ -x "$$d/$(RENDER_PYTHON)" ] && { echo "$$d/$(RENDER_PYTHON)"; break; }; done); \
			real=$$($(RENDER_PYTHON) -c 'import os, sys; print(os.path.realpath(sys.executable))' 2>/dev/null); \
			echo "python-series-guard: the interpreter read was $${where:-unknown}"; \
			if [ -n "$$real" ] && [ "$$real" != "$$where" ]; then \
				echo "python-series-guard: that file reports itself as $$real"; \
			fi; \
			echo "python-series-guard: $(RENDER_PYTHON) reports series $$got, and render/Dockerfile"; \
			echo "declares $$series. The binary check-render runs is not the series it is named for,"; \
			echo "so the venv would be built on an interpreter nobody declared."; \
			echo "  PATH order is what decided that file: another copy of the tool can sit further"; \
			echo "  along PATH, and an install that writes to a different directory leaves this"; \
			echo "  reading unchanged."; \
			exit 1; \
		fi; \
		echo "python-series-check: series $$series agrees across render/Dockerfile, $$(printf '%s\n' "$$declared" | wc -l | tr -d ' ') workflow declaration(s) and $(RENDER_PYTHON)"; \
	else \
		echo "python-series-check: series $$series agrees across render/Dockerfile and $$(printf '%s\n' "$$declared" | wc -l | tr -d ' ') workflow declaration(s); $(RENDER_PYTHON) is not on this machine, so it was not compared, and check-render refuses on it"; \
	fi

DOCS_VENV := .venv-docs
DOCS_STAMP := $(DOCS_VENV)/.requirements-stamp
DOCS_PREAMBLE := requirements-docs.txt.preamble
DOCS_VENV_DRIFT := $(call venv-drift,$(DOCS_VENV),$(PYTHON_ID))

$(DOCS_STAMP): requirements-docs.txt
	@command -v python3 >/dev/null 2>&1 || { \
		echo "make docs needs python3, and this machine has none on PATH."; \
		echo; \
		echo "It is not skipped when it cannot run: a documentation target that reports success"; \
		echo "because it never executed is worse than one that is absent, since the green is read as"; \
		echo "a verdict. Install Python 3 (macOS: brew install python; Debian/Ubuntu: apt install"; \
		echo "python3 python3-venv) and run it again. The rest of 'make check' needs none of this,"; \
		echo "which is why the handbook has a target of its own."; \
		exit 1; \
	}
ifneq ($(DOCS_VENV_DRIFT),)
	@echo "docs: rebuilding $(DOCS_VENV): $(DOCS_VENV_DRIFT)"
endif
	@echo "docs: creating $(DOCS_VENV) from requirements-docs.txt (pinned; this runs once)"
	@python3 -m venv --clear $(DOCS_VENV)
	# --only-binary :all: and not --require-hashes alone, for the reason render/Dockerfile measured
	# against its own install: requirements-docs.txt lists the sdist's hash beside every wheel's,
	# because pip-compile resolves one entry per distribution, so a rejected wheel hash does not stop
	# pip -- it falls back to the sdist, whose own hash in the same list is intact, and builds from
	# source. The option is what makes the refusal reach the wheel. Measured on 2026-12-10 that the
	# whole tree installs under it on 3.12 and on 3.15, which is what makes it affordable here.
	@$(DOCS_VENV)/bin/pip install --quiet --disable-pip-version-check --require-hashes \
		--only-binary :all: -r requirements-docs.txt
	@touch $@

.PHONY: docs-requirements
# The regeneration of requirements-docs.txt, in the mould render-requirements established: the
# generated file is the versioned preamble concatenated with pip-compile's output, so no line of it
# is hand written, and a hand edit shows up as a diff from running this target on a clean tree.
#
# python3 and not $(RENDER_PYTHON). pip-compile resolves for the interpreter that runs it, and the
# interpreter that installs the result is the one .venv-docs is built with, which is this one; the
# sidecar's series is declared by render/Dockerfile because that is production, and the handbook's
# toolchain has no production interpreter to match. The two were measured to resolve the same tree,
# and the measurement is written in $(DOCS_PREAMBLE) rather than here, because it belongs to the
# file it describes.
#
# The venv is rebuilt with --clear on every run, which is why nothing here checks it for drift, and
# UPGRADE_PACKAGE is the one way to move a pin without editing requirements-docs.in. Without it the
# target is idempotent, which is the property the no-diff check above depends on.
docs-requirements: ## Regenerate requirements-docs.txt from requirements-docs.in and the versioned preamble
	@case '$(UPGRADE_PACKAGE)' in \
		'') ;; \
		*[!A-Za-z0-9._-]*) \
			echo "docs-requirements: UPGRADE_PACKAGE='$(UPGRADE_PACKAGE)' is not a distribution name."; \
			echo "It reaches pip-compile as --upgrade-package, which takes one name and nothing else."; \
			exit 1 ;; \
	esac
	@echo "docs-requirements: $$(python3 -V 2>&1), pip $(PIP_VERSION), pip-tools $(PIP_TOOLS_VERSION)"
	@python3 -m venv --clear $(PIP_COMPILE_VENV)
	@$(PIP_COMPILE_VENV)/bin/pip install --quiet --disable-pip-version-check \
		pip==$(PIP_VERSION) pip-tools==$(PIP_TOOLS_VERSION)
	@$(PIP_COMPILE_VENV)/bin/pip-compile --quiet --generate-hashes --no-header \
		$(if $(UPGRADE_PACKAGE),--upgrade-package $(UPGRADE_PACKAGE),) \
		--output-file=requirements-docs.txt requirements-docs.in
	@new=requirements-docs.txt.new; \
	cat $(DOCS_PREAMBLE) requirements-docs.txt > "$$new" || { rm -f "$$new"; exit 1; }; \
	mv "$$new" requirements-docs.txt
	@echo "docs-requirements: wrote requirements-docs.txt from $(DOCS_PREAMBLE) and requirements-docs.in"

# Three steps, and the split is where the work belongs rather than where it started. The build is
# what checks links and anchors: mkdocs.yml raises validation.links and --strict turns each into a
# failure, so the slug is judged by whoever generates it. handbook_check.py is left with the two
# things mkdocs has no opinion about, both languages of every page and the same sections in each.
# The stamp is the third, and it is why the recipe is one shell block.
#
# The site has to say which point of the history it describes, because publication is manual by
# decision and so the lag is not prevented, it is detected -- and nothing can detect it while the
# page says nothing about itself. Every value comes from git at build time. None is written here, in
# mkdocs.yml or on a page: a version literal is a second place for the truth to live, and the
# written one is always the one that goes stale.
#
# A build that cannot name a release does not invent one, and 'nearest reachable tag' counts as
# inventing. `git describe --tags --exact-match` fails both when no tag is reachable and when HEAD
# is past one, and either way release reads 'unreleased' rather than v1.0.0, because a site claiming
# to document v1.0.0 while describing ten commits past it hands the reader a confidence they should
# not have. --dirty rides along for the case the exact match cannot see on its own: at a tag with
# modified tracked files, the bare tag would be a claim about a commit this build does not match.
#
# That is not an edge case, it is the common one. docs.yml builds on pull_request and on push, where
# actions/checkout fetches depth 1 and no tags, so git describe has nothing to describe with, and
# the stamp has to stay green while saying so.
#
# One shell block on purpose: site/version.json and the footer stamp read the same four variables,
# computed once, so the copy a machine reads and the copy a human reads cannot disagree. The JSON is
# written after the build and never by mkdocs, because mkdocs empties the whole site directory
# before writing it; the commit the JSON carries is full and the page's is the leading 12, from that
# same value. Four values and no network, no new pip pin: git, date and printf.
#
# The four are then asserted non-empty, and that is a check rather than the shape of a command. Every
# `|| echo` above fires on a non-zero status only, so a git that answers empty WITH status zero, or a
# future edit of one of these lines, yields `"release": ""` in the JSON and an empty token in the
# footer with nothing refusing it. Empty is the worst of the three states: a person sees a gap, but a
# parser sees a filled field, and the consumer is already decided -- site-stamp-check compares these
# fields to decide whether the published site has fallen behind, so an empty one there becomes a
# comparison against nothing, which is agreement by omission. 'unreleased' and 'unstamped' stay
# legitimate: they are what the build says when it cannot name a release, and they are values rather
# than absence.
#
# Fail-closed, before the build and before the write: no stamp beats an empty stamp. It names every
# field that came back empty and not the first, because a message that says 'a field' sends the
# reader to check all four.
#
# What this costs the gate, written here so it is not discovered inside a red: a refusal here fails
# the whole `make check` and not just a documentation command, because check-docs is one of the five
# groups `check` is made of. That is the intent and not a side effect. The stamp is the contract with
# whoever reads the site, and the only thing that lets this tree notice the site has fallen behind; a
# stamp that cannot be computed is a gate failure and never a footer ornament.
.PHONY: docs
docs: $(DOCS_STAMP) ## Build the handbook (--strict), stamped from git with the state it documents
	@set -e; \
	release=$$(git describe --tags --exact-match --dirty 2>/dev/null || echo unreleased); \
	describe=$$(git describe --tags --dirty 2>/dev/null || echo unreleased); \
	commit=$$(git rev-parse HEAD 2>/dev/null || echo unknown); \
	built=$$(date -u +%Y-%m-%dT%H:%M:%SZ); \
	empty=''; \
	[ -n "$$release" ] || empty="$$empty release"; \
	[ -n "$$describe" ] || empty="$$empty describe"; \
	[ -n "$$commit" ] || empty="$$empty commit"; \
	[ -n "$$built" ] || empty="$$empty built"; \
	if [ -n "$$empty" ]; then \
		echo "docs: refusing to stamp the site, empty field(s):$$empty" >&2; \
		echo "docs: an empty stamp field reads as absent to a person and as filled to a parser," >&2; \
		echo "docs: and site-stamp-check compares these fields; nothing was built or written." >&2; \
		exit 1; \
	fi; \
	PEART_SITE_DESCRIBE="$$describe" \
	PEART_SITE_COMMIT_SHORT="$$(printf '%.12s' "$$commit")" \
	PEART_SITE_BUILT_DATE="$$(printf '%.10s' "$$built")" \
		$(DOCS_VENV)/bin/mkdocs build --strict; \
	printf '{\n  "release": "%s",\n  "describe": "%s",\n  "commit": "%s",\n  "built": "%s"\n}\n' \
		"$$release" "$$describe" "$$commit" "$$built" >site/version.json; \
	echo "docs: stamped site/version.json release=$$release describe=$$describe built=$$built"
	@$(DOCS_VENV)/bin/python tools/handbook_check.py handbook

.PHONY: docs-serve
docs-serve: $(DOCS_STAMP) ## Live preview of the handbook at http://127.0.0.1:8000
	@$(DOCS_VENV)/bin/mkdocs serve

# The other half of a decision, and not a gate. The documentation site is published by hand, which
# is deliberate: automating it would keep a publishing token in reach of third-party action code on
# every release, which is the risk this tree spent a month reducing. The lag is therefore not
# prevented, it is detected, and this is what detects it.
#
# Outside `check` on purpose, and it could not be inside it: this target reads a host on the
# internet, so a gate that included it would fail on a laptop with no network and would make the
# tree's own verdict depend on somebody else's uptime. It runs from the scheduled workflow, and from
# here by hand.
#
# SITE_RELEASE skips the gh call, which is what makes the whole target runnable against a controlled
# release: `make site-stamp-check SITE_RELEASE=v1.0.0 SITE_STAMP_URL=http://127.0.0.1:8099/version.json`
# is how the three refusals were measured. Left empty, gh answers, and gh is asked rather than a
# literal repository name written here because a literal is one more thing to update on a rename;
# it resolves the repository from the checkout's own remote.
# The address of the published site, declared here because it is no longer in the binary.
#
# It was a Go constant until THE-ADDRESS-LIVES-WHERE-THE-PRODUCT-DOES-NOT, which put the supplier's
# hostname inside the artefact the consultancy installs in a client's environment: `strings` on the
# binary found it, and whoever reviews that environment's egress policy had to be told why a product
# whose own description says `self-hosted and offline` carries an address on the internet. It never
# dialled without somebody invoking the subcommand, and the question arrived all the same.
#
# So the caller declares it and the program refuses without it. No default on the Go side,
# deliberately: a default is how an address finds its way back into the binary, one convenience at a
# time. `?=` so the override below still works, and site-address-guard holds this line in step with
# the other files that name the site.
SITE_STAMP_URL ?= https://peart.minima.net.br/version.json

.PHONY: site-stamp-check
site-stamp-check: ## Check the published documentation site documents the latest release
	@set -e; \
	release='$(SITE_RELEASE)'; \
	if [ -z "$$release" ]; then \
		command -v gh >/dev/null 2>&1 || { \
			echo "site-stamp-check needs the GitHub CLI to ask which release is the latest, and this"; \
			echo "machine has none on PATH. Install gh (macOS: brew install gh; Debian/Ubuntu: see"; \
			echo "cli.github.com), or pass the release yourself with SITE_RELEASE=vX.Y.Z, which is also"; \
			echo "how this target is run against a controlled release."; \
			exit 1; \
		}; \
		release=$$(gh release view --json tagName --jq .tagName); \
	fi; \
	$(GO) run ./cmd/peart site-stamp-check -release "$$release" -url '$(SITE_STAMP_URL)'

.PHONY: site-address-guard
# A program and not a recipe, and three languages decide that: the address is declared in YAML, in a
# make variable and in Markdown prose, each with a written form of its own, and a refusal has to name
# two files and two values for the repair to be a decision instead of a search. Three passes of
# `grep` would read less and could not say which pair disagreed.
#
# The file list comes from `git ls-files`, the arrangement binary-guard established: the domain is
# what is versioned, so a fourth declarant is read the day it is born rather than when somebody
# remembers to extend a list of paths.
site-address-guard: ## Every file that declares the documentation site's address declares the same one
	@git ls-files -z | $(GO) run ./cmd/peart site-address-check -0

# SELFTEST_REQUIRE_ALL turns a case that did not run into a failure. Empty by default.
#
# The default is the maintainer's machine, where gitleaks or golangci-lint missing from PATH is not a
# defect of this tree, and a skip printed with the preflight's own reason beside it is the honest
# report. The CI job sets it, because there a skip means a guard went unproved while the job reported
# green, which is the same empty green this target exists to refuse one layer up (task
# A-SKIPPED-CASE-IS-NOT-A-PROVEN-GUARD).
#
# What the flag changes is what a skip MEANS, never what the target does: the same cases run in the
# same order, plant the same defects and use the same vault either way. That is why it is a decision
# of whoever invokes the target and not a default written here.
SELFTEST_REQUIRE_ALL ?=

# Where guards-selftest keeps the lock that stops a second instance of itself.
#
# Two runs at once do not coexist, and the collision is not misuse: the target refuses a dirty tree,
# mutating a guard dirties the tree, so a `git worktree` is the way the tool itself points. What the
# second run gets is `Error: parallel golangci-lint is running`, from a lock golangci-lint keeps per
# user and machine-wide, and it arrives as three BROKEN lint cases that are no defect of any tree
# (task THE-SELFTEST-REFUSES-A-SECOND-INSTANCE). The task before this one separated NOT PROVEN from
# BROKEN so that environment would not arrive disguised as defect; here it arrived as the worst of
# the three words, in the one tool whose whole job is saying whether a guard still bites.
#
# The address carries the uid and not the tree, because the lock it stands in for is per user and
# machine-wide: a worktree, a second clone and a copy of the tree in another directory all collide,
# and a lock under .git would only ever see the first of those.
#
# TMPDIR and not the user's cache, deliberately. A lock in a cache survives a reboot, and after one
# a recorded pid can name an unrelated live process, which is a refusal nobody can explain. TMPDIR
# is cleared at boot, so the only orphan left is one from this boot, where pid reuse is remote. On
# macOS TMPDIR is already per user; on Linux it is usually shared, which is why the uid is in the
# name rather than trusted to the directory. Unset TMPDIR falls back to /tmp, and the fallback is
# not cosmetic: an empty one would put the lock in the current directory, which is the tree, where it
# would be caught by this target's own dirty-tree refusal one line later.
#
# An orphan is taken over and never waited on, because a lock somebody has to delete by hand becomes
# folklore: the next person reads a refusal naming a pid that died days ago and has no reason to
# suspect the file. Takeover wants the pid dead and the hostname matching; a differing hostname
# refuses, since a process on another host cannot be asked whether it is alive. A lock directory with
# no readable owner is taken over too, that being a run that died between the mkdir and the write,
# with nothing left to ask.
SELFTEST_LOCK := $(shell d="$${TMPDIR:-/tmp}"; printf '%s/peart-guards-selftest-%s.lock' "$${d%/}" "$$(id -u)")

# Every file guards-selftest plants, in one list. It clears these before the run and removes them
# after it, and the list exists once because two copies of it would drift (task
# THE-GATE-REPAIRS-WHAT-IT-DEPENDS-ON).
#
# The sweep at the start is what keeps an interrupted run from poisoning the next one. A run that
# ends without reaching either of its traps leaves these on disk, and the state is hostile in a
# specific way: web/js/zz_guards_selftest_undeclared.js carries the very defect undeclared-check
# exists to catch, so the next `make check` fails in seconds over litter, and the next
# guards-selftest refuses to start at all, because it refuses a dirty tree by design. That is not
# hypothetical: the tree was found in exactly that state on 2026-10-02, with all sixteen present and
# undeclared-guard red on the planted file.
#
# Only this list, and never a sweep by name pattern or a git clean: the tree may carry untracked work
# belonging to whoever is operating, and destroying it to tidy up after ourselves would be a far
# worse bargain than the one this fixes. The names all begin with zz_guards_selftest or
# zz-guards-selftest so that a legitimate file colliding with one is not plausible, and that property
# is worth keeping when a case is added.
#
# A case planting a file outside this list would leak it, where the per-case registration this
# replaced could not. What catches that is the check already at the end of the run: a tree that did
# not come back clean counts as a failure and prints what was left behind.
SELFTEST_ARTEFACTS := \
	internal/report/zz_guards_selftest_fmt.go \
	internal/report/zz_guards_selftest_long.go \
	internal/webtest/zz_guards_selftest_click.go \
	internal/portaltest/zz_guards_selftest_click.go \
	internal/httpapi/zz_guards_selftest_click.go \
	internal/webtest/zz_guards_selftest_chain.go \
	internal/webtest/zz_guards_selftest_chainclick.go \
	internal/httpapi/zz_guards_selftest_chain.go \
	internal/webtest/zz_guards_selftest_wait.go \
	internal/portaltest/zz_guards_selftest_wait.go \
	internal/httpapi/zz_guards_selftest_wait.go \
	internal/portal/zz_guards_selftest_import.go \
	internal/portal/zz_guards_selftest_import_test.go \
	web/js/zz_guards_selftest_undeclared.js \
	internal/store/zz_guards_selftest_errcheck.go \
	internal/store/zz_guards_selftest_govet.go \
	internal/store/zz_guards_selftest_ineffassign.go \
	internal/store/zz_guards_selftest_staticcheck.go \
	internal/store/zz_guards_selftest_unused.go \
	internal/store/zz_guards_selftest_gosec.go \
	internal/store/zz_guards_selftest_doccomment_test.go \
	internal/store/zz_guards_selftest_directive.go \
	internal/report/zz_guards_selftest_emdash.go \
	internal/report/zz_guards_selftest_secret.go \
	zz-guards-selftest-binary \
	web/vendor/zz-guards-selftest.js

# A case's needle names what the defect makes the guard SAY, never where the defect sits.
#
# `red` takes a target and then one or more needles, and every one of them has to appear in the
# refusal: a conjunction, deliberately, because the alternative loosens the case. Under a disjunction
# a case with two needles passes on either, so adding a needle to an assertion that already held
# could only ever weaken it, and nobody reading `red g "a" "b"` would expect that. A case that wants
# one of two phrasings says so by naming the phrase they share. A case naming no needle at all is a
# failure and not a pass, for the same reason: `for needle in "$@"` over nothing would otherwise
# accept any refusal whatsoever, which is a guard proved to fail rather than a guard proved to fail
# at the right thing.
#
# The rule about position is task THE-NEEDLE-NAMES-THE-DEFECT-NOT-THE-LINE, and the census that
# produced it found exactly one offender in 85 needles: "README.md:37", on the front-page case of
# handbook-methodology-guard. A needle carrying a line number asserts a property of the fixture and
# not of the guard, so a line inserted anywhere above the anchor the case greps turns that case into
# a BROKEN that names a defect this tree does not have -- the most expensive reading the target
# produces, spent on an edit that changed nothing. It is not hypothetical here: that same case broke
# twice already, both times on a markdown-only commit moving the line the needle named.
#
# Eight needles name a file with no number, and they stay. A path is stable under an edit above it,
# and for several of those cases the file is the whole of what the refusal is being judged on: a
# portal-guard refusal has to name api/portal-write-allowlist.txt or it is talking about something
# else.

# One assertion per verdict, and the helpers enforce it rather than trusting whoever writes a case.
#
# `red` and `steady` write the state that `verdict` and `verdict_scope` read at the end of a case, so
# a case calling either of them twice reports only the last call. That is not a style point: the
# checkout-credential-guard case used to plant two defects in sequence under one verdict, and a
# BROKEN from the first was overwritten by a pass from the second, so the case came out clean while
# half of what it tested could not be reported. The target exists to stop a check from quietly
# ceasing to bite, and one of its own cases was doing exactly that (task ONE-CASE-ONE-VERDICT). It
# is now two cases, each with its own mutation, needle, green and verdict.
#
# `assert_once` is shared by `red` and `steady` rather than duplicated, and the counter it guards is
# one counter and not one per helper, because a verdict reads one assertion: whichever helper writes
# second has nothing to write into that anybody reads. For the same reason the refusal sets BOTH
# red_ok and steady_ok: a case mixing the two would otherwise have the refusal written into the
# variable its own verdict ignores, which is the silence this replaces.
#
# `ready` resets the counter, because it is the one call every case makes first, and it makes it
# exactly once -- the `if ready <guard>; then` line IS the case opening. Resetting in `verdict`
# instead would work until a case ended some other way.
#
# Measured on the tree this was written against: 85 `red` calls for 84 `verdict` calls, and the
# difference was that one case. `steady` had no second caller anywhere, so its half of the rule is a
# property with no offender rather than a repair; it is enforced anyway because the hole is the same
# shape and finding out later costs a run that reports a clean case.

.PHONY: guards-selftest
guards-selftest: ## Prove every textual guard can fail: mutate, expect red, restore, expect green (mutates the tree, run by hand)
	@set -u; \
	lock='$(SELFTEST_LOCK)'; lock_held=no; me=$$(hostname); \
	lock_is_ours() { \
		case "$$lock" in */peart-guards-selftest-*.lock) return 0;; *) return 1;; esac; \
	}; \
	drop_lock_dir() { \
		lock_is_ours || return 0; \
		rm -f "$$lock/owner"; rmdir "$$lock" 2>/dev/null || true; \
	}; \
	release_lock() { \
		[ "$$lock_held" = yes ] || return 0; \
		lock_held=no; drop_lock_dir; \
	}; \
	write_owner() { \
		printf 'pid=%s host=%s tree=%s started=%s\n' "$$$$" "$$me" "$$(pwd)" \
			"$$(date -u '+%Y-%m-%dT%H:%M:%SZ')" > "$$lock/owner"; \
		lock_held=yes; \
	}; \
	describe_lock() { \
		if [ -r "$$lock/owner" ]; then cat "$$lock/owner"; else echo 'pid=? host=? tree=?'; fi; \
	}; \
	take_lock() { \
		if ! lock_is_ours; then \
			echo "guards-selftest: SELFTEST_LOCK is not this target's lock: $$lock" >&2; \
			return 1; \
		fi; \
		if mkdir "$$lock" 2>/dev/null; then write_owner; return 0; fi; \
		owner=$$(describe_lock); \
		owner_pid=$${owner#*pid=}; owner_pid=$${owner_pid%% *}; \
		owner_host=$${owner#*host=}; owner_host=$${owner_host%% *}; \
		if [ "$$owner_host" != '?' ] && [ "$$owner_host" != "$$me" ]; then \
			echo "guards-selftest: the lock belongs to host $$owner_host, and this is $$me. A process" >&2; \
			echo "on another host cannot be asked whether it is alive, so this refuses instead of" >&2; \
			echo "guessing. If that lock is stale, remove $$lock by hand." >&2; \
			return 1; \
		fi; \
		if [ "$$owner_pid" != '?' ] && kill -0 "$$owner_pid" 2>/dev/null; then \
			echo "guards-selftest refuses to start beside another instance of itself. The second" >&2; \
			echo "run gets 'Error: parallel golangci-lint is running', from a lock golangci-lint" >&2; \
			echo "keeps per user and machine-wide, and reports it as BROKEN lint cases that are no" >&2; \
			echo "defect of any tree. Wait for the run in flight, or read its log. On CI this is the" >&2; \
			echo "second line of defence: the workflow's own concurrency block cancels the previous" >&2; \
			echo "run, and if that block ever goes, this refusal is the only one left." >&2; \
			return 1; \
		fi; \
		if [ "$$owner_pid" = '?' ]; then \
			echo "guards-selftest: the lock has no readable owner, so a run died between taking it and"; \
			echo "writing who it was. Taking it over."; \
		else \
			echo "guards-selftest: the lock is orphaned, pid $$owner_pid is gone. Taking it over: that"; \
			echo "run died without releasing it, which is what kill -9 does."; \
		fi; \
		drop_lock_dir; \
		if mkdir "$$lock" 2>/dev/null; then write_owner; return 0; fi; \
		return 1; \
	}; \
	if ! take_lock; then \
		echo "  holder:    $$(describe_lock)" >&2; \
		echo "  this tree: $$(pwd)" >&2; \
		echo "  lock:      $$lock" >&2; \
		exit 1; \
	fi; \
	trap release_lock EXIT; \
	for f in $(SELFTEST_ARTEFACTS); do rm -f "$$f"; done; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "guards-selftest refuses a dirty tree: it mutates versioned files and puts them back from"; \
		echo "copies, and it will not gamble with work that is not committed. Commit or stash first."; \
		exit 1; \
	fi; \
	vault=$$(mktemp -d); \
	saved=''; cases=0; ran=0; skipped=0; fails=0; \
	require='$(SELFTEST_REQUIRE_ALL)'; unproved=''; \
	state=run; skip_why=''; skip_full=''; red_ok=no; red_why=''; green_ok=no; asserted=0; \
	stash() { printf '%s' "$$1" | tr / _; }; \
	cleanup() { \
		for f in $(SELFTEST_ARTEFACTS); do rm -f "$$f"; done; \
		for f in $$saved; do cp "$$vault/$$(stash "$$f")" "$$f" 2>/dev/null || true; done; \
		rm -rf "$$vault"; \
		release_lock; \
	}; \
	trap 'cleanup; exit 130' HUP INT TERM; \
	trap cleanup EXIT; \
	save() { cp "$$1" "$$vault/$$(stash "$$1")"; saved="$$saved $$1"; }; \
	restore() { \
		cp "$$vault/$$(stash "$$1")" "$$1"; \
		cmp -s "$$vault/$$(stash "$$1")" "$$1" || { echo "guards-selftest: could not put $$1 back; stopping."; exit 1; }; \
	}; \
	mutate() { sed "$$2" "$$1" > "$$vault/mutated" && cp "$$vault/mutated" "$$1"; }; \
	ready() { \
		asserted=0; \
		if out=$$($(MAKE) --no-print-directory -s $$1 2>&1); then state=run; return 0; fi; \
		state=skip; \
		skip_full=$$(printf '%s\n' "$$out" | grep -v '^[[:space:]]*$$' | head -1); \
		skip_why=$$(printf '%s' "$$skip_full" | cut -c1-48); \
		return 1; \
	}; \
	assert_once() { \
		if [ "$$asserted" -gt 0 ]; then \
			red_ok=no; steady_ok=no; \
			red_why='the case asserted twice; one red or steady per verdict'; \
			steady_why="$$red_why"; \
			return 1; \
		fi; \
		asserted=1; \
	}; \
	red() { \
		assert_once || return; \
		target=$$1; shift; \
		if [ $$# -eq 0 ]; then red_ok=no; red_why='the case named no needle at all'; return; fi; \
		out=$$($(MAKE) --no-print-directory -s $$target 2>&1); \
		if [ $$? -eq 0 ]; then red_ok=no; red_why='the mutation did not fail it'; return; fi; \
		for needle in "$$@"; do \
			if ! printf '%s' "$$out" | grep -qF "$$needle"; then \
				red_ok=no; red_why="it failed without saying \"$$needle\""; return; \
			fi; \
		done; \
		red_ok=yes; red_why=''; \
	}; \
	steady() { \
		assert_once || return; \
		if $(MAKE) --no-print-directory -s $$1 >/dev/null 2>&1; then steady_ok=yes; steady_why=''; \
		else steady_ok=no; steady_why='it spoke about something outside its own declared scope'; fi; \
	}; \
	green() { \
		if $(MAKE) --no-print-directory -s $$1 >/dev/null 2>&1; then green_ok=yes; else green_ok=no; fi; \
	}; \
	note_skip() { \
		skipped=$$((skipped+1)); \
		unproved="$$unproved$$(printf '\n    %s (%s)\n      the preflight refused: %s' "$$1" "$$2" "$$skip_full")"; \
		if [ -n "$$require" ]; then \
			printf '  %-24s %-46s NOT PROVEN: it could not run here (%s)\n' "$$1" "$$2" "$$skip_why"; \
		else \
			printf '  %-24s %-46s skipped: cannot run here (%s)\n' "$$1" "$$2" "$$skip_why"; \
		fi; \
	}; \
	verdict() { \
		cases=$$((cases+1)); \
		if [ "$$state" = skip ]; then \
			note_skip "$$1" "$$2"; \
		elif [ "$$red_ok" = yes ] && [ "$$green_ok" = yes ]; then \
			ran=$$((ran+1)); \
			printf '  %-24s %-46s red under mutation, green after restore\n' "$$1" "$$2"; \
		else \
			fails=$$((fails+1)); \
			if [ "$$red_ok" != yes ]; then printf '  %-24s %-46s BROKEN: %s\n' "$$1" "$$2" "$$red_why"; \
			else printf '  %-24s %-46s BROKEN: still red after restore\n' "$$1" "$$2"; fi; \
		fi; \
	}; \
	verdict_scope() { \
		cases=$$((cases+1)); \
		if [ "$$state" = skip ]; then \
			note_skip "$$1" "$$2"; \
		elif [ "$$steady_ok" = yes ] && [ "$$green_ok" = yes ]; then \
			ran=$$((ran+1)); \
			printf '  %-24s %-46s green under an out-of-scope mutation\n' "$$1" "$$2"; \
		else \
			fails=$$((fails+1)); \
			if [ "$$steady_ok" != yes ]; then printf '  %-24s %-46s BROKEN: %s\n' "$$1" "$$2" "$$steady_why"; \
			else printf '  %-24s %-46s BROKEN: still red after restore\n' "$$1" "$$2"; fi; \
		fi; \
	}; \
	echo "guards-selftest: every textual guard in 'check', each planted with the defect it exists to catch."; \
	echo; \
	if ready fmt-check; then \
	f=internal/report/zz_guards_selftest_fmt.go; \
	printf 'package report\n\nfunc  zzGuardsSelftestFmt()  {}\n' > $$f; \
	red fmt-check "not gofmt'd"; rm -f $$f; green fmt-check; \
	fi; \
	verdict fmt-check "a .go file that is not gofmt'd"; \
	if ready line-length; then \
	f=internal/report/zz_guards_selftest_long.go; \
	awk 'BEGIN { while (length(s) < 130) s = s "x"; printf "package report\n\n// %s\n", s }' > $$f; \
	red line-length "lines above 120 columns"; rm -f $$f; green line-length; \
	fi; \
	verdict line-length "a .go line of 130 columns"; \
	if ready dead-css; then \
	f=web/shell.css; save $$f; \
	printf '.peart-zz-guards-selftest { color: red; }\n' >> $$f; \
	red dead-css "CSS class selectors nothing emits"; restore $$f; green dead-css; \
	fi; \
	verdict dead-css "a CSS class no page or component emits"; \
	if ready click-guard; then \
	f=internal/webtest/zz_guards_selftest_click.go; \
	printf 'package webtest\n\nimport "github.com/chromedp/chromedp"\n\nvar _ = chromedp.Click("#zz-guards-selftest")\n' > $$f; \
	red click-guard "bare chromedp.Click"; rm -f $$f; green click-guard; \
	fi; \
	verdict click-guard "a bare chromedp.Click in internal/webtest"; \
	if ready click-guard; then \
	f=internal/portaltest/zz_guards_selftest_click.go; \
	printf 'package portaltest\n\nimport "github.com/chromedp/chromedp"\n\nvar _ = chromedp.Click("#zz-guards-selftest")\n' > $$f; \
	red click-guard "bare chromedp.Click"; rm -f $$f; green click-guard; \
	fi; \
	verdict click-guard "a bare chromedp.Click in internal/portaltest"; \
	if ready click-guard; then \
	f=internal/httpapi/zz_guards_selftest_click.go; \
	printf 'package httpapi\n\nimport "github.com/chromedp/chromedp"\n\nvar _ = chromedp.Click("#zz-guards-selftest")\n' > $$f; \
	red click-guard "bare chromedp.Click"; rm -f $$f; green click-guard; \
	fi; \
	verdict click-guard "a bare chromedp.Click in internal/httpapi"; \
	if ready chain-guard; then \
	f=internal/webtest/zz_guards_selftest_chain.go; \
	printf 'package webtest\n\nvar _ = "rows.find((r) => r.ok).querySelectorAll(x)"\n' > $$f; \
	red chain-guard "chains straight off a search by predicate"; rm -f $$f; green chain-guard; \
	fi; \
	verdict chain-guard "a chain off a .find(...) that may not match"; \
	if ready chain-guard; then \
	f=internal/webtest/zz_guards_selftest_chainclick.go; \
	printf 'package webtest\n\nvar zzGuardsSelftestChainClick = rowsExpr + ".click()"\n' > $$f; \
	red chain-guard "appended to a browser expression by Go string concatenation"; rm -f $$f; \
	green chain-guard; \
	fi; \
	verdict chain-guard "a .click() appended to an expression in Go"; \
	if ready chain-guard; then \
	f=internal/httpapi/zz_guards_selftest_chain.go; \
	printf 'package httpapi\n\nimport "github.com/chromedp/chromedp"\n\nvar _ = chromedp.Click\n\nvar _ = "rows.find((r) => r.ok).querySelectorAll(x)"\n' > $$f; \
	red chain-guard "chains straight off a search by predicate"; rm -f $$f; green chain-guard; \
	fi; \
	verdict chain-guard "the same chain in internal/httpapi, the third suite"; \
	if ready wait-guard; then \
	f=internal/webtest/zz_guards_selftest_wait.go; \
	printf 'package webtest\n\nimport (\n\t"time"\n\n\t"github.com/chromedp/chromedp"\n)\n\nvar _ = chromedp.WithPollingTimeout(time.Second)\n' > $$f; \
	red wait-guard "a wait with its own deadline"; rm -f $$f; green wait-guard; \
	fi; \
	verdict wait-guard "a wait carrying its own deadline"; \
	if ready wait-guard; then \
	f=internal/portaltest/zz_guards_selftest_wait.go; \
	printf 'package portaltest\n\nimport (\n\t"time"\n\n\t"github.com/chromedp/chromedp"\n)\n\nvar _ = chromedp.WithPollingTimeout(time.Second)\n' > $$f; \
	red wait-guard "a wait with its own deadline"; rm -f $$f; green wait-guard; \
	fi; \
	verdict wait-guard "the same deadline in internal/portaltest"; \
	if ready wait-guard; then \
	f=internal/httpapi/zz_guards_selftest_wait.go; \
	printf 'package httpapi\n\nimport (\n\t"time"\n\n\t"github.com/chromedp/chromedp"\n)\n\nvar _ = chromedp.WithPollingTimeout(time.Second)\n' > $$f; \
	red wait-guard "a wait with its own deadline"; rm -f $$f; green wait-guard; \
	fi; \
	verdict wait-guard "the same deadline in internal/httpapi, the third suite"; \
	if ready mount-guard; then \
	f=deploy/systemd/peart-portal.service; save $$f; \
	printf 'ReadWritePaths=/var/lib/peart/zz-guards-selftest\n' >> $$f; \
	red mount-guard "zz-guards-selftest"; restore $$f; green mount-guard; \
	fi; \
	verdict mount-guard "a unit path no RequiresMountsFor covers"; \
	if ready render-isolation-guard; then \
	f=deploy/systemd/peart-render.service; save $$f; \
	mutate $$f 's/^PrivateNetwork=yes$$/PrivateNetwork=no/'; \
	red render-isolation-guard "no longer declares PrivateNetwork=yes"; restore $$f; green render-isolation-guard; \
	fi; \
	verdict render-isolation-guard "the renderer gets a network back"; \
	if ready portal-import-guard; then \
	f=internal/portal/zz_guards_selftest_import.go; \
	printf 'package portal\n\nimport _ "github.com/mentesan/peart/internal/httpapi"\n' > $$f; \
	red portal-import-guard "depends on internal/httpapi"; rm -f $$f; green portal-import-guard; \
	fi; \
	verdict portal-import-guard "the portal importing the internal surface"; \
	if ready portal-import-guard; then \
	f=internal/portal/zz_guards_selftest_import_test.go; \
	printf 'package portal\n\nimport _ "github.com/mentesan/peart/internal/httpapi"\n' > $$f; \
	red portal-import-guard "depends on internal/httpapi"; rm -f $$f; green portal-import-guard; \
	fi; \
	verdict portal-import-guard "the same import, reachable only from a test"; \
	if ready licence-header-guard; then \
	f=internal/config/clientip.go; save $$f; \
	mutate $$f '1,2d'; \
	red licence-header-guard "carry no licence header"; restore $$f; green licence-header-guard; \
	fi; \
	verdict licence-header-guard "an authored file loses its SPDX header"; \
	if ready catalogue-licence-guard; then \
	f=catalogs/crosswalks/cwe-nist-800-53-rev5-1.0.yaml; save $$f; \
	mutate $$f '1s|.*|# SPDX-License-Identifier: CC-BY-SA-4.0|'; \
	red catalogue-licence-guard "expected CC-BY-4.0 for its directory"; restore $$f; green catalogue-licence-guard; \
	fi; \
	verdict catalogue-licence-guard "a crosswalk claims the share-alike licence"; \
	if ready wordmark-home-guard; then \
	f=web/portal/account.html; save $$f; \
	mutate $$f 's|<a class="app-header-home" href="/">\(<img[^>]*>\)</a>|\1|'; \
	red wordmark-home-guard "its wordmark is not a link home"; restore $$f; green wordmark-home-guard; \
	fi; \
	verdict wordmark-home-guard "an authenticated page loses the way back"; \
	if ready wordmark-home-guard; then \
	f=web/portal/login.html; save $$f; \
	mutate $$f 's|<h1>\(<img src="/assets/peart-wordmark-white.png"[^>]*>\)</h1>|<h1><a class="app-header-home" href="/">\1</a></h1>|'; \
	red wordmark-home-guard "carries no <peart-header-identity>"; restore $$f; green wordmark-home-guard; \
	fi; \
	verdict wordmark-home-guard "a page with no session offers the way back anyway"; \
	if ready portal-isolation-guard; then \
		f=deploy/systemd/peart-portal.service; save $$f; \
		mutate $$f '/^InaccessiblePaths=\/etc\/peart\/master.key$$/d'; \
		red portal-isolation-guard "no longer declares InaccessiblePaths=/etc/peart/master.key"; restore $$f; green portal-isolation-guard; \
	fi; \
	verdict portal-isolation-guard "the portal unit drops the master key denial"; \
	if ready deployment-isolation-guard; then \
	f=compose.yaml; save $$f; \
	mutate $$f 's|- reports:/var/lib/peart/reports:ro|- evidence:/var/lib/peart/evidence|'; \
	red deployment-isolation-guard "its source is the evidence volume"; restore $$f; \
	green deployment-isolation-guard; \
	fi; \
	verdict deployment-isolation-guard "the compose portal mounting the evidence volume"; \
	if ready deployment-isolation-guard; then \
	f=compose.yaml; save $$f; \
	mutate $$f '/^      - evidence:\/var\/lib\/peart\/evidence$$/d'; \
	red deployment-isolation-guard "declares no mount of the"; restore $$f; \
	green deployment-isolation-guard; \
	fi; \
	verdict deployment-isolation-guard "the peart service dropping the mount that pins the evidence"; \
	if ready deployment-isolation-guard; then \
	f=compose.yaml; save $$f; \
	mutate $$f '/^  peart-portal:/,/^  peart-render:/ s|^    restart: unless-stopped$$|    secrets: [master_key]|'; \
	red deployment-isolation-guard "declares secrets"; restore $$f; \
	green deployment-isolation-guard; \
	fi; \
	verdict deployment-isolation-guard "a way into the portal container this check does not model"; \
	if ready deployment-isolation-guard; then \
	f=compose.yaml; save $$f; \
	mutate $$f 's|^      - work:/work:ro$$|      - work:/work|'; \
	red deployment-isolation-guard "volume writable"; restore $$f; \
	green deployment-isolation-guard; \
	fi; \
	verdict deployment-isolation-guard "the render sidecar given the job directory writable"; \
	if ready deployment-isolation-guard; then \
	f=deploy/systemd/peart-render.service; save $$f; \
	mutate $$f '/^ReadOnlyPaths=\/var\/lib\/peart\/work$$/d'; \
	red deployment-isolation-guard "declares no ReadOnlyPaths"; restore $$f; \
	green deployment-isolation-guard; \
	fi; \
	verdict deployment-isolation-guard "the unit dropping the directive that keeps the job read-only"; \
	if ready ci-parity-guard; then \
	f=.github/workflows/ci.yml; save $$f; \
	mutate $$f 's|^        run: make check-spec$$|        run: echo skipped|'; \
	red ci-parity-guard "check-spec"; restore $$f; \
	green ci-parity-guard; \
	fi; \
	verdict ci-parity-guard "a gate group no workflow invokes any more"; \
	if ready group-contract-guard; then \
	f=deploy/systemd/peart.service; save $$f; \
	mutate $$f '/^SupplementaryGroups=peart-work$$/d'; \
	red group-contract-guard "no longer declares SupplementaryGroups=peart-work"; restore $$f; green group-contract-guard; \
	fi; \
	verdict group-contract-guard "a unit drops the shared group"; \
	if ready weasyprint-floor-guard; then \
	f=internal/report/render.go; save $$f; g=internal/report/doc.go; save $$g; \
	mutate $$f 's|^const sidecarMinVersion = "70.0"$$|// const sidecarMinVersion = "70.0"|'; \
	printf '\nconst sidecarMinVersion = "70.0"\n' >> $$g; \
	red weasyprint-floor-guard "declares no const sidecarMinVersion"; \
	restore $$f; restore $$g; green weasyprint-floor-guard; \
	fi; \
	verdict weasyprint-floor-guard "the Go declaration commented out, its text left in place"; \
	if ready weasyprint-floor-guard; then \
	rm -rf render/__pycache__; f=render/app.py; save $$f; \
	mutate $$f 's|^MIN_VERSION = (70, 0)$$|# MIN_VERSION = (70, 0)|'; \
	red weasyprint-floor-guard "no module-level assignment of MIN_VERSION"; \
	restore $$f; rm -rf render/__pycache__; green weasyprint-floor-guard; \
	fi; \
	verdict weasyprint-floor-guard "the sidecar's own assignment commented out"; \
	if ready weasyprint-floor-guard; then \
	rm -rf render/__pycache__; f=render/app.py; save $$f; \
	mutate $$f 's|^MIN_VERSION = (70, 0)$$|MIN_VERSION = (69, 0)|'; \
	red weasyprint-floor-guard "declarations disagree"; \
	restore $$f; rm -rf render/__pycache__; green weasyprint-floor-guard; \
	fi; \
	verdict weasyprint-floor-guard "the sidecar's floor moving under the Go one"; \
	if ready weasyprint-floor-guard; then \
	f=render/requirements.txt; save $$f; \
	mutate $$f 's|^weasyprint==70.0 |weasyprint==69.9 |'; \
	red weasyprint-floor-guard "declarations disagree"; restore $$f; green weasyprint-floor-guard; \
	fi; \
	verdict weasyprint-floor-guard "the resolved pin moving under both floors"; \
	if ready weasyprint-floor-guard; then \
	f=render/requirements.in; save $$f; \
	mutate $$f 's|^weasyprint==70.0$$|weasyprint==69.9|'; \
	red weasyprint-floor-guard "render/requirements.in"; restore $$f; green weasyprint-floor-guard; \
	fi; \
	verdict weasyprint-floor-guard "the pip source moving under the file it generates"; \
	if ready weasyprint-floor-guard; then \
	f=.github/workflows/ci.yml; save $$f; \
	mutate $$f 's|^      - run: python -m py_compile render/app.py$$|      - run: echo weasyprint 70.0 or newer|'; \
	red weasyprint-floor-guard "names WeasyPrint next to a number"; restore $$f; green weasyprint-floor-guard; \
	fi; \
	verdict weasyprint-floor-guard "a workflow naming a floor of its own again"; \
	if ready image-platform-guard; then \
	f=Dockerfile; save $$f; \
	mutate $$f '/^ARG TARGETOS TARGETARCH$$/d'; \
	red image-platform-guard "declares no ARG TARGETOS"; restore $$f; green image-platform-guard; \
	fi; \
	verdict image-platform-guard "the build stage losing the arguments that pick the target"; \
	if ready image-platform-guard; then \
	f=Dockerfile; save $$f; \
	mutate $$f 's|^FROM gcr.io/distroless|FROM --platform=$$BUILDPLATFORM gcr.io/distroless|'; \
	red image-platform-guard "assertion 4, the destinations"; restore $$f; green image-platform-guard; \
	fi; \
	verdict image-platform-guard "the final stage pinned to the build platform"; \
	if ready native-library-guard; then \
	f=.github/workflows/ci.yml; save $$f; \
	mutate $$f 's/libharfbuzz0b libharfbuzz-subset0/libharfbuzz0b libharfbuzz-subset0 libmadeup0/'; \
	red native-library-guard "do not name the same set" "libmadeup0" "render/Dockerfile"; \
	restore $$f; green native-library-guard; \
	fi; \
	verdict native-library-guard "a package the job installs and the image does not"; \
	if ready native-library-guard; then \
	f=render/Dockerfile; save $$f; \
	mutate $$f '/^        libharfbuzz-subset0 /d'; \
	red native-library-guard "do not name the same set" "does not name: libharfbuzz-subset0"; \
	restore $$f; green native-library-guard; \
	fi; \
	verdict native-library-guard "a package the image stopped installing"; \
	if ready native-library-guard; then \
	f=handbook/installation/prerequisites.pt.md; save $$f; \
	mutate $$f 's/libharfbuzz0b libharfbuzz-subset0/libharfbuzz0b/'; \
	red native-library-guard "do not name the same set" "prerequisites.pt.md"; \
	restore $$f; green native-library-guard; \
	fi; \
	verdict native-library-guard "the second of the two handbook pages going its own way"; \
	if ready native-library-guard; then \
	f=render/Dockerfile; save $$f; \
	mutate $$f '/^RUN apt-get update/s/ \\$$//'; \
	red native-library-guard "name no package at all"; restore $$f; green native-library-guard; \
	fi; \
	verdict native-library-guard "a declarant whose form broke, read as unreadable and not as empty"; \
	if ready handbook-modes-guard; then \
		f=handbook/installation/upgrading.md; save $$f; \
		mutate $$f 's|^sudo chmod 2750 /var/lib/peart/work$$|sudo chmod 2770 /var/lib/peart/work|'; \
		red handbook-modes-guard "configuration.md installs it"; restore $$f; green handbook-modes-guard; \
	fi; \
	verdict handbook-modes-guard "a page setting a governed directory to the wrong mode"; \
	if ready handbook-modes-guard; then \
		f=handbook/installation/configuration.pt.md; save $$f; \
		mutate $$f 's|-m 2750 /var/lib/peart/work$$|-m 2770 /var/lib/peart/work|'; \
		red handbook-modes-guard "do not install the same thing"; restore $$f; green handbook-modes-guard; \
	fi; \
	verdict handbook-modes-guard "the two source pages installing different modes"; \
	if ready handbook-modes-guard; then \
		f=handbook/installation/configuration.md; save $$f; \
		mutate $$f '/^sudo install -d /d'; \
		red handbook-modes-guard "yielded no 'sudo install -d"; restore $$f; green handbook-modes-guard; \
	fi; \
	verdict handbook-modes-guard "the source with no install -d line left in it"; \
	if ready handbook-methodology-guard; then \
		f=handbook/concepts/methodologies.md; save $$f; \
		mutate $$f 's|An engagement binds|An engagement adopts one or more methodology frameworks, that is, binds|'; \
		red handbook-methodology-guard "fused into one term"; restore $$f; green handbook-methodology-guard; \
	fi; \
	verdict handbook-methodology-guard "the handbook calling a methodology a framework"; \
	if ready handbook-methodology-guard; then \
		f=handbook/concepts/methodologies.pt.md; save $$f; \
		mutate $$f 's|Um engajamento vincula|Um engajamento adota um ou mais frameworks de metodologia, ou seja, vincula|'; \
		red handbook-methodology-guard "more than one methodology adopted"; restore $$f; green handbook-methodology-guard; \
	fi; \
	verdict handbook-methodology-guard "a page adopting more than one methodology"; \
	if ready handbook-methodology-guard; then \
		f=handbook/concepts/methodologies.md; save $$f; \
		mutate $$f 's|^## Coverage$$|## Coverage: a methodology is not a framework, and an engagement adopts more than one framework but binds a single methodology|'; \
		steady handbook-methodology-guard; restore $$f; green handbook-methodology-guard; \
	fi; \
	verdict_scope handbook-methodology-guard "a sentence naming both concepts to tell them apart"; \
	if ready handbook-methodology-guard; then \
		f=README.md; save $$f; \
		mutate $$f 's|^- Engagements with |- Engagements that adopt one or more methodology frameworks, with |'; \
		red handbook-methodology-guard "README.md" \
			"(methodology and framework fused into one term)" \
			"(more than one methodology adopted)"; \
		restore $$f; green handbook-methodology-guard; \
	fi; \
	verdict handbook-methodology-guard "the front page saying what the handbook stopped saying"; \
	if ready handbook-methodology-guard; then \
		f=CLAUDE.md; save $$f; \
		mutate $$f 's|^## Invariantes$$|## Invariantes\n\nUm engajamento adota um ou mais frameworks de metodologia.|'; \
		steady handbook-methodology-guard; restore $$f; green handbook-methodology-guard; \
	fi; \
	verdict_scope handbook-methodology-guard "the page that documents this guard, which names the term"; \
	if ready support-promise-guard; then \
		f=handbook/releases/index.pt.md; save $$f; \
		mutate $$f 's|^## Versões suportadas$$|## Versões suportadas: só a última versão lançada recebe correção de segurança|'; \
		red support-promise-guard "states which versions receive a security fix" \
			"(wording: recebe correção de segurança)"; \
		restore $$f; green support-promise-guard; \
	fi; \
	verdict support-promise-guard "the handbook promising a support window again"; \
	if ready support-promise-guard; then \
		f=SECURITY.md; save $$f; \
		mutate $$f '/^Only the latest released version receives security fixes\.$$/d'; \
		red support-promise-guard "states the support window 0 time(s)"; \
		restore $$f; green support-promise-guard; \
	fi; \
	verdict support-promise-guard "the declarant that stopped declaring"; \
	if ready support-promise-guard; then \
		f=handbook/releases/index.md; save $$f; \
		mutate $$f 's|^## Supported versions$$|## Supported versions: a security fix reaches the latest release only|'; \
		steady support-promise-guard; restore $$f; green support-promise-guard; \
	fi; \
	verdict_scope support-promise-guard "a page naming the subject without making the promise"; \
	if ready pull-request-reach-guard; then \
		f=.github/workflows/ci.yml; save $$f; \
		mutate $$f 's|^  pull_request:$$|  pull_request: {paths-ignore: ["**/*.md"]}|'; \
		red pull-request-reach-guard "filters its pull_request trigger by path" \
			"pull_request declares paths-ignore"; \
		restore $$f; green pull-request-reach-guard; \
	fi; \
	verdict pull-request-reach-guard "a pull request trigger filtered by a denylist"; \
	if ready pull-request-reach-guard; then \
		f=.github/workflows/ci.yml; save $$f; \
		mutate $$f 's|^  pull_request:$$|  pull_request: {paths: ["**/*.go"]}|'; \
		red pull-request-reach-guard "pull_request declares paths"; \
		restore $$f; green pull-request-reach-guard; \
	fi; \
	verdict pull-request-reach-guard "a pull request trigger filtered by an allowlist"; \
	if ready pull-request-reach-guard; then \
		f=.github/workflows/guards-selftest.yml; save $$f; \
		mutate $$f 's|^  push:$$|  push: {branches: [main], paths-ignore: ["**/*.md"]}|; /^    branches: \[main\]$$/d'; \
		steady pull-request-reach-guard; restore $$f; green pull-request-reach-guard; \
	fi; \
	verdict_scope pull-request-reach-guard "a path filter on the push trigger, which this allows"; \
	if ready scheduled-group-guard; then \
		f=.github/workflows/vuln-nightly.yml; save $$f; \
		mutate $$f '/^  schedule:$$/,/^    - cron:/d'; \
		red scheduled-group-guard "the scheduled run is gone, not the gate" \
			"invoked by 2 file(s), none of them scheduled" \
			"vuln-nightly.yml declares workflow_dispatch"; \
		restore $$f; green scheduled-group-guard; \
	fi; \
	verdict scheduled-group-guard "the nightly keeping its job and losing its schedule"; \
	if ready scheduled-group-guard; then \
		f=.github/workflows/vuln-nightly.yml; save $$f; \
		rm -f $$f; \
		red scheduled-group-guard "the scheduled run is gone, not the gate" \
			"invoked by 1 file(s), none of them scheduled"; \
		restore $$f; green scheduled-group-guard; \
	fi; \
	verdict scheduled-group-guard "the whole nightly file deleted, which parity does not see"; \
	if ready scheduled-group-guard; then \
		f=.scheduled-groups; save $$f; \
		printf 'docs\tplanted by the selftest\n' >> $$f; \
		red scheduled-group-guard "the gate does not depend on it" "Nothing lost a clock here"; \
		restore $$f; green scheduled-group-guard; \
	fi; \
	verdict scheduled-group-guard "a declaration naming a target the gate does not depend on"; \
	if ready group-contract-guard; then \
	f=deploy/systemd/peart.service; save $$f; \
	mutate $$f '/^SupplementaryGroups=peart-portal$$/d'; \
	red group-contract-guard "no longer declares SupplementaryGroups=peart-portal"; restore $$f; \
	green group-contract-guard; \
	fi; \
	verdict group-contract-guard "the internal surface drops the database group"; \
	if ready group-contract-guard; then \
	f=render/Dockerfile; save $$f; \
	mutate $$f 's/\(--uid [0-9][0-9]*\) --gid [0-9][0-9]*/\1 --gid 65533/'; \
	red group-contract-guard "creates peart-work with gid"; restore $$f; green group-contract-guard; \
	fi; \
	verdict group-contract-guard "one of the four gid declarations moves alone"; \
	if ready lint; then \
	f=internal/store/zz_guards_selftest_errcheck.go; \
	printf 'package store\n\nimport "os"\n\n// ZzSelftestErrcheck drops the error os.Remove returns.\nfunc ZzSelftestErrcheck() {\n\tos.Remove("/tmp/zz-guards-selftest-does-not-exist")\n}\n' > $$f; \
	red lint "(errcheck)"; rm -f $$f; green lint; \
	fi; \
	verdict lint "an error return nobody checks"; \
	if ready lint; then \
	f=internal/store/zz_guards_selftest_govet.go; \
	printf 'package store\n\nimport "fmt"\n\n// ZzSelftestGovet formats a string with a numeric verb.\nfunc ZzSelftestGovet() string {\n\treturn fmt.Sprintf("%%d", "not a number")\n}\n' > $$f; \
	red lint "(govet)"; rm -f $$f; green lint; \
	fi; \
	verdict lint "a printf verb that does not match its argument"; \
	if ready lint; then \
	f=internal/store/zz_guards_selftest_ineffassign.go; \
	printf 'package store\n\n// ZzSelftestIneffassign overwrites a value before it is ever read.\nfunc ZzSelftestIneffassign() int {\n\tx := 1\n\tx = 2\n\treturn x\n}\n' > $$f; \
	red lint "(ineffassign)"; rm -f $$f; green lint; \
	fi; \
	verdict lint "an assignment overwritten before it is read"; \
	if ready lint; then \
	f=internal/store/zz_guards_selftest_staticcheck.go; \
	printf 'package store\n\n// ZzSelftestStaticcheck compares a bool to a bool constant.\nfunc ZzSelftestStaticcheck(b bool) bool {\n\tif b == true {\n\t\treturn false\n\t}\n\treturn true\n}\n' > $$f; \
	red lint "S1002"; rm -f $$f; green lint; \
	fi; \
	verdict lint "a comparison to a bool constant (S1002)"; \
	if ready lint; then \
	f=internal/store/zz_guards_selftest_unused.go; \
	printf 'package store\n\n// zzSelftestUnused is unexported and called by nothing.\nfunc zzSelftestUnused() int {\n\treturn 1\n}\n' > $$f; \
	red lint "(unused)"; rm -f $$f; green lint; \
	fi; \
	verdict lint "an unexported function nothing calls"; \
	if ready lint; then \
	f=internal/store/zz_guards_selftest_gosec.go; \
	printf 'package store\n\nimport (\n\t"crypto/md5"\n\t"hash"\n)\n\n// ZzSelftestGosec builds an MD5 hash.\nfunc ZzSelftestGosec() hash.Hash {\n\treturn md5.New()\n}\n' > $$f; \
	red lint "G401"; rm -f $$f; green lint; \
	fi; \
	verdict lint "a weak cryptographic primitive (G401)"; \
	if ready guard-list-guard; then \
	f=Makefile; save $$f; \
	mutate $$f 's|problem-vocabulary-guard doc-comment-guard guard-list-guard|problem-vocabulary-guard doc-comment-guard guard-list-guard zz-selftest-guard|'; \
	red guard-list-guard "the CLAUDE.md section does not name"; restore $$f; green guard-list-guard; \
	fi; \
	verdict guard-list-guard "a guard enters the gate and no paragraph with it"; \
	if ready guard-list-guard; then \
	f=CLAUDE.md; save $$f; \
	mutate $$f 's|^- `binary-guard`:|- `zz-selftest-guard`: a guard nobody runs.\n- `binary-guard`:|'; \
	red guard-list-guard "is no target of check-go"; restore $$f; green guard-list-guard; \
	fi; \
	verdict guard-list-guard "a paragraph outlives the guard it describes"; \
	if ready doc-comment-guard; then \
	f=internal/store/rendition.go; save $$f; \
	mutate $$f '/^var ErrRenditionFileMissing/{h;d;}; /^func (s \*Store) GetEvidenceRenditionContent($$/{x;G;}'; \
	red doc-comment-guard "opens with"; restore $$f; green doc-comment-guard; \
	fi; \
	verdict doc-comment-guard "a declaration slides between a function and its comment"; \
	if ready doc-comment-guard; then \
	f=internal/store/zz_guards_selftest_doccomment_test.go; \
	printf 'package store\n\n// NotTheName is the wrong opening word, in a file this guard does not read.\nfunc ZzSelftestDocCommentInTest() int {\n\treturn 1\n}\n' > $$f; \
	steady doc-comment-guard; rm -f $$f; green doc-comment-guard; \
	fi; \
	verdict_scope doc-comment-guard "the same violation inside a test file"; \
	if ready doc-comment-guard; then \
	f=internal/store/zz_guards_selftest_directive.go; \
	printf 'package store\n\n// NotTheName explains something else entirely.\n//go:generate echo nothing\nvar ZzSelftestDirective = 1\n' > $$f; \
	steady doc-comment-guard; rm -f $$f; green doc-comment-guard; \
	fi; \
	verdict_scope doc-comment-guard "a //go: directive between the comment and the declaration"; \
	if ready emdash-guard; then \
	f=internal/report/zz_guards_selftest_emdash.go; \
	printf 'package report\n\n// ZzSelftestEmdash carries an em dash \xe2\x80\x94 in Go, which this guard does not read.\nfunc ZzSelftestEmdash() int {\n\treturn 1\n}\n' > $$f; \
	steady emdash-guard; rm -f $$f; green emdash-guard; \
	fi; \
	verdict_scope emdash-guard "an em dash in Go, outside the prose it guards"; \
	if ready problem-vocabulary-guard; then \
	f=internal/httpapi/problem.go; save $$f; \
	mutate $$f 's|problemTypeInternal          = "urn:peart:problem:internal"|problemTypeInternal          = "urn:peart:problem:internal"\\n\\tproblemTypeInvented          = "urn:peart:problem:invented"|'; \
	red problem-vocabulary-guard "answers a term its spec does not declare"; restore $$f; green problem-vocabulary-guard; \
	fi; \
	verdict problem-vocabulary-guard "the internal API gains a term nobody declared"; \
	if ready problem-vocabulary-guard; then \
	f=api/openapi.yaml; save $$f; \
	mutate $$f 's|^            - urn:peart:problem:conflict$$|            - urn:peart:problem:conflict\\n            - urn:peart:problem:imaginary|'; \
	red problem-vocabulary-guard "declares a term no code answers"; restore $$f; green problem-vocabulary-guard; \
	fi; \
	verdict problem-vocabulary-guard "the internal spec declares a term that does not exist"; \
	if ready problem-vocabulary-guard; then \
	f=internal/portal/problem.go; save $$f; \
	mutate $$f 's|problemTypeBadRequest      = "urn:peart:problem:bad-request"|problemTypeBadRequest      = "urn:peart:problem:bad-petition"|'; \
	red problem-vocabulary-guard "answers a term its spec does not declare"; restore $$f; green problem-vocabulary-guard; \
	fi; \
	verdict problem-vocabulary-guard "the portal renames a term under its own spec"; \
	if ready problem-vocabulary-guard; then \
	f=api/openapi-portal.yaml; save $$f; \
	mutate $$f '/^            - urn:peart:problem:forbidden$$/d'; \
	red problem-vocabulary-guard "answers a term its spec does not declare"; restore $$f; green problem-vocabulary-guard; \
	fi; \
	verdict problem-vocabulary-guard "the portal spec loses a term the portal answers"; \
	if ready severity-rank-guard; then \
	f=web/portal/js/components/engagement-detail.js; save $$f; \
	mutate $$f 's/critical: 0, high: 1, medium: 2, low: 3, info: 4/critical: 4, high: 3, medium: 2, low: 1, info: 0/'; \
	red severity-rank-guard "ranks the severities in the order"; restore $$f; green severity-rank-guard; \
	fi; \
	verdict severity-rank-guard "the portal's gravity table turned upside down"; \
	if ready severity-rank-guard; then \
	f=web/portal/js/components/engagement-detail.js; save $$f; \
	mutate $$f 's/critical: 0, high: 1, medium: 2, low: 3, info: 4/critical: 0, high: 10, medium: 20, low: 30, info: 40/'; \
	red severity-rank-guard "severity the table does not know"; restore $$f; green severity-rank-guard; \
	fi; \
	verdict severity-rank-guard "ranks in the right order but not contiguous"; \
	if ready severity-rank-guard; then \
	f=api/openapi-portal.yaml; save $$f; \
	mutate $$f 's/enum: \[critical, high, medium, low, info\]/enum: [critical, high, info, low, medium]/'; \
	red severity-rank-guard "declares them critical, high, info, low, medium"; restore $$f; green severity-rank-guard; \
	fi; \
	verdict severity-rank-guard "the contract enum alphabetised, component untouched"; \
	if ready emdash-guard; then \
	f=handbook/installation/index.pt.md; save $$f; \
	printf 'Uma frase de teste — com travessao.\n' >> $$f; \
	red emdash-guard "an em-dash in the handbook's Portuguese prose"; restore $$f; green emdash-guard; \
	fi; \
	verdict emdash-guard "an em-dash in a Portuguese page"; \
	if ready emdash-guard; then \
	f=docs/prd.md; save $$f; \
	printf 'Uma frase nova — com travessao.\n' >> $$f; \
	red emdash-guard "not grandfathered in .emdash-allow"; restore $$f; green emdash-guard; \
	fi; \
	verdict emdash-guard "an em-dash in docs/ beyond its baseline"; \
	if ready emdash-guard; then \
	f=$(EMDASH_ALLOW); save $$f; \
	printf 'docs/prd.md\tuma linha que nao existe em lugar nenhum — assinatura morta\n' >> $$f; \
	red emdash-guard "no longer covers any line"; restore $$f; green emdash-guard; \
	fi; \
	verdict emdash-guard "a baseline signature covering no line"; \
	if ready portal-guard; then \
	f=api/openapi-portal.yaml; save $$f; \
	printf '  /zz-guards-selftest:\n    put:\n      summary: selftest\n' >> $$f; \
	red portal-guard "not in api/portal-write-allowlist.txt"; restore $$f; green portal-guard; \
	fi; \
	verdict portal-guard "a write the reviewed allowlist does not carry"; \
	if ready portal-guard; then \
	f=api/openapi-portal.yaml; save $$f; \
	printf '  /zz-guards-selftest:\n    post:\n      summary: selftest\n' >> $$f; \
	red portal-guard "not in api/portal-write-allowlist.txt"; restore $$f; green portal-guard; \
	fi; \
	verdict portal-guard "a POST the reviewed allowlist does not carry"; \
	if ready portal-guard; then \
	f=api/portal-write-allowlist.txt; save $$f; \
	mutate $$f '/fix-declaration/d'; \
	red portal-guard "not in api/portal-write-allowlist.txt"; restore $$f; green portal-guard; \
	fi; \
	verdict portal-guard "the allowlist losing a route the contract still declares"; \
	if ready portal-guard; then \
	f=api/portal-write-allowlist.txt; save $$f; \
	: > $$f; \
	red portal-guard "is empty"; restore $$f; green portal-guard; \
	fi; \
	verdict portal-guard "the allowlist emptied, which used to pass everything"; \
	if ready undeclared-guard; then \
	f=web/js/zz_guards_selftest_undeclared.js; \
	printf '// @ts-check\n// SPDX-License-Identifier: AGPL-3.0-only\nexport const zz = ThisNameExistsNowhere;\n' > $$f; \
	red undeclared-guard "ThisNameExistsNowhere"; rm -f $$f; green undeclared-guard; \
	fi; \
	verdict undeclared-guard "a name referenced and declared nowhere"; \
	if ready undeclared-guard; then \
	f=web/js-environment.txt; save $$f; \
	: > $$f; \
	red undeclared-guard "is empty"; restore $$f; green undeclared-guard; \
	fi; \
	verdict undeclared-guard "the environment file emptied"; \
	if ready binary-guard; then \
	f=zz-guards-selftest-binary; \
	printf '\177ELF\002\001\001' > $$f; \
	git add -f -- $$f; \
	red binary-guard "compiled executable"; \
	git rm -q --cached -- $$f; rm -f $$f; green binary-guard; \
	fi; \
	verdict binary-guard "a compiled executable tracked in git"; \
	if ready secrets; then \
	f=internal/report/zz_guards_selftest_secret.go; \
	printf 'package report\n\nconst zzGuardsSelftestApiKey = "%s"\n' \
		"$$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')" > $$f; \
	red secrets "zz_guards_selftest_secret"; \
	rm -f $$f; green secrets; \
	fi; \
	verdict secrets "a credential sitting in the working tree"; \
	if ready vendor-guard; then \
	f=web/vendor/zz-guards-selftest.js; \
	printf 'export const zz = 1;\n' > $$f; \
	red vendor-guard "not covered by web/vendor/SHA256SUMS"; rm -f $$f; green vendor-guard; \
	fi; \
	verdict vendor-guard "a vendored file no checksum covers"; \
	if ready browser-run-guard; then \
	f=internal/webtest/app_test.go; save $$f; \
	mutate $$f 's|browserrun\.Run(|chromedp.Run(|'; \
	red browser-run-guard "bare chromedp.Run in a browser-suite test"; restore $$f; green browser-run-guard; \
	fi; \
	verdict browser-run-guard "a wrapped run unwrapped back to the bare call"; \
	if ready job-ceiling-guard; then \
	f=.github/workflows/ci.yml; save $$f; \
	mutate $$f '/timeout-minutes: 70/d'; \
	red job-ceiling-guard "declare no timeout-minutes"; restore $$f; green job-ceiling-guard; \
	fi; \
	verdict job-ceiling-guard "a job losing the ceiling that bounds it"; \
	if ready action-pin-guard; then \
	f=.github/workflows/docs.yml; save $$f; \
	mutate $$f 's|uses: actions/setup-python@[0-9a-f]* # v[0-9.]*|uses: actions/setup-python@v7|'; \
	red action-pin-guard "other than a full commit"; restore $$f; green action-pin-guard; \
	fi; \
	verdict action-pin-guard "an action reference back on a tag its owner can reaim"; \
	if ready checkout-credential-guard; then \
	f=.github/workflows/docs.yml; save $$f; \
	mutate $$f '/persist-credentials: false/d'; \
	red checkout-credential-guard "does not declare persist-credentials: false"; restore $$f; \
	green checkout-credential-guard; \
	fi; \
	verdict checkout-credential-guard "a checkout step with no persist-credentials line at all"; \
	if ready checkout-credential-guard; then \
	f=.github/workflows/docs.yml; save $$f; \
	mutate $$f 's|persist-credentials: false|persist-credentials: true|'; \
	red checkout-credential-guard "something other than false"; restore $$f; \
	green checkout-credential-guard; \
	fi; \
	verdict checkout-credential-guard "a checkout step declaring persist-credentials: true"; \
	if ready python-series-guard; then \
	f=.github/workflows/docs.yml; save $$f; \
	mutate $$f "s|python-version: '3.12'|python-version: '3.11'|"; \
	red python-series-guard "declares a python series other than"; restore $$f; green python-series-guard; \
	fi; \
	verdict python-series-guard "a workflow drifting off the interpreter production runs"; \
	if ready route-assembly-guard; then \
	f=internal/httpapi/route_assembly.go; save $$f; \
	mutate $$f '/RegisterHealthRoute(r)/d'; \
	red route-assembly-guard "absent from"; restore $$f; green route-assembly-guard; \
	fi; \
	verdict route-assembly-guard "a route family missing from the single assembly"; \
	if ready route-authorization-guard; then \
	f=api/route-authorization-baseline.txt; save $$f; \
	mutate $$f 's|role:admin|authenticated|'; \
	red route-authorization-guard "and the baseline says"; restore $$f; green route-authorization-guard; \
	fi; \
	verdict route-authorization-guard "an authorization weakened in the reviewed baseline"; \
	if ready store-mode-guard; then \
	f=internal/store/account.go; save $$f; \
	mutate $$f 's|privateFileMode|0o600|'; \
	red store-mode-guard "spell the mode instead of naming it"; restore $$f; green store-mode-guard; \
	fi; \
	verdict store-mode-guard "a file write spelling its mode as an octal literal"; \
	if ready site-address-guard; then \
	f=mkdocs.yml; save $$f; \
	mutate $$f 's|^site_url: https://|site_url: https://handbook.|'; \
	red site-address-guard "different addresses are declared"; restore $$f; green site-address-guard; \
	fi; \
	verdict site-address-guard "one declarant moved to another address alone"; \
	if ready site-address-guard; then \
	f=README.md; save $$f; \
	mutate $$f '/installation/s|](https://peart|](https://handbook.peart|'; \
	red site-address-guard "an address nobody declared"; restore $$f; green site-address-guard; \
	fi; \
	verdict site-address-guard "a link in prose left behind by a move"; \
	if ready subcommand-reach-guard; then \
	f=cmd/peart/main.go; save $$f; \
	mutate $$f 's|^var commands = \[\]command{|var commands = []command{\n\t{"zz-orphan-check", "Planted by guards-selftest", kindChecking, cmdConfig},|'; \
	red subcommand-reach-guard "run nowhere"; restore $$f; green subcommand-reach-guard; \
	fi; \
	verdict subcommand-reach-guard "a checking subcommand no gate target invokes"; \
	if ready cli-escape-guard; then \
	f=cmd/peart/user.go; save $$f; \
	mutate $$f 's|writeln(os.Stderr, userUsage)|fmt.Fprintln(os.Stderr, userUsage)|'; \
	red cli-escape-guard "prints without passing through"; restore $$f; green cli-escape-guard; \
	fi; \
	verdict cli-escape-guard "a CLI write going straight to fmt again"; \
	echo; \
	dirty=$$(git status --porcelain); \
	if [ -n "$$dirty" ]; then \
		fails=$$((fails+1)); \
		echo "guards-selftest: the tree did not come back clean:"; \
		printf '%s\n' "$$dirty"; \
	else \
		echo "guards-selftest: the tree came back clean."; \
	fi; \
	echo "guards-selftest: $$cases cases -- $$ran ran, $$skipped skipped, $$fails did not behave."; \
	rc=0; \
	if [ "$$fails" -ne 0 ]; then \
		echo "A guard that cannot fail is not a guard."; \
		rc=1; \
	fi; \
	if [ "$$ran" -eq 0 ]; then \
		echo "Nothing was proved here: every case was skipped. A run that proves nothing is not a pass."; \
		rc=1; \
	fi; \
	if [ "$$skipped" -ne 0 ]; then \
		if [ -n "$$require" ]; then \
			echo "SELFTEST_REQUIRE_ALL is set, so a case that did not run is a failure here:"; \
			echo "$$skipped case(s) did not run, and the guard behind each was not proved."; \
			printf '%s\n' "$$unproved"; \
			echo "Read this apart from any BROKEN line above, because the two are different findings."; \
			echo "BROKEN says a guard stopped refusing the defect it exists to catch, which is a defect"; \
			echo "in this tree. A case that did not run says nothing whatever about its guard: what"; \
			echo "refused is the preflight, and its own reason is printed beside each case. On a runner"; \
			echo "that is the environment having changed. Install what the reason names, or decide the"; \
			echo "case does not belong in the gate."; \
			rc=1; \
		else \
			echo "A case skipped forever is a case nobody proves: run this where the missing tools are."; \
		fi; \
	fi; \
	exit $$rc

.PHONY: vendor-guard-baseline
vendor-guard-baseline: ## Regenerate web/vendor/SHA256SUMS from the current tree (after a vendor version bump)
	find web/vendor web/portal/vendor -type f ! -name MANIFEST.md ! -name SHA256SUMS | sort | xargs sha256sum > web/vendor/SHA256SUMS

.PHONY: i18n-check
i18n-check: ## Report missing translation keys; blocks the merge for any locale listed in locales/COMPLETE
	$(GO) run ./cmd/peart i18n-check -locales locales

.PHONY: severity-rank-guard
severity-rank-guard: ## The portal's client-side gravity table covers exactly the contract's severities
	@$(GO) run ./cmd/peart severity-rank-check

.PHONY: subcommand-reach-guard
# The third link of the chain guard-list-guard and ci-parity-guard are the other two, and a program
# rather than a recipe because the question is reach and not existence: it needs the Makefile as a
# graph, walked transitively from `check`, plus the command table read by parsing Go. The graph walk
# is ci-parity-check's own machinery, reused rather than written a second time -- a second walker
# would drift from the first and nothing would compare them.
subcommand-reach-guard: ## Every checking subcommand of the binary is invoked by a target the gate reaches
	@$(GO) run ./cmd/peart subcommand-reach-check

.PHONY: guard-list-guard
guard-list-guard: ## Every -guard target check-go runs is named in CLAUDE.md's own guards section, and the reverse
	@sed -n '/^check-go:/p' Makefile | tr ' ' '\n' | grep -E -- '-guard$$' | sort -u > /tmp/gl-make.$$$$; \
	awk '/^# Guardas do portão/{f=1;next} f&&/^# /{exit} f' CLAUDE.md \
		| grep -oE -- '`[a-z-]+-guard`' | tr -d '`' | sort -u > /tmp/gl-doc.$$$$; \
	undocumented=$$(comm -23 /tmp/gl-make.$$$$ /tmp/gl-doc.$$$$); \
	phantom=$$(comm -13 /tmp/gl-make.$$$$ /tmp/gl-doc.$$$$); \
	rm -f /tmp/gl-make.$$$$ /tmp/gl-doc.$$$$; \
	fail=0; \
	if [ -n "$$undocumented" ]; then \
		echo "guard-list-guard: check-go runs a guard the CLAUDE.md section does not name:"; \
		echo "$$undocumented" | sed 's/^/  /'; \
		echo "  the document is the list that fell behind. Add a line under \"Guardas do portão\""; \
		echo "  saying what the guard refuses, read off its own target, not a generic sentence."; \
		fail=1; \
	fi; \
	if [ -n "$$phantom" ]; then \
		echo "guard-list-guard: the CLAUDE.md section names a guard that is no target of check-go:"; \
		echo "$$phantom" | sed 's/^/  /'; \
		echo "  the Makefile is the list that fell behind, or the name is stale. A section that"; \
		echo "  promises a guard nobody runs misleads a reader exactly as much as the reverse."; \
		fail=1; \
	fi; \
	[ $$fail -eq 0 ] || exit 1

.PHONY: doc-comment-guard
doc-comment-guard: ## A doc comment on an exported declaration opens with that declaration's own name (non-test Go)
	@find . -name '*.go' -not -name '*_test.go' -not -path './.git/*' -print0 \
		| xargs -0 -n1 awk -f scripts/doc-comment-guard.awk > /tmp/doc-comment-guard.$$$$ 2>&1; \
	if [ -s /tmp/doc-comment-guard.$$$$ ]; then \
		echo "doc-comment-guard: a doc comment names something other than what it sits on:"; \
		sed 's/^/  /' /tmp/doc-comment-guard.$$$$; \
		echo "  The problem is the correspondence, not the wording: the block above a declaration is"; \
		echo "  read as that declaration's documentation, so one describing its neighbour leaves this"; \
		echo "  one undocumented and says wrong things about it. Usually the fix is to move a"; \
		echo "  declaration that was inserted between a comment and the function it belonged to, not"; \
		echo "  to rewrite the sentence."; \
		rm -f /tmp/doc-comment-guard.$$$$; \
		exit 1; \
	fi; \
	rm -f /tmp/doc-comment-guard.$$$$

.PHONY: problem-vocabulary-guard
problem-vocabulary-guard: ## Each API's spec enumerates exactly the problem terms its own Go constants declare
	@fail=0; \
	for pair in "internal/httpapi/problem.go api/openapi.yaml internal" "internal/portal/problem.go api/openapi-portal.yaml portal"; do \
		set -- $$pair; code=$$1; spec=$$2; surface=$$3; \
		grep -o 'urn:peart:problem:[a-z-]*' $$code | sort -u > /tmp/pv-code.$$$$; \
		grep -o 'urn:peart:problem:[a-z-]*' $$spec | sort -u > /tmp/pv-spec.$$$$; \
		undeclared=$$(comm -23 /tmp/pv-code.$$$$ /tmp/pv-spec.$$$$); \
		unanswered=$$(comm -13 /tmp/pv-code.$$$$ /tmp/pv-spec.$$$$); \
		rm -f /tmp/pv-code.$$$$ /tmp/pv-spec.$$$$; \
		if [ -n "$$undeclared" ]; then \
			echo "problem-vocabulary-guard: the $$surface API answers a term its spec does not declare:"; \
			echo "$$undeclared" | sed 's/^/  /'; \
			echo "  add it to the Problem.type enum in $$spec. The vocabulary is contract, so a term"; \
			echo "  costs two edits: the constant in $$code and the enum entry."; \
			fail=1; \
		fi; \
		if [ -n "$$unanswered" ]; then \
			echo "problem-vocabulary-guard: the $$surface spec declares a term no code answers:"; \
			echo "$$unanswered" | sed 's/^/  /'; \
			echo "  remove it from $$spec, or add the constant to $$code if the term is meant to exist."; \
			echo "  A term declared and never answered misleads a client exactly as much as the reverse."; \
			fail=1; \
		fi; \
	done; \
	[ $$fail -eq 0 ] || exit 1

.PHONY: binary-guard
binary-guard: ## No tracked file is a compiled executable (ELF, Mach-O or PE), whatever its size or name
	@git ls-files -z | $(GO) run ./cmd/peart tracked-binary-check -0

.PHONY: undeclared-guard
undeclared-guard: ## Refuse a JS name referenced and declared nowhere. Not a type checker, and an imported name the source module does not export passes.
	@$(GO) run ./cmd/peart undeclared-check

.PHONY: sign-off-guard
# The DCO is regulation here, not style: the tree is AGPL-3.0-only and docs/prd.md records sign-off
# as part of the licence arrangement, so a commit without the trailer is a defect in the record of
# provenance. CONTRIBUTING.md states the rule and CLAUDE.md's pre-PR checklist repeats it, and the
# only thing enforcing it was the ci.yml job `DCO sign-off`, held behind
# `if: github.event_name == 'pull_request'`. This tree pushes straight to main, so that job had
# never run once, and five commits reached origin/main unsigned before anybody looked (task
# THE-SIGN-OFF-IS-CHECKED-WHERE-IT-IS-WRITTEN). A check that lives on an event the workflow does not
# produce is a check that is off. This target is the half that runs where the work happens, in the
# window where the repair is one `git commit --amend -s`.
#
# Two properties of the window decide the shape, and each one rules out the obvious implementation:
#
# A merge commit is skipped, by --no-merges and not by a list of exempt hashes. A merge carries no
# declaration of authorship from anyone: what it contains came from two parents, each signed by
# whoever wrote it, and there is no author of the merge to certify anything. Six of them sit in this
# history, all from September, and a guard that swept the whole tree would refuse them for ever --
# along with four single-parent commits from August and September that predate the rule. Rewriting
# history pushed two months ago is not on the table, which is the other reason the window is the
# window and not the tree.
#
# A window that does not resolve is a red, never a pass. In a fresh clone, or with the remote ref
# pruned, `origin/main` names nothing; a target that then measured an empty range would announce
# that every commit is signed about a set it never built. That is the exact failure this month was
# spent on, in the CI parity guard and in merge-screen's three exit statuses: "I measured and it is
# clean" and "I could not measure" are opposite facts, and only one of them is green. The base of the
# window is WINDOW_BASE, whose own comment says why the CI states it rather than deducing it, and
# that refusal now covers the bases an event hands over as well: a force-push and a branch's first
# push both name something this clone cannot resolve, and both are reds for the reason above.
# Written once, and not merely written (task THE-TRAILER-IS-WRITTEN-ONCE). Five of the fifteen
# commits before this one carry the same Signed-off-by line twice, measured by counting trailers per
# commit: b8202d3, 2befaf6, 135157a, a37bcf2 and ca62029. Nothing was broken by it -- the DCO asks for
# at least one -- and that is exactly why nobody saw it: the duplication is born when the commit is
# created, not by a rebase, so it reproduces itself for as long as the habit lasts. A line written
# twice certifies once; what the second one adds is a reader of the history wondering whether there
# were two acts.
#
# Two DIFFERENT trailers are the case this must not break, and the distinction is the whole design: a
# commit written by two people carries one certification per author, which is the practice the DCO is
# for. So what is counted is repetition of the same line, after collapsing surrounding space and
# ignoring case, and what is counted is exactly the line shape the presence check already recognises
# -- the guard refuses what it reads, never a different set.
#
# This half is proven by the cases in internal/makefile, and not by guards-selftest, because the
# defect cannot be planted here: that harness mutates a versioned file and runs the target against
# this tree, and this guard reads git history. Planting a doubled trailer in the working repository
# means rewriting its history. A variable that moves the window does exist now, WINDOW_BASE above,
# because the CI has to state the window the event brought rather than deduce it from a ref the push
# already moved; what it does not do is make this plantable here, since a commit message is not a
# versioned file for that harness to mutate. The Go cases build a repository of their own and run
# this very target against it, which is the same thing check-log's scratch cases do.
sign-off-guard: ## Every non-merge commit in WINDOW_BASE..HEAD carries Signed-off-by, once; refuses to guess when the window does not resolve
	@name='$(WINDOW_BASE)'; window="$${name#refs/remotes/}"; \
	if ! base=$$(git rev-parse --verify --quiet "$$name^{commit}"); then \
		echo "sign-off-guard: the window could not be determined, so nothing was measured."; \
		echo "  '$$name' does not resolve to a commit, and $$window..HEAD is the"; \
		echo "  range this guard checks. An unresolved boundary makes that range empty, and an empty"; \
		echo "  range would report every commit signed without having read one, so this is a red."; \
		echo "  With the default base, fix it with 'git fetch origin main'. With a base given through"; \
		echo "  WINDOW_BASE, the name above is what does not exist here, and the fix is to look at why:"; \
		echo "  after a force-push the event's own 'before' names a commit the remote no longer has."; \
		exit 1; \
	fi; \
	total=$$(git rev-list --count --no-merges "$$base..HEAD"); \
	merges=$$(git rev-list --count --merges "$$base..HEAD"); \
	trailers() { git show -s --format=%B "$$1" | grep -iE '^Signed-off-by: .+ <.+@.+>' \
		| sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$$//' -e 's/[[:space:]][[:space:]]*/ /g' \
		| tr 'A-Z' 'a-z'; }; \
	missing=$$(git rev-list --no-merges "$$base..HEAD" | while read -r sha; do \
		git show -s --format=%B "$$sha" | grep -qiE '^Signed-off-by: .+ <.+@.+>' \
			|| git show -s --format='%h %s' "$$sha"; \
	done); \
	repeated=$$(git rev-list --no-merges "$$base..HEAD" | while read -r sha; do \
		again=$$(trailers "$$sha" | sort | uniq -d); \
		[ -z "$$again" ] && continue; \
		git show -s --format='%h %s' "$$sha"; \
		printf '%s\n' "$$again" | sed 's/^/    written twice: /'; \
	done); \
	refused=; \
	if [ -n "$$missing" ]; then \
		echo "sign-off-guard: commit(s) in $$window..HEAD with no Signed-off-by trailer:"; \
		printf '%s\n' "$$missing" | sed 's/^/  /'; \
		echo "  Use 'git commit -s', or 'git commit --amend -s' for the tip. See CONTRIBUTING.md."; \
		echo "  The trailer is the Developer Certificate of Origin: it is the record that whoever"; \
		echo "  wrote the commit had the right to contribute it under AGPL-3.0-only."; \
		refused=yes; \
	fi; \
	if [ -n "$$repeated" ]; then \
		echo "sign-off-guard: commit(s) in $$window..HEAD carrying the same Signed-off-by twice:"; \
		printf '%s\n' "$$repeated" | sed 's/^/  /'; \
		echo "  Delete the repeated line with 'git commit --amend' and run this again. One line"; \
		echo "  certifies once however many times it is written, so the second only leaves whoever"; \
		echo "  reads the history asking whether there were two acts."; \
		echo "  Two DIFFERENT Signed-off-by lines pass, and are meant to: a commit written by two"; \
		echo "  people carries each author's own certification. What is refused is the same line again."; \
		echo "  The lines are compared with surrounding space collapsed and case ignored, which is how"; \
		echo "  this guard already reads the trailer when it asks whether one is there at all."; \
		refused=yes; \
	fi; \
	if [ -n "$$refused" ]; then exit 1; fi; \
	echo "sign-off-guard: $$total commit(s) in $$window..HEAD, every one carrying Signed-off-by;" \
		"$$merges merge(s) skipped, which certify nothing of their own"

# -noserial and -notimestamp, task THE-SBOM-DESCRIBES-THE-COMMIT-AND-NOT-THE-MOMENT: an SBOM
# describes a commit and not an instant, and without these two flags the generator writes a fresh
# uuid and a wall clock into every run's document. Two runs of the same commit then differ in exactly
# those two lines, which is what made the release job's own re-run refuse both sbom.json and
# checksums.txt: the manifest is computed over dist/*, so a different SBOM forces a different
# manifest, and one cause produced both refusals. A generator too old to know either flag fails here
# on the unknown flag, rather than quietly writing the field back.
.PHONY: sbom
sbom: ## Generate the SBOM published with each release
	cyclonedx-gomod mod -json -noserial -notimestamp -output sbom.json
	# cyclonedx-gomod only scans go.mod; web/vendor/ is vendored JavaScript it has no visibility
	# into, so this second step folds it in as CycloneDX components too (web/vendor/MANIFEST.md).
	$(GO) run ./cmd/peart sbom-merge-frontend -sbom sbom.json

# ----------------------------------------------------------------- run

.PHONY: migrate
migrate: ## Apply migrations to the database db_path in ./config.yaml names. Needs ./config.yaml (cp config.example.yaml config.yaml).
	$(GO) run ./cmd/peart migrate --config $(CONFIG)

.PHONY: seed
seed: ## Populate a complete fictional engagement for evaluation and screenshots, into the same database `make run` serves.
	$(GO) run ./cmd/peart seed --config $(CONFIG)

.PHONY: run
run: ## Start the internal surface. Needs ./config.yaml (cp config.example.yaml config.yaml and edit it).
	$(GO) run ./cmd/peart serve --config $(CONFIG)

.PHONY: run-portal
run-portal: ## Start the client portal. Needs the same ./config.yaml as `make run`.
	$(GO) run ./cmd/peart-portal serve --config $(CONFIG)

# ----------------------------------------------------------------- ops

.PHONY: backup
backup: ## Consistent encrypted backup of the database, evidence and renditions ./config.yaml names. Never copies the live database file.
	$(GO) run ./cmd/peart backup --config $(CONFIG) --out ./backups

.PHONY: backup-roundtrip
backup-roundtrip: ## Backup then restore into a temporary directory. Untested backup is no backup.
	$(GO) run ./cmd/peart backup-roundtrip --config $(CONFIG)

.PHONY: fsck
fsck: ## Report missing evidence files, hash mismatches and derived state divergence
	$(GO) run ./cmd/peart fsck --config $(CONFIG)
