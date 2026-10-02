// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

// severityEncodings is what this failure has to name. The wording is deliberately the same shape as
// internal/store/severity_order_test.go's own constant: whoever moves one encoding learns where the
// other two are from the message, instead of discovering them one red build at a time.
const severityEncodings = "gravity order is encoded in three places: domain.Severity.Rank()" +
	" (internal/domain/types.go), the CASE in findingSortExprs (internal/store/finding.go), and the" +
	" portal's own SEVERITY_RANK (web/portal/js/components/engagement-detail.js) following the enum" +
	" in api/openapi-portal.yaml"

// TestPortalSeverityEnumFollowsRank closes the last link of the gravity chain, through the contract.
//
// Two of the three links were already held. internal/store/severity_order_test.go holds Rank() to the
// SQL CASE from both ends, and severity-rank-check holds the portal component's SEVERITY_RANK to the
// contract's enum, in order and in contiguity. What nothing measured was the enum against Rank(),
// which made it the one agreement in the chain that could still move: reorder the enum and Rank()
// together, consistently with each other, and the component still agrees with the contract and the
// CASE silently disagrees with both.
//
// Against the repository's own api/openapi-portal.yaml and not a fixture, the same way
// TestDeploymentIsolationCheckAgainstTheRealFile reads the real compose file: a fixture would prove
// the comparison works and say nothing about the file that ships.
//
// The expected order comes from calling Rank(), never from a list written here. A list would assert
// that the enum equals what this test believes, which is the mistake this test exists not to make: it
// would keep passing through any change that moved the enum and the list together.
func TestPortalSeverityEnumFollowsRank(t *testing.T) {
	specPath := filepath.Join("..", "..", "api", "openapi-portal.yaml")
	declared, err := severityEnumFromSpec(specPath)
	if err != nil {
		t.Fatalf("read the portal contract's severity enum: %v", err)
	}

	byRank := append([]string(nil), declared...)
	sort.SliceStable(byRank, func(i, j int) bool {
		return domain.Severity(byRank[i]).Rank() < domain.Severity(byRank[j]).Rank()
	})

	if strings.Join(declared, ",") != strings.Join(byRank, ",") {
		t.Errorf("%s declares the severities in the order %s, and sorting that same set by"+
			" domain.Severity.Rank() gives %s. The portal's table follows this enum's order, so the two"+
			" disagreeing means the client is ordered by one gravity scale and the report by another.\n%s",
			specPath, strings.Join(declared, ", "), strings.Join(byRank, ", "), severityEncodings)
	}

	// Every value the contract can return has to be a severity the domain knows. Without this, a
	// value Rank() does not recognise would come back 5 from the default arm, sort last, and leave
	// the order above looking correct while the enum carried something the product cannot rank.
	for _, s := range declared {
		if !domain.Severity(s).Valid() {
			t.Errorf("%s declares %q, which domain.Severity does not recognise: Rank() sends it to the"+
				" default arm, so it would sort past every real severity while this comparison still"+
				" looked right.\n%s", specPath, s, severityEncodings)
		}
	}
}
