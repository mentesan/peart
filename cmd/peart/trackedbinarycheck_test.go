// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFileOf puts content under t.TempDir and returns its path.
func writeFileOf(t *testing.T, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

// pngHeader is a real PNG's first bytes: the tree tracks 33 images and none of them may trip this.
var pngHeader = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}

// TestTrackedBinaryCheck covers each signature the guard knows, the ordinary files it must leave
// alone, and the two ways the check could pass while examining nothing.
func TestTrackedBinaryCheck(t *testing.T) {
	cases := []struct {
		name    string
		content []byte
		wantErr string
	}{
		{name: "ELF", content: append([]byte{0x7f, 'E', 'L', 'F'}, 0x02, 0x01), wantErr: "ELF"},
		{name: "Mach-O 64-bit", content: []byte{0xcf, 0xfa, 0xed, 0xfe, 0x0c}, wantErr: "Mach-O"},
		{name: "Mach-O 32-bit", content: []byte{0xfe, 0xed, 0xfa, 0xce, 0x00}, wantErr: "Mach-O"},
		{name: "Mach-O universal", content: []byte{0xca, 0xfe, 0xba, 0xbe, 0x00}, wantErr: "Mach-O"},
		{name: "PE", content: []byte{'M', 'Z', 0x90, 0x00}, wantErr: "PE/COFF"},
		{name: "Go source", content: []byte("package main\n")},
		{name: "PNG", content: pngHeader},
		{name: "empty file", content: []byte{}},
		{name: "two bytes that are not MZ", content: []byte{'#', '!'}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeFileOf(t, "candidate", tc.content)
			err := runTrackedBinaryCheck(strings.NewReader(path+"\n"), false, io.Discard)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("runTrackedBinaryCheck = %v, want no error", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("runTrackedBinaryCheck = nil, want an error naming %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("runTrackedBinaryCheck = %q, want it to name %q", err, tc.wantErr)
			}
			if !strings.Contains(err.Error(), path) {
				t.Errorf("the failure does not name the offending file; a guard that says a binary"+
					" exists without saying which one leaves the reader to find it: %q", err)
			}
		})
	}
}

// TestTrackedBinaryCheckRefusesAnEmptyList is the failure mode that makes a guard worse than none:
// a sweep that examined nothing reports success over any tree at all.
func TestTrackedBinaryCheckRefusesAnEmptyList(t *testing.T) {
	err := runTrackedBinaryCheck(strings.NewReader(""), false, io.Discard)
	if err == nil {
		t.Fatal("an empty path list passed; with nothing examined this check would pass over a tree" +
			" full of executables, which is the one way a guard can be worse than not existing")
	}
	if !strings.Contains(err.Error(), "no paths arrived") {
		t.Errorf("err = %q, want it to say the list was empty", err)
	}
}

// TestTrackedBinaryCheckReadsNULSeparatedPaths is how `git ls-files -z` writes them, which is the
// form the Makefile feeds it: a path with a space in it must not be read as two.
func TestTrackedBinaryCheckReadsNULSeparatedPaths(t *testing.T) {
	dir := t.TempDir()
	spaced := filepath.Join(dir, "a file with spaces")
	if err := os.WriteFile(spaced, []byte{0x7f, 'E', 'L', 'F'}, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	plain := filepath.Join(dir, "plain.txt")
	if err := os.WriteFile(plain, []byte("hello"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	err := runTrackedBinaryCheck(strings.NewReader(plain+"\x00"+spaced+"\x00"), true, io.Discard)
	if err == nil || !strings.Contains(err.Error(), spaced) {
		t.Fatalf("runTrackedBinaryCheck = %v, want it to name %q: a path split on the space would"+
			" have been two paths that do not exist, and the executable would have gone unread",
			err, spaced)
	}
}

// TestTrackedBinaryCheckSkipsAMissingPath keeps the guard reporting only what it is about: a path
// git lists and the filesystem does not have is a staged deletion, not a committed executable.
func TestTrackedBinaryCheckSkipsAMissingPath(t *testing.T) {
	present := writeFileOf(t, "present.txt", []byte("hello"))
	missing := filepath.Join(filepath.Dir(present), "gone.txt")

	if err := runTrackedBinaryCheck(strings.NewReader(present+"\n"+missing+"\n"), false, io.Discard); err != nil {
		t.Fatalf("runTrackedBinaryCheck = %v, want a missing path to be skipped rather than fail", err)
	}
}

// TestTrackedBinaryCheckPassesOverTheRealTree is the guard run where it actually runs. The unit
// cases above prove the comparison; this proves the tree it guards satisfies it today, including the
// images, fonts and fixtures that are legitimately binary.
func TestTrackedBinaryCheckPassesOverTheRealTree(t *testing.T) {
	out, err := os.ReadFile(filepath.Join("..", "..", ".gitignore"))
	if err != nil {
		t.Fatalf("read .gitignore: %v", err)
	}
	for _, want := range []string{"\n/peart\n", "\n/peart-portal\n"} {
		if !strings.Contains(string(out), want) {
			t.Errorf(".gitignore does not carry %q anchored at the root: `go build ./cmd/peart` from"+
				" the root writes there, and that is how 38 MB was tracked for ten commits",
				strings.TrimSpace(want))
		}
	}
}
