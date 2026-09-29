// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

func floatp(f float64) *float64 { return &f }
func intp(i int) *int           { return &i }

// TestImportFindingsForRetestCopiesContentAndResetsState is task CLONE-B1's own required proof:
// content and base severity copy verbatim, the severity adjustment and disposition both reset even
// though the source finding had real values for both, verification_status is open (never copied),
// the asset is remapped by name into the target's own asset, and the target gets its own new
// seq/display_id -- never the source's.
func TestImportFindingsForRetestCopiesContentAndResetsState(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	adjustedBy := mustCreateInternalUser(t, s, "adjuster@example.com")
	importedBy := mustCreateInternalUser(t, s, "importer@example.com")

	source := mustCreateEngagement(t, s, c.ID)
	sourceAsset, err := s.CreateAsset(ctx, source.ID, AssetInput{Name: "app.example.com", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset (source): %v", err)
	}

	target := mustCreateEngagement(t, s, c.ID)
	targetAsset, err := s.CreateAsset(ctx, target.ID, AssetInput{Name: "app.example.com", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset (target): %v", err)
	}

	adjustedSeverity := domain.SeverityCritical
	sourceFinding := mustCreateFindingWith(t, s, source.ID, sourceAsset.ID, FindingInput{
		Title: "SQL Injection", Class: domain.FindingClassVulnerability, Severity: domain.SeverityMedium,
		SeverityAdjusted: &adjustedSeverity, SeverityAdjustReason: "Chained with auth bypass",
		SeverityAdjustedBy: &adjustedBy, SeverityAdjustedAt: strp("2026-01-01T00:00:00Z"),
		CVSSVector: strp("CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"), CVSSScore: floatp(9.8),
		Disposition: domain.DispositionRiskAccepted, DispositionReason: "Accepted by client CISO",
		DispositionBy: &adjustedBy, DispositionAt: strp("2026-01-02T00:00:00Z"),
		RemediationDueDays: intp(3),
		ExecutiveSummary:   "An attacker can bypass authentication.",
		Recommendation:     "Use parameterised queries.",
		Risk:               "Client data exposure and reputational damage if exploited.",
		ReferencesNote:     "https://owasp.org/www-community/attacks/SQL_Injection",
		OriginTestCaseID:   nil,
		Mappings:           []domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL Injection"}},
	})

	imported, skipped, err := s.ImportFindingsForRetest(ctx, target.ID, source.ID, []string{sourceFinding.ID}, &importedBy)
	if err != nil {
		t.Fatalf("ImportFindingsForRetest: %v", err)
	}
	if len(skipped) != 0 {
		t.Fatalf("skipped = %+v, want none", skipped)
	}
	if len(imported) != 1 {
		t.Fatalf("len(imported) = %d, want 1", len(imported))
	}
	got := imported[0]

	if got.ID == sourceFinding.ID {
		t.Error("imported.ID equals the source finding's own id, want a new one")
	}
	if got.DisplayID == sourceFinding.DisplayID {
		t.Errorf("imported.DisplayID = %q, want different from the source's own %q", got.DisplayID, sourceFinding.DisplayID)
	}
	if got.EngagementID != target.ID {
		t.Errorf("EngagementID = %q, want the target %q", got.EngagementID, target.ID)
	}
	if got.AssetID != targetAsset.ID {
		t.Errorf("AssetID = %q, want the target's own asset %q (mapped by name), not the source's %q",
			got.AssetID, targetAsset.ID, sourceAsset.ID)
	}

	if got.Title != "SQL Injection" || got.Class != domain.FindingClassVulnerability {
		t.Errorf("Title/Class = %q/%q, want copied verbatim", got.Title, got.Class)
	}
	if got.Severity != domain.SeverityMedium {
		t.Errorf("Severity = %q, want the source's own base severity medium, not the adjusted critical", got.Severity)
	}
	if got.CVSSVector == nil || *got.CVSSVector != "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H" {
		t.Errorf("CVSSVector = %v, want copied", got.CVSSVector)
	}
	if got.CVSSScore == nil || *got.CVSSScore != 9.8 {
		t.Errorf("CVSSScore = %v, want copied", got.CVSSScore)
	}
	if got.ExecutiveSummary != "An attacker can bypass authentication." {
		t.Errorf("ExecutiveSummary = %q, want copied", got.ExecutiveSummary)
	}
	if got.Recommendation != "Use parameterised queries." {
		t.Errorf("Recommendation = %q, want copied", got.Recommendation)
	}
	if got.Risk != "Client data exposure and reputational damage if exploited." {
		t.Errorf("Risk = %q, want copied", got.Risk)
	}
	if got.ReferencesNote != "https://owasp.org/www-community/attacks/SQL_Injection" {
		t.Errorf("ReferencesNote = %q, want copied", got.ReferencesNote)
	}
	if len(got.Mappings) != 1 || got.Mappings[0].Code != "CWE-89" {
		t.Errorf("Mappings = %+v, want the one CWE-89 mapping copied", got.Mappings)
	}

	// --- reset ---
	if got.SeverityAdjusted != nil {
		t.Errorf("SeverityAdjusted = %v, want nil (reset)", got.SeverityAdjusted)
	}
	if got.SeverityAdjustReason != "" || got.SeverityAdjustedBy != nil || got.SeverityAdjustedAt != nil {
		t.Errorf("severity adjustment fields = %q/%v/%v, want all empty/nil (reset)",
			got.SeverityAdjustReason, got.SeverityAdjustedBy, got.SeverityAdjustedAt)
	}
	if got.Disposition != domain.DispositionNone {
		t.Errorf("Disposition = %q, want none (reset)", got.Disposition)
	}
	if got.DispositionReason != "" || got.DispositionBy != nil || got.DispositionAt != nil {
		t.Errorf("disposition fields = %q/%v/%v, want all empty/nil (reset)",
			got.DispositionReason, got.DispositionBy, got.DispositionAt)
	}
	if got.VerificationStatus != domain.VerificationOpen {
		t.Errorf("VerificationStatus = %q, want open (never copied)", got.VerificationStatus)
	}
	if got.RemediationDueDays == nil || *got.RemediationDueDays != domain.SeverityMedium.DefaultRemediationDueDays() {
		t.Errorf("RemediationDueDays = %v, want the severity default %d (reset, not the source's own customized 3)",
			got.RemediationDueDays, domain.SeverityMedium.DefaultRemediationDueDays())
	}
	if got.PublishedRevisionID != nil || got.HasPendingChanges {
		t.Errorf("PublishedRevisionID/HasPendingChanges = %v/%v, want nil/false", got.PublishedRevisionID, got.HasPendingChanges)
	}
	if got.LibraryItemID != nil || got.LibraryItemVersion != nil {
		t.Errorf("LibraryItemID/LibraryItemVersion = %v/%v, want nil/nil: no library linkage carried", got.LibraryItemID, got.LibraryItemVersion)
	}
	if got.CreatedBy == nil || *got.CreatedBy != importedBy {
		t.Errorf("CreatedBy = %v, want the actor who ran the import %q", got.CreatedBy, importedBy)
	}

	retests, err := s.ListRetests(ctx, target.ID, got.ID)
	if err != nil {
		t.Fatalf("ListRetests: %v", err)
	}
	if len(retests) != 0 {
		t.Errorf("retests = %+v, want none: an imported finding has no retest history yet", retests)
	}
}

// TestImportFindingsForRetestSkipsUnmatchedAndAmbiguousAssets is task CLONE-B1's own required
// proof: a source finding whose asset has no name match in the target is skipped with a reason and
// never created; one whose asset name matches more than one target asset is skipped as ambiguous,
// also never created; a normally-matched finding still imports in the same call.
func TestImportFindingsForRetestSkipsUnmatchedAndAmbiguousAssets(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)

	source := mustCreateEngagement(t, s, c.ID)
	matchedAsset, err := s.CreateAsset(ctx, source.ID, AssetInput{Name: "Matched", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset (source matched): %v", err)
	}
	unmatchedAsset, err := s.CreateAsset(ctx, source.ID, AssetInput{Name: "No Such Asset In Target", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset (source unmatched): %v", err)
	}
	ambiguousAsset, err := s.CreateAsset(ctx, source.ID, AssetInput{Name: "Ambiguous", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset (source ambiguous): %v", err)
	}

	target := mustCreateEngagement(t, s, c.ID)
	if _, err := s.CreateAsset(ctx, target.ID, AssetInput{Name: "Matched", Kind: domain.AssetKindWebApp}); err != nil {
		t.Fatalf("CreateAsset (target matched): %v", err)
	}
	if _, err := s.CreateAsset(ctx, target.ID, AssetInput{Name: "Ambiguous", Kind: domain.AssetKindWebApp}); err != nil {
		t.Fatalf("CreateAsset (target ambiguous #1): %v", err)
	}
	if _, err := s.CreateAsset(ctx, target.ID, AssetInput{Name: "Ambiguous", Kind: domain.AssetKindWebApp}); err != nil {
		t.Fatalf("CreateAsset (target ambiguous #2): %v", err)
	}

	matchedFinding := mustCreateFindingWith(t, s, source.ID, matchedAsset.ID, FindingInput{Severity: domain.SeverityLow})
	unmatchedFinding := mustCreateFindingWith(t, s, source.ID, unmatchedAsset.ID, FindingInput{Severity: domain.SeverityLow})
	ambiguousFinding := mustCreateFindingWith(t, s, source.ID, ambiguousAsset.ID, FindingInput{Severity: domain.SeverityLow})

	imported, skipped, err := s.ImportFindingsForRetest(ctx, target.ID, source.ID,
		[]string{matchedFinding.ID, unmatchedFinding.ID, ambiguousFinding.ID}, nil)
	if err != nil {
		t.Fatalf("ImportFindingsForRetest: %v", err)
	}

	if len(imported) != 1 || imported[0].Title != matchedFinding.Title {
		t.Fatalf("imported = %+v, want exactly the matched finding", imported)
	}

	if len(skipped) != 2 {
		t.Fatalf("skipped = %+v, want exactly 2", skipped)
	}
	skipReasons := map[string]string{}
	for _, sk := range skipped {
		skipReasons[sk.FindingID] = sk.Reason
	}
	if reason, ok := skipReasons[unmatchedFinding.ID]; !ok || reason == "" {
		t.Errorf("skip reason for the unmatched finding = %q, want a non-empty reason present", reason)
	}
	if reason, ok := skipReasons[ambiguousFinding.ID]; !ok || reason == "" {
		t.Errorf("skip reason for the ambiguous finding = %q, want a non-empty reason present", reason)
	}
	if skipReasons[unmatchedFinding.ID] == skipReasons[ambiguousFinding.ID] {
		t.Errorf("both skip reasons are identical (%q), want them to distinguish no-match from ambiguous",
			skipReasons[unmatchedFinding.ID])
	}

	targetFindings, err := s.ListFindings(ctx, target.ID, FindingFilter{}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(targetFindings) != 1 {
		t.Fatalf("len(target findings) = %d, want 1: only the matched one was ever created", len(targetFindings))
	}
}

// TestImportFindingsForRetestDifferentClientsRefused proves the same-client rule is enforced by the
// store itself, not merely by whatever checked visibility at the HTTP layer, and that nothing is
// created when it is violated.
func TestImportFindingsForRetestDifferentClientsRefused(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	clientA := mustCreateClient(t, s)
	clientB, err := s.CreateClient(ctx, ClientInput{LegalName: "Other Client Ltda.", DisplayName: "Other", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}

	source := mustCreateEngagement(t, s, clientA.ID)
	asset := mustCreateAsset(t, s, source.ID)
	finding := mustCreateFindingWith(t, s, source.ID, asset.ID, FindingInput{Severity: domain.SeverityLow})

	target := mustCreateEngagement(t, s, clientB.ID)

	_, _, err = s.ImportFindingsForRetest(ctx, target.ID, source.ID, []string{finding.ID}, nil)
	if !errors.Is(err, ErrImportFindingsDifferentClient) {
		t.Fatalf("error = %v, want ErrImportFindingsDifferentClient", err)
	}

	targetFindings, err := s.ListFindings(ctx, target.ID, FindingFilter{}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(targetFindings) != 0 {
		t.Errorf("target findings = %d, want 0: nothing should have been created", len(targetFindings))
	}
}

// TestImportFindingsForRetestIsAtomicOnFailure proves task CLONE-B1's own "transação única"
// requirement: a findingID that does not belong to sourceEngagementID is a hard error, which must
// fail the whole call even when it is not the first id in the batch -- a naive per-finding-commit
// implementation would have already created the first, valid one by the time it reaches the bad id.
func TestImportFindingsForRetestIsAtomicOnFailure(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)

	source := mustCreateEngagement(t, s, c.ID)
	sourceAsset, err := s.CreateAsset(ctx, source.ID, AssetInput{Name: "Shared Name", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset (source): %v", err)
	}
	validFinding := mustCreateFindingWith(t, s, source.ID, sourceAsset.ID, FindingInput{Severity: domain.SeverityLow})

	target := mustCreateEngagement(t, s, c.ID)
	if _, err := s.CreateAsset(ctx, target.ID, AssetInput{Name: "Shared Name", Kind: domain.AssetKindWebApp}); err != nil {
		t.Fatalf("CreateAsset (target): %v", err)
	}

	// A finding that belongs to a third, unrelated engagement -- never source.
	elsewhere := mustCreateEngagement(t, s, c.ID)
	elsewhereAsset := mustCreateAsset(t, s, elsewhere.ID)
	foreignFinding := mustCreateFindingWith(t, s, elsewhere.ID, elsewhereAsset.ID, FindingInput{Severity: domain.SeverityLow})

	_, _, err = s.ImportFindingsForRetest(ctx, target.ID, source.ID, []string{validFinding.ID, foreignFinding.ID}, nil)
	if err == nil {
		t.Fatal("ImportFindingsForRetest with a foreign finding id = nil error, want a failure")
	}

	targetFindings, err := s.ListFindings(ctx, target.ID, FindingFilter{}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(targetFindings) != 0 {
		t.Errorf("target findings = %d, want 0: the earlier valid finding must not survive the later hard failure",
			len(targetFindings))
	}
}
