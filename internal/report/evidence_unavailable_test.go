// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// unavailableScenario builds the one situation docs/security-verification.md section 8 is about: a
// finding with one published, image-kind evidence whose rendition was generated, so the rendition
// row and the rendition file both exist and a test can then take the file away. It returns the
// engagement and profile LoadInput needs, the rendition root, the evidence id, and the absolute
// path of the rendition file on disk.
func unavailableScenario(t *testing.T) (
	st *store.Store, engagementID, profileID, renditionRoot, evidenceID, renditionPath string,
) {
	t.Helper()
	ctx := context.Background()
	st, db := newQueueTestStore(t)

	c, err := st.CreateClient(ctx, store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	e, err := st.CreateEngagement(ctx, store.EngagementInput{ClientID: c.ID, Title: "Test engagement"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	a, err := st.CreateAsset(ctx, e.ID, store.AssetInput{Name: "Website", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	f, err := st.CreateFinding(ctx, e.ID, store.FindingInput{
		AssetID: a.ID, Title: "SQL injection in login", Severity: domain.SeverityCritical,
		ExecutiveSummary:     "The login endpoint is vulnerable to SQL injection.",
		TechnicalDescription: "The password parameter is concatenated directly into the query.",
		Recommendation:       "Use parameterized queries throughout.",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	master := mustGenerateQueueMaster(t)
	evidenceRoot, renditionRoot := t.TempDir(), t.TempDir()
	ev, err := st.CreateEvidence(
		ctx, e.ID, f.ID, mustIngestPNGResult(t, 12, 9), "screenshot.png", "the injected payload", nil,
		master, evidenceRoot,
	)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}
	pub, err := st.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if err := st.GenerateRenditions(ctx, e.ID, f.ID, pub.Revision.ID, master, evidenceRoot, renditionRoot); err != nil {
		t.Fatalf("GenerateRenditions: %v", err)
	}

	rendition, err := st.GetEvidenceRendition(ctx, e.ID, ev.ID)
	if err != nil {
		t.Fatalf("GetEvidenceRendition: %v", err)
	}
	renditionPath = filepath.Join(renditionRoot, filepath.FromSlash(rendition.StoragePath))
	if _, err := os.Stat(renditionPath); err != nil {
		t.Fatalf("the scenario must start with the rendition file present: %v", err)
	}

	profileID = "profile-" + e.ID
	mustInsertReportProfile(t, db, profileID)
	return st, e.ID, profileID, renditionRoot, ev.ID, renditionPath
}

// TestReportConcludesAndMarksEvidenceWhoseFileIsGone is the proof behind
// docs/security-verification.md section 8's "evidência com arquivo ausente aparece como marcador
// visual, nunca como erro". The rendition row is in the database and the file it names is not on
// disk, which is what an incomplete restore leaves behind: the generation has to finish, and the
// document has to say which evidence it could not show, with the caption that explains what the
// figure would have shown still beside it.
func TestReportConcludesAndMarksEvidenceWhoseFileIsGone(t *testing.T) {
	ctx := context.Background()
	st, engagementID, profileID, renditionRoot, evidenceID, renditionPath := unavailableScenario(t)

	if err := os.Remove(renditionPath); err != nil {
		t.Fatalf("remove the rendition file: %v", err)
	}

	in, assets, _, err := LoadInput(ctx, st, engagementID, profileID, "", renditionRoot, t.TempDir())
	if err != nil {
		t.Fatalf("LoadInput: %v (a missing rendition file must not abort the report)", err)
	}
	if len(assets) != 1 || !assets[0].Unavailable {
		t.Fatalf("assets = %+v, want exactly one, marked unavailable", assets)
	}
	if len(assets[0].Data) != 0 || assets[0].MIME != "" {
		t.Errorf("the unavailable asset carries bytes or a MIME (%d bytes, mime %q): stageAssets would"+
			" stage it and the id would reach EvidencePaths", len(assets[0].Data), assets[0].MIME)
	}

	paths, err := stageAssets(t.TempDir(), assets)
	if err != nil {
		t.Fatalf("stageAssets: %v", err)
	}
	if _, staged := paths[evidenceID]; staged {
		t.Errorf("evidence %s reached EvidencePaths, so it would resolve to an image file that is not"+
			" there", evidenceID)
	}

	out, err := GenerateHTML(Resolve(in), paths)
	if err != nil {
		t.Fatalf("GenerateHTML: %v (the report must conclude)", err)
	}
	want := ResolveLabels(Resolve(in).Locale).EvidenceUnavailable
	marker := strings.Replace(want, "%s", evidenceID, 1)
	if !strings.Contains(out, marker) {
		t.Errorf("the report does not carry the marker naming evidence %s; wanted the sentence %q", evidenceID, marker)
	}
	if !strings.Contains(out, "the injected payload") {
		t.Error("the caption did not survive the marker: the prose around the figure is left hanging")
	}
}

// TestReportStillFailsWhenTheRenditionCannotBeRead is the other half of the pair, and the one that
// keeps the fix above from degenerating into swallowing every read error. Only fs.ErrNotExist is a
// missing file; a mode that forbids reading and a directory where a file should be are storage
// faults, and a report that quietly marked them would hide a misconfigured installation behind a
// sentence about a restore.
func TestReportStillFailsWhenTheRenditionCannotBeRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: a mode 0 file is still readable, so the unreadable case cannot be staged")
	}
	for _, tt := range []struct {
		name    string
		breakIt func(t *testing.T, path string)
	}{
		{
			name: "permission denied",
			breakIt: func(t *testing.T, path string) {
				if err := os.Chmod(path, 0); err != nil {
					t.Fatalf("chmod 0: %v", err)
				}
			},
		},
		{
			name: "a directory where the file should be",
			breakIt: func(t *testing.T, path string) {
				if err := os.Remove(path); err != nil {
					t.Fatalf("remove: %v", err)
				}
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatalf("mkdir in its place: %v", err)
				}
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			st, engagementID, profileID, renditionRoot, evidenceID, renditionPath := unavailableScenario(t)
			tt.breakIt(t, renditionPath)

			_, _, _, err := LoadInput(ctx, st, engagementID, profileID, "", renditionRoot, t.TempDir())
			if err == nil {
				t.Fatalf("LoadInput returned no error for evidence %s: a rendition that cannot be read is a"+
					" storage fault, and marking it would hide it", evidenceID)
			}
			if !strings.Contains(err.Error(), evidenceID) {
				t.Errorf("the error does not name the evidence it failed on: %v", err)
			}
		})
	}
}

// TestGenerateHTMLMarksAnUnavailableReferenceInBothPlaces is contract 7 of the same task measured
// at the writer: the finding's own automatic gallery and a manually typed evidence:<id> inside a
// content field are two different code paths, and an unavailable evidence must not disappear from
// either. A reference to an id the document knows nothing about still disappears, which is the
// behaviour GenerateHTML's own doc comment describes and this test pins alongside.
func TestGenerateHTMLMarksAnUnavailableReferenceInBothPlaces(t *testing.T) {
	const gone, unknown = "01HQ8Z1J0000000000000000", "01HQ8Z1J0000000000000001"
	doc := documentWithFinding(FindingDetail{
		MatrixRow:            MatrixRow{DisplayID: "2026-001-01", Title: "x", Class: "vulnerability", Severity: "high"},
		TechnicalDescription: "before ![shot](evidence:" + gone + ") after ![other](evidence:" + unknown + ") end",
		Images:               []FindingImage{{ID: gone, Caption: "the injected payload", Unavailable: true}},
	})

	out, err := GenerateHTML(doc, EvidencePaths{})
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}

	marker := strings.Replace(ResolveLabels(doc.Locale).EvidenceUnavailable, "%s", gone, 1)
	if got := strings.Count(out, marker); got != 2 {
		t.Errorf("the marker naming %s appears %d time(s), want 2: once in the finding's gallery and once"+
			" where the typed reference stood", gone, got)
	}
	if strings.Contains(out, unknown) {
		t.Errorf("a reference to %s, an id the document knows nothing about, survived: it must be dropped,"+
			" not marked", unknown)
	}
	if strings.Contains(out, "evidence:"+gone) {
		t.Error("the unresolved evidence: URL survived into the output")
	}
}
