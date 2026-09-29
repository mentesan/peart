// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/compliance"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "peart.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	return store.New(db)
}

func mustCreateClient(t *testing.T, st *store.Store) store.Client {
	t.Helper()
	c, err := st.CreateClient(context.Background(), store.ClientInput{
		LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	return c
}

func mustCreateEngagement(t *testing.T, st *store.Store, clientID string) store.Engagement {
	t.Helper()
	e, err := st.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: clientID, Title: "Q1 web app test", SourceIPs: []string{"203.0.113.10"},
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	return e
}

func mustCreateAsset(t *testing.T, st *store.Store, engagementID, name string) store.Asset {
	t.Helper()
	a, err := st.CreateAsset(context.Background(), engagementID, store.AssetInput{
		Name: name, Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	return a
}

// internalOnlyMarker is planted in every internal_only field a fixture finding creates.
// TestResolveNeverExposesInternalOnlyContent greps the entire resolved Document for it.
const internalOnlyMarker = "TOP-SECRET-INTERNAL-ONLY-4f8a9"

func mustCreateResolvedFinding(
	t *testing.T, st *store.Store, engagementID, assetID string, mutate func(*store.FindingInput),
) ResolvedFinding {
	t.Helper()
	in := store.FindingInput{
		AssetID: assetID, Title: "SQL Injection in login form",
		Class: domain.FindingClassVulnerability, Severity: domain.SeverityHigh,
		ExecutiveSummary:     "An attacker can bypass authentication.",
		TechnicalDescription: "The login form concatenates SQL.",
		Recommendation:       "Use parameterised queries.",
		ReferencesNote:       "https://owasp.org/www-community/attacks/SQL_Injection",
		ChainNote:            "Chained with PEART-0002 for full account takeover.",
		DispositionReason:    "",

		ExploitationSteps:     internalOnlyMarker,
		ReproductionChecklist: internalOnlyMarker,
		ObjectionDraft:        internalOnlyMarker,
		PresentationNotes:     internalOnlyMarker,
	}
	if mutate != nil {
		mutate(&in)
	}

	f, err := st.CreateFinding(context.Background(), engagementID, in, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	result, err := st.Publish(context.Background(), engagementID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	published, err := st.GetFinding(context.Background(), engagementID, f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}

	return ResolvedFinding{
		Snapshot:           result.Revision.Snapshot,
		VerificationStatus: published.VerificationStatus,
		Disposition:        published.Disposition,
		DispositionReason:  published.DispositionReason,
	}
}

// TestResolveSingleAssetSuppressesGrouping is the task's own named acceptance test: docs/prd.md
// section 11, "com Ativo único, o agrupamento é suprimido para não criar hierarquia visual
// desnecessária."
func TestResolveSingleAssetSuppressesGrouping(t *testing.T) {
	st := newTestStore(t)
	client := mustCreateClient(t, st)
	e := mustCreateEngagement(t, st, client.ID)
	asset := mustCreateAsset(t, st, e.ID, "app.example.com")
	finding := mustCreateResolvedFinding(t, st, e.ID, asset.ID, nil)

	doc := Resolve(Input{
		Profile:    store.ReportProfile{Name: "Técnico completo"},
		Client:     client,
		Engagement: e,
		Assets:     []store.Asset{asset},
		Findings:   []ResolvedFinding{finding},
	})

	if doc.GroupByAsset {
		t.Error("GroupByAsset = true, want false: a single asset must suppress grouping")
	}
	if len(doc.AssetGroups) != 1 {
		t.Fatalf("len(AssetGroups) = %d, want 1", len(doc.AssetGroups))
	}
	if len(doc.AssetGroups[0].Matrix) != 1 || len(doc.AssetGroups[0].Details) != 1 {
		t.Fatalf("AssetGroups[0] = %+v, want the one finding in both Matrix and Details", doc.AssetGroups[0])
	}
}

// TestResolveMultipleAssetsGroupsByAsset is the negative control for the rule above: with more
// than one asset, grouping must turn back on.
func TestResolveMultipleAssetsGroupsByAsset(t *testing.T) {
	st := newTestStore(t)
	client := mustCreateClient(t, st)
	e := mustCreateEngagement(t, st, client.ID)
	assetA := mustCreateAsset(t, st, e.ID, "app.example.com")
	assetB := mustCreateAsset(t, st, e.ID, "api.example.com")
	findingA := mustCreateResolvedFinding(t, st, e.ID, assetA.ID, nil)
	findingB := mustCreateResolvedFinding(t, st, e.ID, assetB.ID, func(in *store.FindingInput) {
		in.Title = "IDOR in order API"
	})

	doc := Resolve(Input{
		Profile:    store.ReportProfile{Name: "Técnico completo"},
		Client:     client,
		Engagement: e,
		Assets:     []store.Asset{assetA, assetB},
		Findings:   []ResolvedFinding{findingA, findingB},
	})

	if !doc.GroupByAsset {
		t.Error("GroupByAsset = false, want true: two assets must group")
	}
	if len(doc.AssetGroups) != 2 {
		t.Fatalf("len(AssetGroups) = %d, want 2", len(doc.AssetGroups))
	}
	if doc.AssetGroups[0].Asset.ID != assetA.ID || doc.AssetGroups[1].Asset.ID != assetB.ID {
		t.Fatalf("groups not in asset order: %+v", doc.AssetGroups)
	}
	if len(doc.AssetGroups[0].Matrix) != 1 || len(doc.AssetGroups[1].Matrix) != 1 {
		t.Fatalf("expected exactly one finding per group: %+v", doc.AssetGroups)
	}
}

func TestResolveFieldVisibilityProfileDefault(t *testing.T) {
	st := newTestStore(t)
	client := mustCreateClient(t, st)
	e := mustCreateEngagement(t, st, client.ID)
	asset := mustCreateAsset(t, st, e.ID, "app.example.com")
	finding := mustCreateResolvedFinding(t, st, e.ID, asset.ID, nil)

	doc := Resolve(Input{
		Profile: store.ReportProfile{Name: "x"}, Client: client, Engagement: e,
		Assets: []store.Asset{asset}, Findings: []ResolvedFinding{finding},
		FieldDefaults: map[string]bool{"chain_note": true},
	})

	if doc.AssetGroups[0].Details[0].ChainNote == "" {
		t.Fatal("ChainNote is empty, want the profile default to make it visible")
	}
}

func TestResolveFieldHiddenByDefault(t *testing.T) {
	st := newTestStore(t)
	client := mustCreateClient(t, st)
	e := mustCreateEngagement(t, st, client.ID)
	asset := mustCreateAsset(t, st, e.ID, "app.example.com")
	finding := mustCreateResolvedFinding(t, st, e.ID, asset.ID, nil)

	doc := Resolve(Input{
		Profile: store.ReportProfile{Name: "x"}, Client: client, Engagement: e,
		Assets: []store.Asset{asset}, Findings: []ResolvedFinding{finding},
	})

	if got := doc.AssetGroups[0].Details[0].ChainNote; got != "" {
		t.Fatalf("ChainNote = %q, want empty: negação por padrão with no profile default", got)
	}
}

// TestResolveRiskNeverGatedByProfile is task FIELD-RISK's own required proof: risk is optional
// (unlike ExecutiveSummary/TechnicalDescription/Recommendation) but, like those three and unlike
// ChainNote/ReferencesNote/DefenseNote/DeepeningImpact, buildFindingDetail must copy it
// unconditionally -- an empty FieldDefaults map (the same "no profile default" setup
// TestResolveFieldHiddenByDefault uses to prove ChainNote gets hidden) must still leave Risk
// visible, since no `visible("risk")` gate exists to hide it.
func TestResolveRiskNeverGatedByProfile(t *testing.T) {
	st := newTestStore(t)
	client := mustCreateClient(t, st)
	e := mustCreateEngagement(t, st, client.ID)
	asset := mustCreateAsset(t, st, e.ID, "app.example.com")
	finding := mustCreateResolvedFinding(t, st, e.ID, asset.ID, func(in *store.FindingInput) {
		in.Risk = "Client data exposure and reputational damage if exploited."
	})

	doc := Resolve(Input{
		Profile: store.ReportProfile{Name: "x"}, Client: client, Engagement: e,
		Assets: []store.Asset{asset}, Findings: []ResolvedFinding{finding},
	})

	if got := doc.AssetGroups[0].Details[0].Risk; got != "Client data exposure and reputational damage if exploited." {
		t.Errorf("Risk = %q, want copied unconditionally with no profile default set", got)
	}
}

// TestResolveFieldVisibilityReferencesNote is Fase 23's own required proof that references_note
// (a new client-facing field, reported directly) is actually wired into buildFindingDetail's own
// visibility gate -- the underlying domain.FieldVisibility mechanism is already proven generic by
// TestResolveFieldVisibilityProfileDefault/TestResolveFieldHiddenByDefault's own use of chain_note,
// but neither of those exercises the specific `if visible("references_note")` branch this field
// needed added to buildFindingDetail, model.go, which a copy-paste slip (writing to the wrong
// FindingDetail field, or a "references_note" vs "referencesNote" key mismatch against
// internal/httpapi/profile.go's own reportProfileFieldKeys) would not be caught by either.
func TestResolveFieldVisibilityReferencesNote(t *testing.T) {
	st := newTestStore(t)
	client := mustCreateClient(t, st)
	e := mustCreateEngagement(t, st, client.ID)
	asset := mustCreateAsset(t, st, e.ID, "app.example.com")
	finding := mustCreateResolvedFinding(t, st, e.ID, asset.ID, nil)

	hidden := Resolve(Input{
		Profile: store.ReportProfile{Name: "x"}, Client: client, Engagement: e,
		Assets: []store.Asset{asset}, Findings: []ResolvedFinding{finding},
	})
	if got := hidden.AssetGroups[0].Details[0].ReferencesNote; got != "" {
		t.Fatalf("ReferencesNote = %q, want empty: negação por padrão with no profile default", got)
	}

	shown := Resolve(Input{
		Profile: store.ReportProfile{Name: "x"}, Client: client, Engagement: e,
		Assets: []store.Asset{asset}, Findings: []ResolvedFinding{finding},
		FieldDefaults: map[string]bool{"references_note": true},
	})
	if shown.AssetGroups[0].Details[0].ReferencesNote != finding.Snapshot.ReferencesNote {
		t.Fatalf("ReferencesNote = %q, want the profile default to make the snapshot's own value visible: %q",
			shown.AssetGroups[0].Details[0].ReferencesNote, finding.Snapshot.ReferencesNote)
	}
}

// TestResolveDispositionNoneIsTreatedAsAbsent is buildFindingDetail's own required proof: reported
// directly, every finding printed "Disposição: Nenhuma" whenever a profile made the disposition
// field visible, even for a finding nobody ever set a real disposition on. domain.DispositionNone
// is the default a finding is created with, a non-empty string ("none"), so the old `if
// visible("disposition")` alone treated it the same as any real disposition -- writers checking
// `if .Disposition` (html.go, markdown.go) never saw the difference. A real disposition still has
// to survive.
func TestResolveDispositionNoneIsTreatedAsAbsent(t *testing.T) {
	st := newTestStore(t)
	client := mustCreateClient(t, st)
	e := mustCreateEngagement(t, st, client.ID)
	asset := mustCreateAsset(t, st, e.ID, "app.example.com")

	none := mustCreateResolvedFinding(t, st, e.ID, asset.ID, nil)
	riskAccepted := mustCreateResolvedFinding(t, st, e.ID, asset.ID, func(in *store.FindingInput) {
		in.Disposition = domain.DispositionRiskAccepted
		in.DispositionReason = "Client accepted the residual risk in writing."
	})

	doc := Resolve(Input{
		Profile: store.ReportProfile{Name: "x"}, Client: client, Engagement: e,
		Assets:        []store.Asset{asset},
		Findings:      []ResolvedFinding{none, riskAccepted},
		FieldDefaults: map[string]bool{"disposition": true},
	})

	if got := doc.AssetGroups[0].Details[0].Disposition; got != "" {
		t.Errorf("Disposition (never set, defaults to domain.DispositionNone) = %q, want empty", got)
	}
	if got := doc.AssetGroups[0].Details[1].Disposition; got != string(domain.DispositionRiskAccepted) {
		t.Errorf("Disposition (explicitly risk_accepted) = %q, want %q", got, domain.DispositionRiskAccepted)
	}
}

func TestResolveFieldVisibilityFindingOverride(t *testing.T) {
	st := newTestStore(t)
	client := mustCreateClient(t, st)
	e := mustCreateEngagement(t, st, client.ID)
	asset := mustCreateAsset(t, st, e.ID, "app.example.com")
	finding := mustCreateResolvedFinding(t, st, e.ID, asset.ID, nil)
	finding.FieldOverrides = map[string]bool{"chain_note": true}

	doc := Resolve(Input{
		Profile: store.ReportProfile{Name: "x"}, Client: client, Engagement: e,
		Assets: []store.Asset{asset}, Findings: []ResolvedFinding{finding},
		FieldDefaults: map[string]bool{"chain_note": false},
	})

	if doc.AssetGroups[0].Details[0].ChainNote == "" {
		t.Fatal("ChainNote is empty, want the per-finding override to beat the profile default")
	}
}

// TestResolveNeverExposesInternalOnlyContent mirrors
// internal/portal.TestGetFindingNeverTouchesInternalOnlyColumns: every internal_only field of the
// fixture finding carries the same marker string, and the whole resolved Document is JSON-encoded
// and grepped for it. FindingDetail has no field that could hold exploitation_steps,
// reproduction_checklist, objection_draft, presentation_notes or origin_test_case_id in the first
// place -- this proves there is no path for the marker to travel even if a future edit to this
// file accidentally wired one of those in.
func TestResolveNeverExposesInternalOnlyContent(t *testing.T) {
	st := newTestStore(t)
	client := mustCreateClient(t, st)
	e := mustCreateEngagement(t, st, client.ID)
	asset := mustCreateAsset(t, st, e.ID, "app.example.com")
	finding := mustCreateResolvedFinding(t, st, e.ID, asset.ID, nil)
	// A malformed or malicious profile row naming an internal_only key as visible must not matter:
	// domain.FieldVisibility refuses it unconditionally.
	finding.FieldOverrides = map[string]bool{
		"exploitation_steps": true, "reproduction_checklist": true,
		"objection_draft": true, "presentation_notes": true, "origin_test_case_id": true,
	}

	doc := Resolve(Input{
		Profile: store.ReportProfile{Name: "x"}, Client: client, Engagement: e,
		Assets: []store.Asset{asset}, Findings: []ResolvedFinding{finding},
		FieldDefaults: map[string]bool{
			"exploitation_steps": true, "reproduction_checklist": true,
			"objection_draft": true, "presentation_notes": true, "origin_test_case_id": true,
		},
	})

	encoded, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.Contains(string(encoded), internalOnlyMarker) {
		t.Fatalf("internal_only marker leaked into the resolved document: %s", encoded)
	}
}

// TestResolveLocalePrecedence is resolveLocale's own required proof: reported directly, a report
// generated with an explicitly chosen locale rendered in English anyway, because the request-level
// locale never reached the render job at all (queue.go's own job had no field for it) -- Resolve
// fell through straight to Profile.Locale, then Engagement.ReportLocale, as if nobody had asked for
// anything. RequestLocale now outranks both.
func TestResolveLocalePrecedence(t *testing.T) {
	profileLocale := "en"
	cases := []struct {
		name          string
		requestLocale string
		profileLocale *string
		want          string
	}{
		{"request wins over profile and engagement", "pt-BR", &profileLocale, "pt-BR"},
		{"no request: falls back to profile", "", &profileLocale, "en"},
		{"no request, no profile locale: falls back to engagement", "", nil, "fr"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := Input{
				RequestLocale: c.requestLocale,
				Profile:       store.ReportProfile{Name: "x", Locale: c.profileLocale},
				Engagement:    store.Engagement{ReportLocale: "fr"},
			}
			if got := Resolve(in).Locale; got != c.want {
				t.Errorf("Resolve(in).Locale = %q, want %q", got, c.want)
			}
		})
	}
}

func TestResolveIsDeterministic(t *testing.T) {
	st := newTestStore(t)
	client := mustCreateClient(t, st)
	e := mustCreateEngagement(t, st, client.ID)
	assetA := mustCreateAsset(t, st, e.ID, "app.example.com")
	assetB := mustCreateAsset(t, st, e.ID, "api.example.com")
	findingA := mustCreateResolvedFinding(t, st, e.ID, assetA.ID, nil)
	findingB := mustCreateResolvedFinding(t, st, e.ID, assetB.ID, func(in *store.FindingInput) {
		in.Title = "IDOR in order API"
	})

	in := Input{
		Profile: store.ReportProfile{
			Name: "x", ChainMode: domain.ChainModeSummary, CoverageDetail: domain.CoverageDetailItem,
		},
		Sections:      []store.ReportProfileSection{{SectionKey: "coverage_annex", Enabled: true, Position: 0}},
		FieldDefaults: map[string]bool{"chain_note": true},
		Client:        client, Engagement: e, Assets: []store.Asset{assetA, assetB},
		Findings: []ResolvedFinding{findingA, findingB},
		Coverage: []store.Coverage{
			{CategoryID: "auth", TestCaseCode: "AUTH-01", Status: domain.CoverageTestedNoFinding},
		},
	}

	first := Resolve(in)
	second := Resolve(in)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("Resolve is not deterministic:\nfirst:  %+v\nsecond: %+v", first, second)
	}
}

func TestResolveSectionOrdering(t *testing.T) {
	sections := []store.ReportProfileSection{
		{SectionKey: "glossary", Enabled: true, Position: 2},
		{SectionKey: "attack_chains", Enabled: true, Position: 0},
		{SectionKey: "residual_risks", Enabled: false, Position: 1},
		{SectionKey: "not_a_real_section", Enabled: true, Position: 0},
	}

	doc := Resolve(Input{
		Profile: store.ReportProfile{Name: "x"}, Sections: sections,
		Client: store.Client{}, Engagement: store.Engagement{},
	})

	want := []SectionKey{
		SectionCover, SectionEngagementInfo, SectionScopeMethodology, SectionFindingsMatrix, SectionFindingsDetail,
		SectionAttackChains, SectionGlossary, SectionConclusion,
	}
	if !reflect.DeepEqual(doc.Sections, want) {
		t.Fatalf("Sections = %v, want %v", doc.Sections, want)
	}
}

func TestResolveCoverIdentifiesEngagementAndAuthorizers(t *testing.T) {
	st := newTestStore(t)
	client := mustCreateClient(t, st)
	e := mustCreateEngagement(t, st, client.ID)
	asset := mustCreateAsset(t, st, e.ID, "app.example.com")
	contacts, err := st.ReplaceClientContacts(context.Background(), client.ID, []store.ClientContactInput{
		{Name: "Jane Doe", Role: "CISO", IsAuthorizer: true},
		{Name: "John Roe", Role: "IT support", IsAuthorizer: false},
	})
	if err != nil {
		t.Fatalf("ReplaceClientContacts: %v", err)
	}

	doc := Resolve(Input{
		Profile: store.ReportProfile{Name: "x"}, Client: client, Contacts: contacts, Engagement: e,
		Assets: []store.Asset{asset},
	})

	if doc.Cover.EngagementCode != e.Code || doc.Cover.EngagementTitle != e.Title {
		t.Fatalf("Cover engagement identity = %+v, want code %q title %q", doc.Cover, e.Code, e.Title)
	}
	if len(doc.Cover.SourceIPs) != 1 || doc.Cover.SourceIPs[0] != "203.0.113.10" {
		t.Fatalf("Cover.SourceIPs = %v", doc.Cover.SourceIPs)
	}
	if len(doc.Cover.Authorizers) != 1 || doc.Cover.Authorizers[0].Name != "Jane Doe" {
		t.Fatalf("Cover.Authorizers = %+v, want only Jane Doe", doc.Cover.Authorizers)
	}
	if len(doc.Cover.Assets) != 1 || doc.Cover.Assets[0].ID != asset.ID {
		t.Fatalf("Cover.Assets = %+v", doc.Cover.Assets)
	}
}

func TestResolveCoverageAnnexItemDetail(t *testing.T) {
	doc := Resolve(Input{
		Profile:  store.ReportProfile{Name: "x", CoverageDetail: domain.CoverageDetailItem},
		Sections: []store.ReportProfileSection{{SectionKey: "coverage_annex", Enabled: true}},
		Client:   store.Client{}, Engagement: store.Engagement{},
		Coverage: []store.Coverage{
			{CategoryID: "auth", TestCaseCode: "AUTH-01", Status: domain.CoverageTestedNoFinding},
			{CategoryID: "auth", TestCaseCode: "AUTH-02", Status: domain.CoverageTestedWithFinding},
		},
	})

	if len(doc.CoverageRows) != 2 {
		t.Fatalf("len(CoverageRows) = %d, want 2", len(doc.CoverageRows))
	}
	if doc.CoverageCategorySummaries != nil {
		t.Fatalf("CoverageCategorySummaries = %+v, want nil at item detail", doc.CoverageCategorySummaries)
	}
}

func TestResolveCoverageAnnexCategoryDetail(t *testing.T) {
	doc := Resolve(Input{
		Profile:  store.ReportProfile{Name: "x", CoverageDetail: domain.CoverageDetailCategory},
		Sections: []store.ReportProfileSection{{SectionKey: "coverage_annex", Enabled: true}},
		Client:   store.Client{}, Engagement: store.Engagement{},
		Coverage: []store.Coverage{
			{CategoryID: "auth", TestCaseCode: "AUTH-01", Status: domain.CoverageTestedNoFinding},
			{CategoryID: "auth", TestCaseCode: "AUTH-02", Status: domain.CoverageTestedWithFinding},
			{CategoryID: "injection", TestCaseCode: "INJ-01", Status: domain.CoverageNotTested},
		},
	})

	if doc.CoverageRows != nil {
		t.Fatalf("CoverageRows = %+v, want nil at category detail", doc.CoverageRows)
	}
	if len(doc.CoverageCategorySummaries) != 2 {
		t.Fatalf("len(CoverageCategorySummaries) = %d, want 2", len(doc.CoverageCategorySummaries))
	}
	auth := doc.CoverageCategorySummaries[0]
	wrong := auth.CategoryID != "auth" ||
		auth.StatusCounts["tested_no_finding"] != 1 || auth.StatusCounts["tested_with_finding"] != 1
	if wrong {
		t.Fatalf("auth summary = %+v", auth)
	}
}

func TestResolveCoverageAnnexNotPopulatedWhenSectionInactive(t *testing.T) {
	doc := Resolve(Input{
		Profile: store.ReportProfile{Name: "x", CoverageDetail: domain.CoverageDetailItem},
		Client:  store.Client{}, Engagement: store.Engagement{},
		Coverage: []store.Coverage{
			{CategoryID: "auth", TestCaseCode: "AUTH-01", Status: domain.CoverageTestedNoFinding},
		},
	})

	if doc.CoverageRows != nil {
		t.Fatalf("CoverageRows = %+v, want nil: coverage_annex section is not active", doc.CoverageRows)
	}
}

func strPtr(s string) *string { return &s }

func TestBuildVersionHistoryNumbersByPosition(t *testing.T) {
	got := buildVersionHistory([]store.ReleasedReportVersion{
		{ReleasedAt: "2026-07-01T10:00:00Z", AuthorDisplayName: "Alice", ReleaseNotes: "First release."},
		{ReleasedAt: "2026-07-15T10:00:00Z", AuthorDisplayName: "Bob", ReleaseNotes: ""},
	})
	want := []VersionEntry{
		{Date: "2026-07-01T10:00:00Z", Version: "v1", Author: "Alice", Notes: "First release."},
		{Date: "2026-07-15T10:00:00Z", Version: "v2", Author: "Bob", Notes: ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("buildVersionHistory(...) = %+v, want %+v", got, want)
	}
}

func TestBuildVersionHistoryNilWhenNeverReleased(t *testing.T) {
	if got := buildVersionHistory(nil); got != nil {
		t.Errorf("buildVersionHistory(nil) = %+v, want nil", got)
	}
}

// TestResolveCopiesImageResolutionThrough proves Resolve's own part of Part C3's contract: it
// copies CoverImageID/HeaderImageID/HeaderImagePosition straight from Input, doing no resolution of
// its own -- LoadInput's loadCoverAndHeaderImages already did that, the only layer that can actually
// read the files these ids name.
func TestResolveCopiesImageResolutionThrough(t *testing.T) {
	doc := Resolve(Input{
		Profile: store.ReportProfile{Name: "x"}, Client: store.Client{}, Engagement: store.Engagement{},
		CoverImageID: "report-cover-image", HeaderImageID: "report-header-image", HeaderImagePosition: "right",
	})
	if doc.CoverImageID != "report-cover-image" {
		t.Errorf("CoverImageID = %q, want report-cover-image", doc.CoverImageID)
	}
	if doc.HeaderImageID != "report-header-image" {
		t.Errorf("HeaderImageID = %q, want report-header-image", doc.HeaderImageID)
	}
	if doc.HeaderImagePosition != "right" {
		t.Errorf("HeaderImagePosition = %q, want right", doc.HeaderImagePosition)
	}
}

func TestResolveImageFieldsEmptyByDefault(t *testing.T) {
	doc := Resolve(Input{Profile: store.ReportProfile{Name: "x"}, Client: store.Client{}, Engagement: store.Engagement{}})
	if doc.CoverImageID != "" || doc.HeaderImageID != "" || doc.HeaderImagePosition != "" {
		t.Errorf("image fields = %+v, want all empty when the engagement never set an override and none was loaded",
			[]string{doc.CoverImageID, doc.HeaderImageID, doc.HeaderImagePosition})
	}
}

func TestResolveBuildsReleaseIdentifierFromReportIDAndGeneratedAt(t *testing.T) {
	doc := Resolve(Input{
		Profile: store.ReportProfile{Name: "x"}, Client: store.Client{},
		Engagement:        store.Engagement{Code: "2026-001"},
		ReportID:          "01M1HX2XX14XETV6DW1YSZYTKE",
		ReportGeneratedAt: "2026-09-02T17:00:00Z",
	})
	const want = "2026-001 / 01M1HX2XX14XETV6DW1YSZYTKE / 2026-09-02T17:00:00Z"
	if doc.ReleaseIdentifier != want {
		t.Errorf("ReleaseIdentifier = %q, want %q", doc.ReleaseIdentifier, want)
	}
}

func TestResolveReleaseIdentifierEmptyWithoutReportID(t *testing.T) {
	doc := Resolve(Input{
		Profile: store.ReportProfile{Name: "x"}, Client: store.Client{},
		Engagement: store.Engagement{Code: "2026-001"},
	})
	if doc.ReleaseIdentifier != "" {
		t.Errorf("ReleaseIdentifier = %q, want empty when Input.ReportID is empty (no persisted row to name)",
			doc.ReleaseIdentifier)
	}
}

func TestResolveCopiesReportNarrativeFields(t *testing.T) {
	doc := Resolve(Input{
		Profile: store.ReportProfile{Name: "x"},
		Client:  store.Client{},
		Engagement: store.Engagement{
			ReportOpeningTitle:   "Web Application Penetration Test Report",
			ReportOpeningText:    "This report presents the results of...",
			ConfidentialityText:  "This document is confidential.",
			ScopeLimitationsText: "Testing excluded the payment gateway.",
			TestTypeNotes:        "Grey-box testing with valid credentials.",
			ObjectiveText:        "Identify exploitable vulnerabilities.",
			LegalNotesText:       "Testing was authorized in writing.",
			ContactInfoText:      "Jane Doe <jane@example.com>",
		},
	})

	got := map[string]string{
		"ReportOpeningTitle":   doc.ReportOpeningTitle,
		"ReportOpeningText":    doc.ReportOpeningText,
		"ConfidentialityText":  doc.ConfidentialityText,
		"ScopeLimitationsText": doc.ScopeLimitationsText,
		"TestTypeNotes":        doc.TestTypeNotes,
		"ObjectiveText":        doc.ObjectiveText,
		"LegalNotesText":       doc.LegalNotesText,
		"ContactInfoText":      doc.ContactInfoText,
	}
	want := map[string]string{
		"ReportOpeningTitle":   "Web Application Penetration Test Report",
		"ReportOpeningText":    "This report presents the results of...",
		"ConfidentialityText":  "This document is confidential.",
		"ScopeLimitationsText": "Testing excluded the payment gateway.",
		"TestTypeNotes":        "Grey-box testing with valid credentials.",
		"ObjectiveText":        "Identify exploitable vulnerabilities.",
		"LegalNotesText":       "Testing was authorized in writing.",
		"ContactInfoText":      "Jane Doe <jane@example.com>",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("narrative fields = %+v, want %+v", got, want)
	}
}

func TestResolveReportNarrativeFieldsEmptyByDefault(t *testing.T) {
	doc := Resolve(Input{Profile: store.ReportProfile{Name: "x"}, Client: store.Client{}, Engagement: store.Engagement{}})

	fields := map[string]string{
		"ReportOpeningTitle":   doc.ReportOpeningTitle,
		"ReportOpeningText":    doc.ReportOpeningText,
		"ConfidentialityText":  doc.ConfidentialityText,
		"ScopeLimitationsText": doc.ScopeLimitationsText,
		"TestTypeNotes":        doc.TestTypeNotes,
		"ObjectiveText":        doc.ObjectiveText,
		"LegalNotesText":       doc.LegalNotesText,
		"ContactInfoText":      doc.ContactInfoText,
	}
	for name, v := range fields {
		if v != "" {
			t.Errorf("%s = %q, want empty when the engagement never set it", name, v)
		}
	}
}

// TestResolveNarrativeFieldsTwoStateModel is task 2a's own required proof for all nine narrative
// fields (the eight TestResolveCopiesReportNarrativeFields already covers, plus Conclusion), table-
// driven since this is exactly the "more than one decision path" case CLAUDE.md's own testing rule
// names: an empty engagement field inherits the installation's own default; a non-empty engagement
// field always wins, even over a default that is also set; both empty resolves empty, so a writer's
// own truthiness gate (html.go, markdown.go -- unchanged by this task) never shows that section; and,
// the regression case, an engagement value with no installation default set at all resolves to
// exactly that value, the same as every report generated before migrations/0016 existed.
func TestResolveNarrativeFieldsTwoStateModel(t *testing.T) {
	tests := []struct {
		name                string
		engagementValue     string
		installationDefault string
		want                string
	}{
		{
			"engagement empty, default set: inherits the default",
			"", "installation default text", "installation default text",
		},
		{
			"engagement set, default also set: engagement overrides",
			"engagement text", "installation default text", "engagement text",
		},
		{"both empty: resolves empty", "", "", ""},
		{"engagement set, no default at all: unchanged regression", "engagement text", "", "engagement text"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Resolve(Input{
				Profile: store.ReportProfile{Name: "x"},
				Engagement: store.Engagement{
					ReportOpeningTitle: tt.engagementValue, ReportOpeningText: tt.engagementValue,
					ConfidentialityText: tt.engagementValue, ScopeLimitationsText: tt.engagementValue,
					TestTypeNotes: tt.engagementValue, ObjectiveText: tt.engagementValue,
					LegalNotesText: tt.engagementValue, ContactInfoText: tt.engagementValue,
					ConclusionText: tt.engagementValue,
				},
				Installation: store.InstallationSettings{
					DefaultReportOpeningTitle: tt.installationDefault, DefaultReportOpeningText: tt.installationDefault,
					DefaultConfidentialityText:  tt.installationDefault,
					DefaultScopeLimitationsText: tt.installationDefault,
					DefaultTestTypeNotes:        tt.installationDefault,
					DefaultObjectiveText:        tt.installationDefault,
					DefaultLegalNotesText:       tt.installationDefault,
					DefaultContactInfoText:      tt.installationDefault,
					DefaultConclusionText:       tt.installationDefault,
				},
			})

			got := map[string]string{
				"ReportOpeningTitle": doc.ReportOpeningTitle, "ReportOpeningText": doc.ReportOpeningText,
				"ConfidentialityText": doc.ConfidentialityText, "ScopeLimitationsText": doc.ScopeLimitationsText,
				"TestTypeNotes": doc.TestTypeNotes, "ObjectiveText": doc.ObjectiveText,
				"LegalNotesText": doc.LegalNotesText, "ContactInfoText": doc.ContactInfoText,
				"Conclusion": doc.Conclusion,
			}
			for field, v := range got {
				if v != tt.want {
					t.Errorf("%s = %q, want %q", field, v, tt.want)
				}
			}
		})
	}
}

func TestBuildScopeWindowSentence(t *testing.T) {
	cases := []struct {
		name        string
		start, end  *string
		wantEmpty   bool
		wantEnglish string
	}{
		{"both dates, RFC3339", strPtr("2026-07-01T09:00:00Z"), strPtr("2026-07-29T18:00:00Z"), false,
			"Between July 1, 2026 and July 29, 2026, security testing procedures were carried out under the scope described below."},
		{"both dates, datetime-local", strPtr("2026-07-01T09:00"), strPtr("2026-07-29T18:00"), false,
			"Between July 1, 2026 and July 29, 2026, security testing procedures were carried out under the scope described below."},
		{"start missing", nil, strPtr("2026-07-29T18:00:00Z"), true, ""},
		{"end missing", strPtr("2026-07-01T09:00:00Z"), nil, true, ""},
		{"both empty strings", strPtr(""), strPtr(""), true, ""},
		{"start unparseable", strPtr("not-a-date"), strPtr("2026-07-29T18:00:00Z"), true, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := buildScopeWindowSentence(c.start, c.end, enLabels)
			if c.wantEmpty {
				if got != "" {
					t.Errorf("buildScopeWindowSentence(...) = %q, want empty", got)
				}
				return
			}
			if got != c.wantEnglish {
				t.Errorf("buildScopeWindowSentence(...) = %q, want %q", got, c.wantEnglish)
			}
		})
	}
}

func TestBuildScopeWindowSentencePortuguese(t *testing.T) {
	got := buildScopeWindowSentence(strPtr("2026-07-01T09:00:00Z"), strPtr("2026-07-29T18:00:00Z"), ptBRLabels)
	want := "Entre os dias 01 de julho de 2026 e 29 de julho de 2026, foram executados os procedimentos de teste de segurança descritos no escopo abaixo."
	if got != want {
		t.Errorf("buildScopeWindowSentence(...) = %q, want %q", got, want)
	}
}

func TestBuildFindingsSummary(t *testing.T) {
	adjusted := "critical"
	groups := []AssetGroup{
		{Matrix: []MatrixRow{
			{Severity: "critical", VerificationStatus: "open"},
			{Severity: "high", SeverityAdjusted: &adjusted, VerificationStatus: "fixed"},
			{Severity: "high", VerificationStatus: "open"},
			{Severity: "medium", VerificationStatus: "open"},
		}},
	}

	intro, rows := buildFindingsSummary(groups, enLabels)
	wantIntro := "4 findings were identified, distributed across severities:"
	if intro != wantIntro {
		t.Errorf("buildFindingsSummary(...) intro = %q, want %q", intro, wantIntro)
	}
	// The adjusted row counts at its destination (critical), and it lands on its own line because it
	// ended in another verification state than the critical finding beside it.
	wantRows := []FindingsSummaryRow{
		{Severity: "Critical", Count: 1, Verification: "Open"},
		{Severity: "Critical", Count: 1, Verification: "Fixed"},
		{Severity: "High", Count: 1, Verification: "Open"},
		{Severity: "Medium", Count: 1, Verification: "Open"},
	}
	if !reflect.DeepEqual(rows, wantRows) {
		t.Errorf("buildFindingsSummary(...) rows = %+v, want %+v", rows, wantRows)
	}
}

func TestBuildFindingsSummarySingular(t *testing.T) {
	groups := []AssetGroup{{Matrix: []MatrixRow{{Severity: "critical", VerificationStatus: "open"}}}}

	intro, rows := buildFindingsSummary(groups, enLabels)
	wantIntro := "1 finding was identified, distributed across severities:"
	if intro != wantIntro {
		t.Errorf("buildFindingsSummary(...) intro = %q, want %q", intro, wantIntro)
	}
	wantRows := []FindingsSummaryRow{{Severity: "Critical", Count: 1, Verification: "Open"}}
	if !reflect.DeepEqual(rows, wantRows) {
		t.Errorf("buildFindingsSummary(...) rows = %+v, want %+v", rows, wantRows)
	}

	introPT, rowsPT := buildFindingsSummary(groups, ptBRLabels)
	wantIntroPT := "Foi identificado 1 achado, distribuído entre as severidades:"
	if introPT != wantIntroPT {
		t.Errorf("buildFindingsSummary(...) intro = %q, want %q", introPT, wantIntroPT)
	}
	wantRowsPT := []FindingsSummaryRow{
		{Severity: "Crítica", Count: 1, Verification: ptBRLabels.VerificationLabel("open")},
	}
	if !reflect.DeepEqual(rowsPT, wantRowsPT) {
		t.Errorf("buildFindingsSummary(...) rows = %+v, want %+v", rowsPT, wantRowsPT)
	}
}

func TestBuildFindingsSummaryEmptyWhenNoFindings(t *testing.T) {
	intro, counts := buildFindingsSummary(nil, enLabels)
	if intro != "" || counts != nil {
		t.Errorf("buildFindingsSummary(nil, ...) = %q, %+v, want empty", intro, counts)
	}
	intro, counts = buildFindingsSummary([]AssetGroup{{}}, enLabels)
	if intro != "" || counts != nil {
		t.Errorf("buildFindingsSummary(empty group, ...) = %q, %+v, want empty", intro, counts)
	}
}

// TestBuildNISTControlsTextAffirmsHighConfidenceAndSoftensConditional is task COMPLIANCE-NIST-SLICE
// section 3's own required proof: a direct/mitigates, high-confidence link is stated as related,
// full stop; a conditional link is never stated with that same firmness, and names its own condition
// instead of a generic hedge -- "relacionar, não certificar" applied to the wording itself, not just
// the data.
func TestBuildNISTControlsTextAffirmsHighConfidenceAndSoftensConditional(t *testing.T) {
	controls := []compliance.ComposedControl{
		{ControlID: "IA-2(8)", Relation: "mitigates", Confidence: "high"},
		{ControlID: "SI-10(6)", Relation: "mitigates", Confidence: "high"},
		{
			ControlID: "SC-13", Relation: "mitigates", Confidence: "conditional",
			Condition: "when encryption serves a security purpose",
		},
	}

	gotEN := buildNISTControlsText(controls, enLabels)
	if !strings.Contains(gotEN, "Related NIST 800-53 controls: IA-2(8), SI-10(6).") {
		t.Errorf("en text = %q, want the affirmed sentence naming both high-confidence controls", gotEN)
	}
	if !strings.Contains(gotEN, "Conditionally related to SC-13 (when encryption serves a security purpose).") {
		t.Errorf("en text = %q, want the conditional sentence naming SC-13 and its own condition", gotEN)
	}
	if strings.Contains(gotEN, "Related NIST 800-53 controls: IA-2(8), SI-10(6), SC-13") {
		t.Errorf("en text = %q, the conditional control must never join the affirmed list", gotEN)
	}

	gotPT := buildNISTControlsText(controls, ptBRLabels)
	if !strings.Contains(gotPT, "Controles NIST 800-53 relacionados: IA-2(8), SI-10(6).") {
		t.Errorf("pt-BR text = %q, want the affirmed sentence naming both high-confidence controls", gotPT)
	}
	if !strings.Contains(gotPT, "Relacionado condicionalmente a SC-13 (when encryption serves a security purpose).") {
		t.Errorf("pt-BR text = %q, want the conditional sentence naming SC-13 and its own condition", gotPT)
	}
}

// TestBuildNISTControlsTextOnlyConditionalHasNoAffirmedSentence guards the other half: a finding
// whose only derived control is conditional must never render the affirmed lead sentence with
// nothing in it.
func TestBuildNISTControlsTextOnlyConditionalHasNoAffirmedSentence(t *testing.T) {
	got := buildNISTControlsText([]compliance.ComposedControl{
		{ControlID: "SI-7", Relation: "supports", Confidence: "conditional", Condition: "when data authenticity matters"},
	}, enLabels)
	if strings.Contains(got, "Related NIST 800-53 controls:") {
		t.Errorf("text = %q, want no affirmed sentence when every derived control is conditional", got)
	}
	if !strings.Contains(got, "Conditionally related to SI-7 (when data authenticity matters).") {
		t.Errorf("text = %q, want the conditional sentence", got)
	}
}

func TestBuildNISTControlsTextEmptyWhenNothingDerived(t *testing.T) {
	if got := buildNISTControlsText(nil, enLabels); got != "" {
		t.Errorf("buildNISTControlsText(nil, ...) = %q, want empty", got)
	}
}

// TestBuildNISTProvenance is task COMPLIANCE-NIST-SLICE section 3's own required proof, extended by
// task COMPLIANCE-PROVENANCE-LICENSE to a third axis: the report's NIST controls line always carries
// all three of where it came from -- the NIST revision, the crosswalk's own citable version, and the
// CWE version the crosswalk's own mappings were built against -- and never a partial citation: a
// caller that supplies only two of the three axes gets an empty line, not a line silently missing
// one of them.
func TestBuildNISTProvenance(t *testing.T) {
	tests := []struct {
		name                                       string
		nistRevision, crosswalkVersion, cweVersion string
		labels                                     Labels
		want                                       string
	}{
		{
			name: "all three axes present, en", nistRevision: "5", crosswalkVersion: "1.0", cweVersion: "4.20",
			labels: enLabels, want: "NIST 800-53 rev5, PEART crosswalk v1.0, CWE 4.20",
		},
		{
			name: "all three axes present, pt-BR", nistRevision: "5", crosswalkVersion: "1.0", cweVersion: "4.20",
			labels: ptBRLabels, want: "NIST 800-53 rev5, crosswalk PEART v1.0, CWE 4.20",
		},
		{
			name: "empty NIST revision omits the whole line", crosswalkVersion: "1.0", cweVersion: "4.20",
			labels: enLabels, want: "",
		},
		{
			name: "empty crosswalk version omits the whole line", nistRevision: "5", cweVersion: "4.20",
			labels: enLabels, want: "",
		},
		{
			name:         "empty CWE version omits the whole line -- the third axis is not optional",
			nistRevision: "5", crosswalkVersion: "1.0", labels: enLabels, want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildNISTProvenance(tt.nistRevision, tt.crosswalkVersion, tt.cweVersion, tt.labels)
			if got != tt.want {
				t.Errorf("buildNISTProvenance(%q, %q, %q, ...) = %q, want %q",
					tt.nistRevision, tt.crosswalkVersion, tt.cweVersion, got, tt.want)
			}
			if tt.want != "" {
				for _, axis := range []string{tt.nistRevision, tt.crosswalkVersion, tt.cweVersion} {
					if !strings.Contains(got, axis) {
						t.Errorf("buildNISTProvenance(...) = %q, missing axis %q", got, axis)
					}
				}
			}
		})
	}
}

// TestBuildPrivacyArticlesTextAffirmsHighConfidenceAndSoftensConditional is task PRIVACY-CROSSWALK's
// own required proof, buildNISTControlsText's own counterpart: a high-confidence article is stated as
// a potential nexus, full stop; a conditional one is never stated with that same firmness, and names
// its own condition. Every sentence names framework's own law throughout one call -- "nexo
// potencial," never "relacionado" the way a NIST mitigates/supports link is, since a privacy nexus
// carries no relation at all.
func TestBuildPrivacyArticlesTextAffirmsHighConfidenceAndSoftensConditional(t *testing.T) {
	controls := []compliance.ComposedControl{
		{Framework: "LGPD", ControlID: "Art. 6, VII", Confidence: "high"},
		{Framework: "LGPD", ControlID: "Art. 46", Confidence: "high"},
		{
			Framework: "LGPD", ControlID: "Art. 48", Confidence: "conditional",
			Condition: "quando o alvo contém dado pessoal",
		},
	}

	gotEN := buildPrivacyArticlesText(compliance.FrameworkLGPD, controls, enLabels)
	if !strings.Contains(gotEN, "Potential nexus with Art. 6, VII, Art. 46 under LGPD.") {
		t.Errorf("en text = %q, want the affirmed sentence naming both high-confidence articles", gotEN)
	}
	if !strings.Contains(gotEN, "Conditional nexus with Art. 48 under LGPD (quando o alvo contém dado pessoal).") {
		t.Errorf("en text = %q, want the conditional sentence naming Art. 48 and its own condition", gotEN)
	}

	gotPT := buildPrivacyArticlesText(compliance.FrameworkLGPD, controls, ptBRLabels)
	if !strings.Contains(gotPT, "Nexo potencial com Art. 6, VII, Art. 46 da LGPD.") {
		t.Errorf("pt-BR text = %q, want the affirmed sentence naming both high-confidence articles", gotPT)
	}
	if !strings.Contains(gotPT, "Nexo condicional com Art. 48 da LGPD (quando o alvo contém dado pessoal).") {
		t.Errorf("pt-BR text = %q, want the conditional sentence naming Art. 48 and its own condition", gotPT)
	}

	gdprPT := buildPrivacyArticlesText(compliance.FrameworkGDPR,
		[]compliance.ComposedControl{{Framework: "GDPR", ControlID: "Art. 32", Confidence: "high"}}, ptBRLabels)
	if !strings.Contains(gdprPT, "Nexo potencial com Art. 32 do GDPR.") {
		t.Errorf("pt-BR GDPR text = %q, want the gendered \"do GDPR\" connector, not \"da GDPR\"", gdprPT)
	}
}

func TestBuildPrivacyArticlesTextEmptyWhenNothingDerived(t *testing.T) {
	if got := buildPrivacyArticlesText(compliance.FrameworkLGPD, nil, enLabels); got != "" {
		t.Errorf("buildPrivacyArticlesText(LGPD, nil, ...) = %q, want empty", got)
	}
}

// TestBuildPrivacyProvenance is buildNISTProvenance's own counterpart, one axis fewer (privacy has no
// revision axis) and a law reference resolved by framework rather than supplied by the caller: the
// same "no partial citation" rule applies, an empty crosswalk or CWE version omits the whole line.
func TestBuildPrivacyProvenance(t *testing.T) {
	tests := []struct {
		name                         string
		framework                    string
		crosswalkVersion, cweVersion string
		want                         string
	}{
		{
			name: "LGPD, all axes present", framework: compliance.FrameworkLGPD,
			crosswalkVersion: "1.0", cweVersion: "4.20",
			want: "Lei 13.709/2018, PEART crosswalk v1.0, CWE 4.20",
		},
		{
			name: "GDPR, all axes present", framework: compliance.FrameworkGDPR,
			crosswalkVersion: "1.0", cweVersion: "4.20",
			want: "Regulamento (UE) 2016/679, PEART crosswalk v1.0, CWE 4.20",
		},
		{
			name: "empty crosswalk version omits the whole line", framework: compliance.FrameworkLGPD,
			cweVersion: "4.20", want: "",
		},
		{
			name: "empty CWE version omits the whole line", framework: compliance.FrameworkLGPD,
			crosswalkVersion: "1.0", want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildPrivacyProvenance(tt.framework, tt.crosswalkVersion, tt.cweVersion, enLabels)
			if got != tt.want {
				t.Errorf("buildPrivacyProvenance(%q, %q, %q, ...) = %q, want %q",
					tt.framework, tt.crosswalkVersion, tt.cweVersion, got, tt.want)
			}
		})
	}
}

// TestNISTProvenanceReachesBothWriters is task COMPLIANCE-PROVENANCE-LICENSE's own required
// end-to-end proof, one layer above TestBuildNISTProvenance's unit coverage and
// TestGenerateHTMLRendersNISTControlsLine/TestGenerateMarkdownRendersNISTControlsLine's own
// verbatim-echo coverage: a provenance string actually built by buildNISTProvenance (never
// hand-typed) reaches the real output of BOTH writers with all three axes present, and dropping any
// single axis (buildNISTProvenance's own empty-string contract) reaches both writers as an empty
// provenance line -- never one silently missing just one axis. Both writers render whatever
// RenderedComplianceBlock.Provenance holds unconditionally whenever ControlsText is non-empty (they
// do not themselves re-derive or gate on provenance completeness, only model.go's buildFindingDetail
// does, by computing both together from the same finding), so this exercises exactly the writers'
// own contract: pass through mode is the FindingDetail's, not the templates'.
func TestNISTProvenanceReachesBothWriters(t *testing.T) {
	row := MatrixRow{DisplayID: "2026-001-01", Title: "Weak transport", Class: "vulnerability", Severity: "medium"}

	tests := []struct {
		name                                       string
		nistRevision, crosswalkVersion, cweVersion string
		wantAxes                                   []string
	}{
		{
			name: "all three axes present", nistRevision: "5", crosswalkVersion: "1.0", cweVersion: "4.20",
			wantAxes: []string{"5", "1.0", "4.20"},
		},
		{name: "missing CWE version yields an empty provenance line", nistRevision: "5", crosswalkVersion: "1.0"},
		{name: "missing crosswalk version yields an empty provenance line", nistRevision: "5", cweVersion: "4.20"},
		{name: "missing NIST revision yields an empty provenance line", crosswalkVersion: "1.0", cweVersion: "4.20"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provenance := buildNISTProvenance(tt.nistRevision, tt.crosswalkVersion, tt.cweVersion, enLabels)
			detail := FindingDetail{
				MatrixRow: row,
				ComplianceBlocks: []RenderedComplianceBlock{{
					Framework: "NIST-800-53", ControlsText: "Related NIST 800-53 controls: SC-8.", Provenance: provenance,
				}},
			}
			doc := Document{
				Sections:     []SectionKey{SectionFindingsMatrix, SectionFindingsDetail},
				GroupByAsset: false,
				AssetGroups:  []AssetGroup{{Matrix: []MatrixRow{row}, Details: []FindingDetail{detail}}},
			}

			htmlOut, err := GenerateHTML(doc, nil)
			if err != nil {
				t.Fatalf("GenerateHTML: %v", err)
			}
			mdOut, err := GenerateMarkdown(doc)
			if err != nil {
				t.Fatalf("GenerateMarkdown: %v", err)
			}

			// A missing axis composes an empty provenance line, and an empty line is no line: the
			// section does not appear at all, in either writer. It used to render as an empty span
			// and an empty pair of asterisks inside the finding, which is a heading over nothing
			// once the provenance became a section of its own (task FINDING-BLOCK-READS-AS-ONE).
			if len(tt.wantAxes) == 0 {
				if strings.Contains(htmlOut, `id="compliance-provenance"`) {
					t.Errorf("HTML output has a provenance section with a missing axis:\n%s", htmlOut)
				}
				if strings.Contains(mdOut, "## Provenance of the compliance mappings") {
					t.Errorf("Markdown output has a provenance section with a missing axis:\n%s", mdOut)
				}
				return
			}
			for _, axis := range tt.wantAxes {
				if !strings.Contains(htmlOut, axis) {
					t.Errorf("HTML output missing axis %q:\n%s", axis, htmlOut)
				}
				if !strings.Contains(mdOut, axis) {
					t.Errorf("Markdown output missing axis %q:\n%s", axis, mdOut)
				}
			}
		})
	}
}

