// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRunEndToEndProducesAnImportableFile(t *testing.T) {
	outPath := filepath.Join(t.TempDir(), "owasp-wstg-4.2-en.yaml")
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open %s: %v", os.DevNull, err)
	}
	defer func() { _ = devNull.Close() }()

	code := run([]string{"-in", realFixturePath, "-out", outPath, "-version", "4.2", "-retrieved", "2026-08-10"}, devNull)
	if code != 0 {
		t.Fatalf("run() = %d, want 0", code)
	}
	if _, err := os.Stat(outPath); err != nil {
		t.Fatalf("output file was not written: %v", err)
	}
}

func TestRunFailsWithoutRequiredFlags(t *testing.T) {
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open %s: %v", os.DevNull, err)
	}
	defer func() { _ = devNull.Close() }()

	if code := run(nil, devNull); code != 2 {
		t.Fatalf("run(nil) = %d, want 2", code)
	}
}

func TestRunFailsWithoutVersionFlag(t *testing.T) {
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open %s: %v", os.DevNull, err)
	}
	defer func() { _ = devNull.Close() }()

	outPath := filepath.Join(t.TempDir(), "out.yaml")
	code := run([]string{"-in", realFixturePath, "-out", outPath}, devNull)
	if code != 2 {
		t.Fatalf("run() = %d, want 2", code)
	}
}

func TestRunFailsOnMissingInputFile(t *testing.T) {
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open %s: %v", os.DevNull, err)
	}
	defer func() { _ = devNull.Close() }()

	code := run([]string{"-in", "does-not-exist.json", "-out", filepath.Join(t.TempDir(), "out.yaml"), "-version", "4.2"}, devNull)
	if code != 1 {
		t.Fatalf("run() = %d, want 1", code)
	}
}
