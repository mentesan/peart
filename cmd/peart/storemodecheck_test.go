// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// storeModeFixture writes a directory of Go files and returns its path.
func storeModeFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return dir
}

// TestStoreModeCheck covers what the guard accepts and what it refuses, on synthetic input, so the
// proof does not rest on one mutation performed by hand on the real tree once.
func TestStoreModeCheck(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		// wantNamed are the substrings the refusal has to carry. Empty means the input is accepted.
		wantNamed []string
	}{
		{
			name: "every write names its mode",
			files: map[string]string{"store.go": `package store

import "os"

func write() {
	_ = os.MkdirAll("d", privateDirMode)
	_ = os.WriteFile("f", nil, privateFileMode)
	_, _ = os.OpenFile("f", os.O_RDWR, servedFileMode)
}
`},
		},
		{
			name: "a literal mode on WriteFile",
			files: map[string]string{"store.go": `package store

import "os"

func write() {
	_ = os.MkdirAll("d", privateDirMode)
	_ = os.WriteFile("f", nil, 0o644)
}
`},
			wantNamed: []string{"store.go:7", "os.WriteFile", "0o644", "privatemode.go", "servedmode.go"},
		},
		{
			name: "a literal mode on MkdirAll",
			files: map[string]string{"store.go": `package store

import "os"

func write() {
	_ = os.MkdirAll("d", 0o755)
	_ = os.WriteFile("f", nil, privateFileMode)
}
`},
			wantNamed: []string{"os.MkdirAll", "0o755"},
		},
		{
			name: "a literal dressed as a named type is still a literal",
			files: map[string]string{"store.go": `package store

import (
	"io/fs"
	"os"
)

func write() {
	_ = os.WriteFile("f", nil, fs.FileMode(0o600))
}
`},
			wantNamed: []string{"os.WriteFile", "0o600"},
		},
		{
			// The mode in a test fixture is scenery, and three of them exist in internal/store today.
			name: "a literal in a test file is not read",
			files: map[string]string{
				"store.go": `package store

import "os"

func write() { _ = os.WriteFile("f", nil, privateFileMode) }
`,
				"store_test.go": `package store

import "os"

func fixture() { _ = os.WriteFile("f", nil, 0o600) }
`,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := runStoreModeCheck(storeModeFixture(t, tc.files), io.Discard)
			if len(tc.wantNamed) == 0 {
				if err != nil {
					t.Fatalf("runStoreModeCheck = %v, want no error", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("runStoreModeCheck = nil, want a refusal naming %v", tc.wantNamed)
			}
			for _, want := range tc.wantNamed {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal does not name %q, so whoever reads it cannot tell what to"+
						" fix or what to use instead:\n%v", want, err)
				}
			}
		})
	}
}

// TestStoreModeCheckFailsClosed is the other half: a check that cannot see its subject must say so
// rather than pass. Finding no write at all is as much a broken check as a directory that is not
// there -- it means the calls moved or stopped being recognised.
func TestStoreModeCheckFailsClosed(t *testing.T) {
	t.Run("the directory is gone", func(t *testing.T) {
		err := runStoreModeCheck(filepath.Join(t.TempDir(), "absent"), io.Discard)
		if err == nil || !strings.Contains(err.Error(), "does not exist") {
			t.Errorf("runStoreModeCheck = %v, want it to refuse a missing directory", err)
		}
	})

	t.Run("no write to read", func(t *testing.T) {
		dir := storeModeFixture(t, map[string]string{"store.go": `package store

func nothing() {}
`})
		err := runStoreModeCheck(dir, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "found no os.MkdirAll") {
			t.Errorf("runStoreModeCheck = %v, want it to refuse a directory with no write in it", err)
		}
	})
}

// TestStoreModeCheckAgainstTheRealTree runs it where it runs: this repository's own internal/store.
func TestStoreModeCheckAgainstTheRealTree(t *testing.T) {
	if err := runStoreModeCheck(filepath.Join("..", "..", storeModeDirDefault), io.Discard); err != nil {
		t.Errorf("the committed internal/store does not name every mode it writes: %v", err)
	}
}
