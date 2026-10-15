// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// complianceEmptyFinding creates a finding with no technique linked, so its classification is only
// what this test curates: the inherited half of the union would otherwise bring CWEs of its own and
// decide the question before the test asks it.
func complianceEmptyFinding(t *testing.T, app *App, title string, mappings []domain.FindingMapping) string {
	t.Helper()
	ctx := context.Background()
	id, err := app.Store.CreateFinding(ctx, app.Demo.EngagementID, store.FindingInput{
		AssetID: app.Demo.AssetID, Title: title, Severity: domain.SeverityHigh,
		ExecutiveSummary: "resumo", TechnicalDescription: "descricao", Recommendation: "recomendacao",
	}, &app.Demo.Admin.UserID)
	if err != nil {
		t.Fatalf("CreateFinding(%s): %v", title, err)
	}
	if len(mappings) > 0 {
		if _, err := app.Store.SetFindingMappings(ctx, app.Demo.EngagementID, id.ID, mappings); err != nil {
			t.Fatalf("SetFindingMappings(%s): %v", title, err)
		}
	}
	return id.ID
}

// complianceEmptyTextExpr reads whichever empty-state paragraph the compliance section is showing,
// plus the class on it, so a test can tell the two paragraphs apart rather than matching words.
const complianceEmptyTextExpr = `(() => {
	const section = document.querySelector(".peart-finding-form .peart-compliance-section");
	const empty = section?.querySelector(".peart-card-empty");
	return {
		text: empty?.textContent.trim() ?? "",
		crosswalk: !!empty?.classList.contains("peart-compliance-no-crosswalk"),
		controls: section?.querySelectorAll(".peart-compliance-control-list > *").length ?? 0,
	};
})()`

// chipMarksExpr reports, per chip code, whether it carries the unrecognised-form mark.
const chipMarksExpr = `(() => {
	const out = {};
	for (const chip of document.querySelectorAll(".peart-finding-form .peart-finding-mapping-chip")) {
		const code = chip.querySelector("b")?.textContent.trim() ?? "";
		out[code] = !!chip.querySelector(".peart-finding-mapping-unrecognised");
	}
	return out;
})()`

type complianceEmptyState struct {
	Text      string `json:"text"`
	Crosswalk bool   `json:"crosswalk"`
	Controls  int    `json:"controls"`
}

// TestTheEmptyComplianceSectionSaysWhichEmptinessItIs is the four cases of task
// THE-EMPTY-COMPLIANCE-SAYS-WHY in one table, and the four are a set on purpose: the two that must
// show a signal and the two that must not. Without the last two, a section that warned always would
// satisfy the first two.
//
// CWE-89 is in the bundled crosswalk (catalogs/crosswalks/cwe-nist-800-53-rev5-1.0.yaml derives
// SI-10(6) from it) and CWE-532 is not, both checked against the file rather than assumed.
func TestTheEmptyComplianceSectionSaysWhichEmptinessItIs(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	cases := []struct {
		name          string
		mappings      []domain.FindingMapping
		wantCrosswalk bool
		wantControls  bool
		wantMarks     map[string]bool
	}{
		{
			name:          "a CWE the crosswalk does not cover",
			mappings:      []domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-532", Label: "Log file exposure"}},
			wantCrosswalk: true,
			wantMarks:     map[string]bool{"CWE-532": false},
		},
		{
			name: "a code whose form derivation never looks up",
			mappings: []domain.FindingMapping{
				{Taxonomy: "cwe", Code: "602a", Label: "typed by mistake"},
				{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL injection"},
			},
			wantControls: true,
			wantMarks:    map[string]bool{"602a": true, "CWE-89": false},
		},
		{
			name:      "no CWE at all",
			mappings:  []domain.FindingMapping{{Taxonomy: "owasp", Code: "A09:2021", Label: "Logging failures"}},
			wantMarks: map[string]bool{"A09:2021": false},
		},
		{
			name:         "a CWE the crosswalk covers",
			mappings:     []domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL injection"}},
			wantControls: true,
			wantMarks:    map[string]bool{"CWE-89": false},
		},
	}

	for i, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			findingID := complianceEmptyFinding(t, app, fmt.Sprintf("Achado de compliance %d", i), tt.mappings)

			ctx, cancel := newBrowserContext(context.Background())
			defer cancel()
			ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
			defer cancel()
			watcher := NewWatcher(ctx, t)

			var state complianceEmptyState
			var marks map[string]bool
			if err := browserrun.Run(ctx,
				chromedp.EmulateViewport(1440, 900),
				LoginAs(app.BaseURL(), app.Demo.Admin),
				chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
				chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
				OpenFindingForEditing(t, app, findingID),
				WaitFor("the compliance section to settle", `((() => {
					const section = document.querySelector(".peart-finding-form .peart-compliance-section");
					const chips = document.querySelectorAll(
						".peart-finding-form .peart-finding-mapping-chip").length;
					return { done: !!section && chips > 0, seen: { section: !!section, chips } };
				})())`),
				chromedp.Evaluate(complianceEmptyTextExpr, &state),
				chromedp.Evaluate(chipMarksExpr, &marks),
			); err != nil {
				t.Fatalf("chromedp.Run: %v", err)
			}
			watcher.Assert(t)

			if tt.wantControls {
				if state.Controls == 0 {
					t.Errorf("the compliance section derived nothing, want controls: %+v", state)
				}
				if state.Text != "" {
					t.Errorf("the compliance section shows an empty state %q while it has controls", state.Text)
				}
			} else {
				if state.Controls != 0 {
					t.Errorf("the compliance section has %d control(s), want none", state.Controls)
				}
				if state.Crosswalk != tt.wantCrosswalk {
					t.Errorf("the crosswalk explanation is shown = %v, want %v. Text on screen: %q",
						state.Crosswalk, tt.wantCrosswalk, state.Text)
				}
				if state.Text == "" {
					t.Error("the compliance section shows no empty state at all")
				}
			}
			for code, want := range tt.wantMarks {
				got, present := marks[code]
				if !present {
					t.Errorf("no chip for %q on screen: %+v", code, marks)
					continue
				}
				if got != want {
					t.Errorf("the chip for %q carries the unrecognised-form mark = %v, want %v."+
						" The mark has to name the one code derivation cannot look up, not decorate"+
						" every chip.", code, got, want)
				}
			}
		})
	}
}
