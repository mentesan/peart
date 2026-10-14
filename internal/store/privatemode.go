// SPDX-License-Identifier: AGPL-3.0-only

package store

import "io/fs"

// The modes for what this package writes and the portal must never reach, named here so that every
// write in internal/store states its intent instead of spelling an octal literal (task
// THE-MODE-IS-NAMED-WHERE-IT-IS-WRITTEN). servedmode.go holds the other half, the two modes for
// what the portal does serve, and between the two files there are four names and no literals: the
// mode-guard in check-go refuses a write that reaches for a number instead.
//
// This is the systematisation of a real defect. THE-SIGNED-ARTEFACT-IS-BORN-READABLE-TOO found the
// signed artefact born 0600 while the generated report beside it was born servedFileMode, because
// the mode was a literal somebody typed into one os.WriteFile and nothing in the gate could tell a
// right literal from a wrong one. Naming them is what makes the difference readable, and what lets
// a guard check it at all.
//
// What makes a file private here, and the reason these are not the same two numbers under another
// name: cmd/peart-portal/serve.go hands the portal's read service only the rendition and report
// roots, so original evidence, user avatars, client logos, engagement images, the installation
// directory, the database and its backups are not reachable by that process at all. For original
// evidence the invariant is stronger than a decision about convenience: invariant 7 of CLAUDE.md is
// that the portal has neither the key nor the original evidence, and 0600 is that invariant's shape
// on disk.
//
// No mode changed when these names were introduced; every substitution put the constant whose value
// is exactly the literal that was there.
//
// A write that genuinely needs some other mode gets a fifth constant with its reason written beside
// it, never a literal and never an exception in the guard: the guard exists because a number says
// nothing about why it is that number.
const (
	// privateFileMode is what a file only this process reads is created with: owner reads and
	// writes, nobody else sees it at all.
	privateFileMode fs.FileMode = 0o600
	// privateDirMode is what a directory only this process walks is created with. The owner needs
	// all three bits to create inside it and read back; nobody else needs any, and the portal is
	// never handed these roots in the first place.
	privateDirMode fs.FileMode = 0o700
)
