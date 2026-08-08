package web

import (
	"bytes"
	"testing"
)

// TestTokensCSSMatchesEmbeddedFile is TokensCSS' own required proof: it returns the exact bytes
// FS carries for tokens.css, not a stale copy -- the property web/portal (task 8.14) depends on to
// serve the one asset this codebase shares between the two front-end surfaces.
func TestTokensCSSMatchesEmbeddedFile(t *testing.T) {
	want, err := FS.ReadFile("tokens.css")
	if err != nil {
		t.Fatalf("read tokens.css from FS: %v", err)
	}
	got := TokensCSS()
	if !bytes.Equal(got, want) {
		t.Errorf("TokensCSS() = %d bytes, want it identical to FS's own tokens.css (%d bytes)", len(got), len(want))
	}
}
