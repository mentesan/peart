// SPDX-License-Identifier: AGPL-3.0-only

package store

import "io/fs"

// The three things the portal serves from disk are written by peart and read by peart-portal, which
// is a different user: the evidence rendition, the generated report, and the externally-signed
// artefact that replaces the generated report's bytes in the download whenever one has been imported
// (internal/portal/download.go's own GetReportContent prefers it, so it is served material and not
// an archive copy). handbook/installation/configuration.md tells the operator to create renditions/
// and reports/ as 2750 peart:peart-portal, and that setgid bit gives the children their GROUP -- the
// MODE comes from whoever creates them, and all three paths asked for 0700 and 0600. On an
// installation with separate users the portal therefore could not traverse the subdirectory nor
// read the file: evidence renditions rendered broken and the report download answered 500, because
// the query succeeded and the os.ReadFile after it did not
// (tasks WHAT-THE-PORTAL-SERVES-THE-PORTAL-CAN-READ and
// THE-SIGNED-ARTEFACT-IS-BORN-READABLE-TOO, which found the signed artefact left behind by the
// first: a signed badge in the list and a download answering an error).
//
// It is the same mechanism as the SQLite companions, which THE-DATABASE-COMPANIONS-FOLLOW-THE-DATABASE
// already had to fix once: a directory declaring an intent that the creating process then ignores.
//
// These two modes are for what the portal serves and nothing else. Original evidence, client logos,
// user avatars and the installation directory stay 0700 by decision, and the portal is never given
// their roots at all -- cmd/peart-portal/serve.go hands the read service only the rendition and
// report roots. The render sidecar's own jobFileMode (internal/report/render.go) serves a different
// group for a different purpose and is unrelated.
//
// Explicit rather than umask-derived, deliberately: a umask-derived mode is what makes a developer's
// machine and the host disagree, which is how this defect reached an installation.
const (
	// servedFileMode is what a file the portal must read is created with: owner writes, group reads.
	servedFileMode fs.FileMode = 0o640
	// servedDirMode is what a directory the portal must traverse is created with: the permission
	// half, which is the half this code owns.
	//
	// Not 2750, and the difference is worth stating because the handbook says 2750 and it is right.
	// The setgid bit belongs to the root the operator creates (configuration.md: renditions/ and
	// reports/ as 2750 peart:peart-portal), and what it does is give the GROUP to everything created
	// inside. A subdirectory created here inherits that group from its parent; what it cannot
	// inherit is the permission word, which comes from this constant, and which asking for 0700 is
	// what broke a real installation.
	//
	// Asking mkdir for the setgid bit is neither portable nor needed. Measured on this machine: a
	// child directory of a 2750 parent comes out drwxr-xr-x with the parent's group -- the group
	// propagates, the bit does not. Linux propagates the bit as well, so a test asserting 2750 on
	// the created directory would be green there and red here, for a reason that has nothing to do
	// with whether the portal can read anything.
	servedDirMode fs.FileMode = 0o750
)
