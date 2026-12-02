// SPDX-License-Identifier: AGPL-3.0-only

// Package signingtool proves the two numbers the release signatures depend on and that neither is
// inherited: the cosign version that signs, declared at both installer steps of release.yml, and the
// minimum cosign that verifies, declared in .cosign-verify-minimum and cited by the handbook pages
// that promise it. Neither number can be exercised without a tag and a runner, so this is where the
// agreement between them is measured. It implements nothing itself.
package signingtool