// TestResolveRendersNISTControlsWithProvenance is the full Resolve()-level proof, one layer above
// buildNISTControlsText/buildNISTProvenance's own unit coverage: a finding whose ResolvedFinding
// already carries a derived direct/high control and a conditional one produces both the affirmed
// wording and the conditional-with-its-own-condition wording in the resolved FindingDetail, and the
// crosswalk's own provenance travels alongside it -- exactly what html.go and markdown.go render
// verbatim.
func TestResolveRendersNISTControlsWithProvenance(t *testing.T) {
	in := Input{
		Profile:    store.ReportProfile{Name: "Test"},
		Engagement: store.Engagement{ReportLocale: "en"},
		Assets:     []store.Asset{{ID: "asset-1", Name: "Website"}},
		ComplianceProvenance: map[string]store.FrameworkProvenance{
			"NIST-800-53": {CrosswalkVersion: "1.0", NISTRevision: "5", CWEVersion: "4.20"},
		},
		Findings: []ResolvedFinding{
			{
				Snapshot: domain.FindingSnapshot{
					DisplayID: "F-1", Title: "Weak transport", Class: domain.FindingClassVulnerability,
					Severity: domain.SeverityMedium, AssetID: "asset-1",
					ExecutiveSummary: "x", TechnicalDescription: "x", Recommendation: "x",
				},
				ComplianceBlocks: []FindingComplianceBlock{{
					Framework: "NIST-800-53",
					Controls: []compliance.ComposedControl{
						{ControlID: "SC-8", Relation: "mitigates", Confidence: "high"},
						{
							ControlID: "SC-13", Relation: "mitigates", Confidence: "conditional",
							Condition: "when encryption serves a security purpose",
						},
					},
				}},
			},
		},
	}

	doc := Resolve(in)
	if len(doc.AssetGroups) != 1 || len(doc.AssetGroups[0].Details) != 1 {
		t.Fatalf("AssetGroups = %+v, want exactly one group with one detail", doc.AssetGroups)
	}
	d := doc.AssetGroups[0].Details[0]
	if len(d.ComplianceBlocks) != 1 {
		t.Fatalf("ComplianceBlocks = %+v, want exactly one block", d.ComplianceBlocks)
	}
	block := d.ComplianceBlocks[0]
	if block.Framework != "NIST-800-53" {
		t.Errorf("Framework = %q, want NIST-800-53", block.Framework)
	}

	if !strings.Contains(block.ControlsText, "Related NIST 800-53 controls: SC-8.") {
		t.Errorf("ControlsText = %q, want the affirmed sentence naming SC-8", block.ControlsText)
	}
	wantConditional := "Conditionally related to SC-13 (when encryption serves a security purpose)."
	if !strings.Contains(block.ControlsText, wantConditional) {
		t.Errorf("ControlsText = %q, want the conditional sentence naming SC-13", block.ControlsText)
	}
	if block.Provenance != "NIST 800-53 rev5, PEART crosswalk v1.0, CWE 4.20" {
		t.Errorf("Provenance = %q, want the crosswalk's own citable source, all three axes", block.Provenance)
	}
}

