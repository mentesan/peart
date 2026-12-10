# How a change reaches `main`

`CONTRIBUTING.md` in the repository is the authoritative process, and it says the short version:
whoever has write access pushes, everybody else contributes through a fork and a pull request, the
whole gate runs on that pull request, and review and merge are the maintainer's. This page is the
part that does not fit in a file kept short on purpose.

It describes the rule and not the state of any account. How many people hold write access today, and
which branch protections are switched on, are facts about a GitHub organisation rather than about
this repository, and a page that recorded them would go stale without anyone noticing.

## Two ways in, one gate

`.github/workflows/ci.yml` runs on a push to `main` and on a pull request, both of them. It is the
same workflow and the same jobs either way: nothing is checked on one path and skipped on the other.

The `push` trigger carries `paths-ignore` for commits whose every changed file is documentation or a
licence text. A commit touching any `.go`, `.yaml`, `.sql`, `web/`, `api/` or `Makefile` file still
runs everything, because `paths-ignore` only skips when every changed path matches the list.

The `pull_request` trigger carries no filter at all, and the difference is deliberate. On a push
nobody is waiting on an answer, so skipping a run on a licence commit costs nothing. On a pull
request somebody is: GitHub neither runs nor reports a workflow a filter excludes, so a check that is
required would stay pending for as long as the pull request is open. Every pull request reaches every
job, and `make pull-request-reach-guard` refuses a filter that would change that.

Locally, `make check` is the filter before opening a pull request and not a substitute for the CI.
`CONTRIBUTING.md` names the three jobs it does not cover and what each of them does.

## What a pull request from a fork gets, and what it does not

It gets the entire gate. There is no reduced run for contributors from outside.

It does not get any of the repository's secrets, and that is a property of how the workflows are
written rather than a promise. All four workflows under `.github/workflows/` declare
`permissions: contents: read` at the top, which is the read-only default for everything they do.
Only the release workflow raises that, per job rather than for the file, and each raised permission
carries a comment saying what it is for: writing the release and its assets, pushing the container
image, and the OIDC token that keyless signing needs. None of those jobs is part of what a pull
request runs.

No workflow in this repository uses `pull_request_target`. That is the trigger that would run a fork's
code with the base repository's own token and secrets, and its absence is why a pull request from a
fork can be run at all without reading the diff first.

## Why pushing straight to `main` is not a private door

The honest answer is that it was one, briefly, and the repository records how that was closed.

The sign-off check used to run only on pull requests. The tree pushes straight to `main` and opens
no pull request, so that job had never run a single time, and five commits reached `origin/main` with
no `Signed-off-by` line at all. The comment on the job in `ci.yml` says exactly this, and the job now
names both events, push and pull request, so the path the maintainer takes is checked by the same
thing that checks everybody else's.

Two mechanisms keep it that way rather than good intentions. `make check` is not a list of targets
anyone maintains by hand: it is the concatenation of group targets, and a guard fails the build when a
group the gate depends on is not invoked by any workflow, so deleting a CI job cannot shrink the gate
quietly. And the sign-off check exists a second time as a local target, over the commits between
`origin/main` and `HEAD`, which is the window where the fix still costs a `git commit --amend -s`.

What the maintainer does have is the decision: what gets merged, and when. That is review, not a
shortcut around the checks.

## If required checks are turned on

This section is the one to edit if branch protection with required checks is ever switched on. Until
then it describes a consequence, not a setting.

A required check that never ran is not a passed check: it stays pending, and the merge waits on an
answer that cannot arrive. That is why neither `ci.yml` nor `docs.yml` filters its `pull_request`
trigger by path, and why `make pull-request-reach-guard` refuses such a filter in any workflow.
Turning the protection on therefore needs nothing added here: the checks that exist report on every
pull request, which is what a required check has to do.

It used to need something. Both workflows filtered their pull request trigger, in opposite forms, and
the fix on record was a small always-running job for the protection to require instead of the real
ones. Removing the filters was the cheaper answer, and what it costs is the runners of a
documentation-only pull request. The reasoning is at the foot of `ci.yml`.
