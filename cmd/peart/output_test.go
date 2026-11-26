// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"strings"
	"testing"
)

// addrCarryingAnEscape is a Stringer whose String returns a control sequence, which is the shape
// the argument pass cannot reach: sanitisedArgs switches on string and error, and a Stringer is
// neither, so it arrives at fmt whole. net.Addr, which both serve commands print with %s, is
// exactly this shape.
//
// The type is a stand-in rather than a real address because the subject is the helper's contract and
// not any command's path. The second pass exists for the value no command prints today, so reading
// this test as proof of a path would be reading it wrong: what it proves is that removing the pass
// fails something.
type addrCarryingAnEscape struct{ s string }

func (a addrCarryingAnEscape) String() string { return a.s }

// TestWritefNeutralisesAControlTheArgumentPassCannotReach is the assertion the second pass did not
// have. Until this test, deleting content.Terminal from writef failed nothing: every existing
// assertion about escapes goes through a display name, which is a string, which the argument pass
// handles before the line pass ever sees it.
//
// The two halves pin the two different functions, not just the presence of one. No raw ESC and no
// leftover CSI body is content.Terminal, which skips the whole sequence; the trailing newline
// surviving is what says the line pass is still Terminal and not LogValue, because LogValue would
// turn the format string's own newline into two visible characters and collapse every line of every
// command into one.
func TestWritefNeutralisesAControlTheArgumentPassCannotReach(t *testing.T) {
	var out bytes.Buffer
	writef(&out, "peart: listening on %s\n", addrCarryingAnEscape{"\x1b[2J127.0.0.1:8443"})
	got := out.String()

	if strings.ContainsRune(got, 0x1b) {
		t.Errorf("writef let a raw ESC through from a value the argument pass does not convert, so"+
			" the second pass over the rendered line is gone: %q", got)
	}
	if strings.Contains(got, "[2J") {
		t.Errorf("the ESC went and the CSI body stayed, which is not what content.Terminal does: it"+
			" skips the sequence through its final byte, so %q should carry none of it", got)
	}
	if !strings.Contains(got, "127.0.0.1:8443") {
		t.Errorf("the address itself did not survive: %q. The pass removes control sequences, not text", got)
	}
	if !strings.HasSuffix(got, "\n") {
		t.Errorf("the format string's own newline did not survive: %q. The line pass has to be"+
			" content.Terminal, which leaves newline alone, and not the escaping one, which would"+
			" fold every line this binary prints into one", got)
	}
}