// TestResolveOmitsNISTControlsWhenNoneDerived guards the honest-blank case at the Resolve() layer: a
// finding whose CWEs the crosswalk has nothing for must render no compliance block at all, not an
// empty one.
func TestResolveOmitsNISTControlsWhenNoneDerived(t *testing.T) {
	in := Input{
		Profile:    store.ReportProfile{Name: "Test"},
		Engagement: store.Engagement{ReportLocale: "en"},
		Assets:     []store.Asset{{ID: "asset-1", Name: "Website"}},
		Findings: []ResolvedFinding{
			{
				Snapshot: domain.FindingSnapshot{
					DisplayID: "F-1", Title: "Clickjacking", Class: domain.FindingClassVulnerability,
					Severity: domain.SeverityLow, AssetID: "asset-1",
					ExecutiveSummary: "x", TechnicalDescription: "x", Recommendation: "x",
				},
				// A NIST block with no controls -- CWE-1021 (clickjacking) is one of the crosswalk's
				// own deliberate blanks -- the same shape LoadInput's own per-framework loop always
				// produces for an enabled framework that composed nothing.
				ComplianceBlocks: []FindingComplianceBlock{{Framework: "NIST-800-53"}},
			},
		},
	}

	doc := Resolve(in)
	d := doc.AssetGroups[0].Details[0]
	if len(d.ComplianceBlocks) != 0 {
		t.Errorf("ComplianceBlocks = %+v, want none when nothing was derived", d.ComplianceBlocks)
	}
	if doc.PrivacyNoticeActive {
		t.Error("PrivacyNoticeActive = true, want false: {NIST} alone must never trigger the privacy notice")
	}
}

