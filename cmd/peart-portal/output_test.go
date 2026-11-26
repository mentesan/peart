// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"strings"
	"testing"
)

// addrCarryingAnEscape is a Stringer whose String returns a control sequence: the shape the argument
// pass cannot reach, because sanitisedArgs switches on string and error. It is the shape of the one
// value this binary actually prints that way, the net.Addr in `writef(out, "peart-portal: listening
// on %s\n", ln.Addr())`.
type addrCarryingAnEscape struct{ s string }

func (a addrCarryingAnEscape) String() string { return a.s }

// TestWritefNeutralisesAControlTheArgumentPassCannotReach is cmd/peart's test of the same name,
// repeated here rather than shared, for the same reason the helper itself is repeated: these are two
// main packages and neither can import the other. The copy of a mechanism is what drifts, so it gets
// its own copy of the proof. Both are the helper's contract and neither is a path.
func TestWritefNeutralisesAControlTheArgumentPassCannotReach(t *testing.T) {
	var out bytes.Buffer
	writef(&out, "peart-portal: listening on %s\n", addrCarryingAnEscape{"\x1b[2J127.0.0.1:8444"})
	got := out.String()

	if strings.ContainsRune(got, 0x1b) {
		t.Errorf("writef let a raw ESC through from a value the argument pass does not convert, so"+
			" the second pass over the rendered line is gone: %q", got)
	}
	if strings.Contains(got, "[2J") {
		t.Errorf("the ESC went and the CSI body stayed, which is not what content.Terminal does: it"+
			" skips the sequence through its final byte, so %q should carry none of it", got)
	}
	if !strings.Contains(got, "127.0.0.1:8444") {
		t.Errorf("the address itself did not survive: %q. The pass removes control sequences, not text", got)
	}
	if !strings.HasSuffix(got, "\n") {
		t.Errorf("the format string's own newline did not survive: %q. The line pass has to be"+
			" content.Terminal, which leaves newline alone, and not the escaping one, which would"+
			" fold every line this binary prints into one", got)
	}
}
