// SPDX-License-Identifier: AGPL-3.0-only

// Package signingtool proves the two numbers the release signatures depend on and that neither is
// inherited: the cosign version that signs, declared at both installer steps of release.yml, and the
// minimum cosign that verifies, declared in .cosign-verify-minimum and cited by the handbook pages
// that promise it. Neither number can be exercised without a tag and a runner, so this is where the
// agreement between them is measured. It implements nothing itself.
//
// It also proves that every installer step is followed by a step that checks the binary the job
// actually got, and that the version that step expects is the declared one. That is the limit of
// what can be proved here: a declared cosign-release is a request to a third party's action, and
// whether the action honours it is a fact about a runner and not about this repository. So the
// property this package can hold is that the job asks, and asks for the right number; the answer
// itself appears in the job's log on the day of a release (task THE-JOB-PROVES-THE-COSIGN-IT-GOT).
package signingtool
