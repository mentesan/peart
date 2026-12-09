// SPDX-License-Identifier: AGPL-3.0-only

// Package sidecargate decides what a proof about the real rendering sidecar does when no renderer
// can be reached: skip it, which is the right answer on a contributor's machine, or fail it, which
// is the only right answer on a runner.
//
// It exists because the skip has a failure mode the gate applauds, and because there are two of
// them rather than one. internal/report's sidecarPython skips when no interpreter can import
// weasyprint, and TestSidecarRendersARealJobThroughTheSharedDirectory, the only end-to-end proof of
// the real path, depends on it. render/test_fetcher.py skips its whole module when the real
// weasyprint is not importable, taking the eleven assertions that defence layer 2 speaks the
// contract WeasyPrint 70.0 requires. In both, the check for "can the renderer run here" is the
// attempt itself, so a machine without it reports success having proved nothing, and the final
// green does not say which happened. Two occurrences of one shape stop being a footnote.
//
// Modelled on internal/browsergate, deliberately and down to the semantics of the variable, because
// the asymmetry between two mechanisms that answer the same question costs more than either
// mechanism's absence. What differs is that there is no probe and no deadline here: importing a
// module either works or raises, in milliseconds, so this package carries the decision and the
// wording and nothing about time.
//
// The requirement is carried by this project's own environment variable and never by a generic CI
// one, so that running this suite inside somebody else's pipeline cannot inherit the strict mode by
// accident, and so that a developer who turns it on is someone who typed this name.
//
// A leaf package importing only the standard library, on the model of internal/browsergate and for
// the reason that package gives: a helper living in internal/report would be reachable only from
// there, and the Python half of this decision is not a Go caller at all. What the two halves share
// is the name of the switch and what it means, and the Python side repeats that name as a literal
// because it cannot import Go. That repetition has no mechanism behind it, exactly as
// PEART_REQUIRE_BROWSER's two literals in .github/workflows/ci.yml have none, and the two are one
// decision to take together rather than a guard to invent for whichever came last.
package sidecargate

import (
	"fmt"
	"os"
	"strings"
)

// RequireEnv is the variable that turns the absence of a real rendering sidecar from a skip into a
// failure. Any non-empty value turns it on, including "0": this is a switch rather than a flag, and
// a caller who wants it off leaves it unset, which is also what every machine that never heard of
// it does.
const RequireEnv = "PEART_REQUIRE_SIDECAR"

// Required reports whether this process was told to insist on a real rendering sidecar.
func Required() bool {
	return os.Getenv(RequireEnv) != ""
}

// Verdict reports what to say when no interpreter among candidates could import weasyprint, and
// whether saying it must fail the test rather than skip it. required is passed in rather than read
// here so that the decision is a pure function of its inputs and can be tested as one.
//
// The skipping message is the one this tree already had, word for word, because a machine without
// the renderer is the case that was already handled correctly and a reworded skip would only make
// two series out of one. The failing one names the candidates, since the reader of that line is
// deciding whether their interpreter was looked for at all, and then names the switch and the way
// back, because "required" alone tells someone whose job just went red nothing they can act on.
func Verdict(candidates []string, required bool) (message string, fatal bool) {
	if !required {
		return "no Python with weasyprint importable: this proves the sidecar's own side of socket " +
			"activation, and there is nothing to run it with", false
	}
	return fmt.Sprintf("no Python with weasyprint importable, tried %s; %s is set, so this run "+
		"requires the real renderer: a proof that skips itself reports success without having "+
		"tested anything, which is the outcome that switch exists to prevent. `make sidecar-proofs` "+
		"builds the environment these need, and pango has to be on the machine for the import to "+
		"succeed at all", strings.Join(candidates, ", "), RequireEnv), true
}
