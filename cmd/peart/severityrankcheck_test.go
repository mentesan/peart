// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeTemp puts content in a file under t.TempDir and returns its path.
func writeTemp(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

const testSpec = `
components:
  schemas:
    Severity:
      type: string
      enum: [critical, high, medium, low, info]
`

const testComponent = `
export class PeartEngagementDetail extends BaseElement {
  static SEVERITY_RANK = { critical: 0, high: 1, medium: 2, low: 3, info: 4 };
}
`

// TestSeverityRankCheck covers both directions of disagreement and both ways the comparison itself
// can be missing its subject. The last two matter most: a check that reads an empty set on either
// side passes over anything at all, which is the failure mode that makes a guard worse than none.
func TestSeverityRankCheck(t *testing.T) {
	cases := []struct {
		name      string
		spec      string
		component string
		wantErr   string
	}{
		{
			name:      "agree",
			spec:      testSpec,
			component: testComponent,
		},
		{
			name:      "declared and not ranked",
			spec:      testSpec,
			component: `static SEVERITY_RANK = { critical: 0, high: 1, medium: 2, low: 3 };`,
			wantErr:   "not ranked",
		},
		{
			name:      "ranked and not declared",
			spec:      testSpec,
			component: `static SEVERITY_RANK = { critical: 0, high: 1, medium: 2, low: 3, info: 4, blocker: 5 };`,
			wantErr:   "not declared",
		},
		{
			name:      "quoted keys are read the same",
			spec:      testSpec,
			component: `static SEVERITY_RANK = { "critical": 0, "high": 1, "medium": 2, "low": 3, "info": 4 };`,
		},
		{
			name:      "the table is gone",
			spec:      testSpec,
			component: `export class PeartEngagementDetail {}`,
			wantErr:   "declares no static SEVERITY_RANK",
		},
		{
			name:      "the contract declares no severities",
			spec:      "components:\n  schemas: {}\n",
			component: testComponent,
			wantErr:   "declares no components.schemas.Severity.enum",
		},
		{
			// The positive case that decides whether this check reads values or positions. Keys
			// shuffled, values correct: it has to pass. A comparison written against the order the
			// keys appear in the file would fail here and pass the inversion below, which is exactly
			// backwards.
			name:      "keys out of file order with the right values are fine",
			spec:      testSpec,
			component: `static SEVERITY_RANK = { low: 3, critical: 0, info: 4, high: 1, medium: 2 };`,
		},
		{
			// The inversion the set comparison approved: same five keys, same file order, gravity
			// exactly backwards. This is the case this check was extended for.
			name:      "the values are inverted",
			spec:      testSpec,
			component: `static SEVERITY_RANK = { critical: 4, high: 3, medium: 2, low: 1, info: 0 };`,
			wantErr:   "ranks the severities in the order info, low, medium, high, critical",
		},
		{
			name:      "the ranks are not contiguous from zero",
			spec:      testSpec,
			component: `static SEVERITY_RANK = { critical: 0, high: 10, medium: 20, low: 30, info: 40 };`,
			wantErr:   "severity the table does not know",
		},
		{
			// Contiguity catches duplicates too, and it has to: two severities on the same rank sort
			// against each other arbitrarily, so the order stops being a property of the data.
			name:      "two severities share a rank",
			spec:      testSpec,
			component: `static SEVERITY_RANK = { critical: 0, high: 1, medium: 1, low: 2, info: 3 };`,
			wantErr:   "not 0..4",
		},
		{
			name:      "the contract enum is in another order",
			spec:      "components:\n  schemas:\n    Severity:\n      enum: [critical, high, info, low, medium]\n",
			component: testComponent,
			wantErr:   "declares them critical, high, info, low, medium",
		},
		{
			name:      "a rank that is not a whole number",
			spec:      testSpec,
			component: `static SEVERITY_RANK = { critical: 0, high: 1, medium: 2, low: 3, info: rankOf(4) };`,
			wantErr:   "which is not a whole number",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			specPath := writeTemp(t, "spec.yaml", tc.spec)
			componentPath := writeTemp(t, "component.js", tc.component)
			err := runSeverityRankCheck(specPath, componentPath, io.Discard)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("runSeverityRankCheck = %v, want no error", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("runSeverityRankCheck = nil, want an error mentioning %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("runSeverityRankCheck = %q, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

// TestSeverityRankCheckAgainstTheRealTree is the guard run where it will actually run. A unit test
// over fixtures proves the comparison; this proves the two paths it defaults to are the two files
// that exist, which is the half a fixture can never cover.
func TestSeverityRankCheckAgainstTheRealTree(t *testing.T) {
	if err := runSeverityRankCheck(
		filepath.Join("..", "..", "api", "openapi-portal.yaml"),
		filepath.Join("..", "..", "web", "portal", "js", "components", "engagement-detail.js"),
		io.Discard,
	); err != nil {
		t.Errorf("the committed tree does not satisfy its own severity-rank guard: %v", err)
	}
}
