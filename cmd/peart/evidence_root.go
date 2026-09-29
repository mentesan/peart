// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// evidenceRootMode is the mode docs/security.md calls the line that matters most: the evidence
// directory holds the originals, encrypted or not, and nothing outside the peart user has any
// business reading it. The portal is not in that group and the units already deny it the path, but
// the filesystem has to say the same thing on its own, for the process someone starts by hand at two
// in the morning.
const evidenceRootMode fs.FileMode = 0o700

// checkEvidenceRoot refuses to start on an evidence directory that already exists open to the group or
// to others. It refuses rather than repairing: MkdirAll leaves an existing directory's mode alone, so
// the wrong mode survives every boot in silence, and a process that quietly rewrites the permissions
// an operator set is worse than one that stops and says what it found.
func checkEvidenceRoot(path string) error {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("evidence root %s: %w", path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("evidence root %s is not a directory", path)
	}
	if perm := info.Mode().Perm(); perm&^evidenceRootMode != 0 {
		return fmt.Errorf(
			"evidence root %s is mode %04o, which grants something outside the owner: it holds the "+
				"original evidence, and neither the group nor others may reach it. Fix it with chmod %04o %s",
			path, perm, evidenceRootMode, path,
		)
	}
	return nil
}
