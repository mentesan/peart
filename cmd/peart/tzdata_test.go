// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestNamedZonesResolve is the behaviour the engagement's timezone depends on: a zone identifier
// validated on write and printed beside the test window has to be loadable by the binary that
// prints it (task THE-WINDOW-SAYS-WHICH-CLOCK-IT-MEANS).
//
// This passes on any machine with a system zoneinfo, which is every developer machine, so it is
// half the proof and says so. The other half is TestBothBinariesCarryTheTimezoneDatabase below: the
// production image is distroless and has no zoneinfo at all, and what answers there is the embedded
// database the blank import registers. No test run on this machine can tell the two sources apart,
// because the system one wins whenever it exists.
func TestNamedZonesResolve(t *testing.T) {
	// Chatham is deliberately not anybody's local zone and has a 45-minute offset, so a test that
	// accidentally measured the machine's own clock would not come out right by luck.
	for _, name := range []string{"America/Sao_Paulo", "Pacific/Chatham", "UTC"} {
		if _, err := time.LoadLocation(name); err != nil {
			t.Errorf("time.LoadLocation(%q) = %v, want it to resolve", name, err)
		}
	}
	if _, err := time.LoadLocation("Mars/Olympus_Mons"); err == nil {
		t.Error("a zone that does not exist resolved, so the check above would pass for anything")
	}
}

// TestBothBinariesCarryTheTimezoneDatabase reads the import out of the source, which is the only
// thing on this machine that can fail when it is removed.
//
// Both binaries, because both resolve zones: the internal surface validates and renders the report,
// and the portal renders the same window for the client. A binary that carried the database in one
// and not the other would be correct on a laptop and wrong in the image for exactly one of the two
// surfaces, which is the worst shape this failure could take.
func TestBothBinariesCarryTheTimezoneDatabase(t *testing.T) {
	for _, dir := range []string{".", filepath.Join("..", "peart-portal")} {
		t.Run(dir, func(t *testing.T) {
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatalf("read %s: %v", dir, err)
			}
			fset := token.NewFileSet()
			found := false
			for _, entry := range entries {
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
					continue
				}
				file, err := parser.ParseFile(fset, filepath.Join(dir, entry.Name()), nil, parser.ImportsOnly)
				if err != nil {
					t.Fatalf("parse %s: %v", entry.Name(), err)
				}
				for _, imp := range file.Imports {
					if imp.Path.Value != `"time/tzdata"` {
						continue
					}
					found = true
					if imp.Name == nil || imp.Name.Name != "_" {
						t.Errorf("time/tzdata is imported under a name, want the blank import:" +
							" nothing calls it, it registers itself")
					}
				}
			}
			if !found {
				t.Errorf("%s does not import time/tzdata: on gcr.io/distroless/static-debian12 there is"+
					" no zoneinfo, so every time.LoadLocation there would fail and the engagement's own"+
					" timezone could be neither validated nor resolved", dir)
			}
		})
	}
}