// TestResolveActivatesPrivacyNoticeWhenAnyPrivacyBlockRenders is task PRIVACY-CROSSWALK item 7's own
// required proof: a finding with at least one non-empty LGPD or GDPR compliance block turns on the
// once-per-document privacy notice, copying compliance.PrivacyReadingCaveat and
// compliance.PrivacyCrosswalkLimitations verbatim -- the DPO's own homologation condition, "renderizou
// bloco de privacidade -> imprime os dois textos."
func TestResolveActivatesPrivacyNoticeWhenAnyPrivacyBlockRenders(t *testing.T) {
	in := Input{
		Profile:    store.ReportProfile{Name: "Test"},
		Engagement: store.Engagement{ReportLocale: "en"},
		Assets:     []store.Asset{{ID: "asset-1", Name: "Website"}},
		ComplianceProvenance: map[string]store.FrameworkProvenance{
			compliance.FrameworkLGPD: {CrosswalkVersion: "1.0", CWEVersion: "4.20"},
		},
		Findings: []ResolvedFinding{
			{
				Snapshot: domain.FindingSnapshot{
					DisplayID: "F-1", Title: "Weak transport", Class: domain.FindingClassVulnerability,
					Severity: domain.SeverityMedium, AssetID: "asset-1",
					ExecutiveSummary: "x", TechnicalDescription: "x", Recommendation: "x",
				},
				ComplianceBlocks: []FindingComplianceBlock{{
					Framework: compliance.FrameworkLGPD,
					Controls:  []compliance.ComposedControl{{Framework: "LGPD", ControlID: "Art. 46", Confidence: "high"}},
				}},
			},
		},
	}

	doc := Resolve(in)
	if !doc.PrivacyNoticeActive {
		t.Fatal("PrivacyNoticeActive = false, want true: a finding rendered a non-empty LGPD block")
	}
	if doc.PrivacyCaveatText != compliance.PrivacyReadingCaveat {
		t.Errorf("PrivacyCaveatText = %q, want compliance.PrivacyReadingCaveat verbatim", doc.PrivacyCaveatText)
	}
	if doc.PrivacyLimitationsText != compliance.PrivacyCrosswalkLimitations {
		t.Errorf(
			"PrivacyLimitationsText = %q, want compliance.PrivacyCrosswalkLimitations verbatim", doc.PrivacyLimitationsText,
		)
	}
}

