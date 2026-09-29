// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCheckEvidenceRoot covers the modes an install can actually arrive with. 0755 is the one this
// exists for: the container image created the directory through the build's umask and MkdirAll never
// narrows a directory that already exists, so it survived every boot without a word.
func TestCheckEvidenceRoot(t *testing.T) {
	tests := []struct {
		name    string
		mode    fs.FileMode
		wantErr bool
	}{
		{name: "0700 is the contract", mode: 0o700},
		{name: "0750 lets the group read the originals", mode: 0o750, wantErr: true},
		{name: "0755 is what a build umask leaves behind", mode: 0o755, wantErr: true},
		{name: "0701 gives others traversal", mode: 0o701, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "evidence")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatalf("creating the evidence root: %v", err)
			}
			if err := os.Chmod(dir, tt.mode); err != nil {
				t.Fatalf("setting mode %04o: %v", tt.mode, err)
			}
			err := checkEvidenceRoot(dir)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("mode %04o was accepted, want a refusal", tt.mode)
				}
				for _, want := range []string{dir, "0700"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("the refusal does not name %q: %v", want, err)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("mode %04o was refused: %v", tt.mode, err)
			}
		})
	}
}

// TestCheckEvidenceRootAcceptsAMissingPath is the first-install case: the directory is created later,
// with the right mode, by the code that needs it. Refusing here would make a fresh install impossible.
func TestCheckEvidenceRootAcceptsAMissingPath(t *testing.T) {
	if err := checkEvidenceRoot(filepath.Join(t.TempDir(), "not-created-yet")); err != nil {
		t.Fatalf("a missing evidence root was refused: %v", err)
	}
}

// TestRunServeRefusesAWideOpenEvidenceRoot is the wiring: the refusal has to stop the process, not sit
// in a function nobody calls. The context is cancelled because the failure must come before anything
// else runServe does, including opening the database.
func TestRunServeRefusesAWideOpenEvidenceRoot(t *testing.T) {
	cfg := testConfig(t, filepath.Join(t.TempDir(), "peart.db"))
	if err := os.Chmod(cfg.EvidenceRoot, 0o750); err != nil {
		t.Fatalf("widening the evidence root: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var out, errOut bytes.Buffer
	if code := runServe(ctx, cfg, mustListen(t), &out, &errOut); code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "0750") {
		t.Errorf("stderr does not name the mode found; it said: %s", errOut.String())
	}
}

// TestRunServeAcceptsA0700EvidenceRoot is the other half: the refusal must not reject the correct
// install. It gets past the evidence check and fails later, on the database, which is what says the
// check let it through.
func TestRunServeAcceptsA0700EvidenceRoot(t *testing.T) {
	cfg := testConfig(t, t.TempDir()) // a directory can never open as a database file.
	if err := os.Chmod(cfg.EvidenceRoot, 0o700); err != nil {
		t.Fatalf("setting the evidence root mode: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var out, errOut bytes.Buffer
	if code := runServe(ctx, cfg, mustListen(t), &out, &errOut); code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if strings.Contains(errOut.String(), "evidence root") {
		t.Errorf("a 0700 evidence root was refused; stderr said: %s", errOut.String())
	}
}