// TestResolveOmitsPrivacyNoticeWhenFrameworkEnabledButNothingDerived is the privacy honest-blank
// case's own Resolve()-level proof, mirroring TestResolveOmitsNISTControlsWhenNoneDerived: an LGPD
// block with zero composed controls -- LoadInput's own shape for an enabled framework that derived
// nothing for this finding -- must neither render a compliance block nor turn on the privacy notice.
func TestResolveOmitsPrivacyNoticeWhenFrameworkEnabledButNothingDerived(t *testing.T) {
	in := Input{
		Profile:    store.ReportProfile{Name: "Test"},
		Engagement: store.Engagement{ReportLocale: "en"},
		Assets:     []store.Asset{{ID: "asset-1", Name: "Website"}},
		Findings: []ResolvedFinding{
			{
				Snapshot: domain.FindingSnapshot{
					DisplayID: "F-1", Title: "Open redirect", Class: domain.FindingClassVulnerability,
					Severity: domain.SeverityLow, AssetID: "asset-1",
					ExecutiveSummary: "x", TechnicalDescription: "x", Recommendation: "x",
				},
				ComplianceBlocks: []FindingComplianceBlock{{Framework: compliance.FrameworkLGPD}},
			},
		},
	}

	doc := Resolve(in)
	d := doc.AssetGroups[0].Details[0]
	if len(d.ComplianceBlocks) != 0 {
		t.Errorf("ComplianceBlocks = %+v, want none when the LGPD block derived nothing", d.ComplianceBlocks)
	}
	if doc.PrivacyNoticeActive {
		t.Error("PrivacyNoticeActive = true, want false: an enabled-but-empty LGPD block must not trigger the notice")
	}
	if doc.PrivacyCaveatText != "" || doc.PrivacyLimitationsText != "" {
		t.Errorf(
			"PrivacyCaveatText/PrivacyLimitationsText = %q/%q, want both empty",
			doc.PrivacyCaveatText, doc.PrivacyLimitationsText,
		)
	}
}
