// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// DemoData is what seedDemo creates: one client, one engagement (with the demo pentester assigned as
// a member, so pentester-scoped visibility has something real to allow), one asset, and one finding
// per Severity -- five, in every severity a future page needs to render distinguishably (task 8.4's
// own severity badge). A future task that needs more (a retest, evidence, a released report) extends
// this seed rather than building its own from scratch, the same way every other fixture in this
// codebase grows.
type DemoData struct {
	Admin        DemoUser
	Pentester    DemoUser
	ClientID     string
	EngagementID string
	AssetID      string
	// FindingID maps each of Severity's five values to a real finding of that severity, so a test
	// reaches one directly instead of paging through a list to find it.
	FindingID map[domain.Severity]string
}

// demoSeverities is every Severity value, in the fixed order docs/security.md and tokens.css both
// already commit to.
var demoSeverities = []domain.Severity{
	domain.SeverityCritical, domain.SeverityHigh, domain.SeverityMedium, domain.SeverityLow, domain.SeverityInfo,
}

// seedDemo populates a freshly migrated database with the demonstration data task 8.5 asks App to
// boot with: two demo logins and enough real content that a browser test can immediately click
// through actual pages instead of starting from an empty installation.
func seedDemo(ctx context.Context, st *store.Store) (DemoData, error) {
	admin, err := createDemoUser(ctx, st, "admin@webtest.peart.invalid", "Administradora de demonstração", domain.UserRoleAdmin)
	if err != nil {
		return DemoData{}, fmt.Errorf("webtest: seed admin: %w", err)
	}
	pentester, err := createDemoUser(ctx, st, "pentester@webtest.peart.invalid", "Pentester de demonstração", domain.UserRolePentester)
	if err != nil {
		return DemoData{}, fmt.Errorf("webtest: seed pentester: %w", err)
	}

	client, err := st.CreateClient(ctx, store.ClientInput{
		LegalName: "Acme Consultoria Ltda.", DisplayName: "Acme", IsActive: true,
	})
	if err != nil {
		return DemoData{}, fmt.Errorf("webtest: seed client: %w", err)
	}

	engagement, err := st.CreateEngagement(ctx, store.EngagementInput{
		ClientID: client.ID, Title: "Teste de intrusão de demonstração",
		Status: domain.EngagementInProgress, Timezone: "America/Sao_Paulo", ReportLocale: "pt-BR",
	})
	if err != nil {
		return DemoData{}, fmt.Errorf("webtest: seed engagement: %w", err)
	}

	// Membership is what scopes a pentester's visibility (docs/security.md section 3.4): without
	// this, the demo pentester login could see nothing this seed just created.
	if _, err := st.SetEngagementMembers(ctx, engagement.ID, []string{pentester.UserID}, nil); err != nil {
		return DemoData{}, fmt.Errorf("webtest: assign demo engagement member: %w", err)
	}

	asset, err := st.CreateAsset(ctx, engagement.ID, store.AssetInput{
		Name: "Aplicação web principal", Kind: domain.AssetKindWebApp, TestType: domain.TestTypeGrayBox,
	})
	if err != nil {
		return DemoData{}, fmt.Errorf("webtest: seed asset: %w", err)
	}

	findingID := make(map[domain.Severity]string, len(demoSeverities))
	for _, severity := range demoSeverities {
		f, err := st.CreateFinding(ctx, engagement.ID, store.FindingInput{
			AssetID:              asset.ID,
			Title:                fmt.Sprintf("Achado de demonstração — %s", severity),
			Class:                domain.FindingClassVulnerability,
			Severity:             severity,
			Disposition:          domain.DispositionNone,
			ExecutiveSummary:     "Resumo executivo de demonstração.",
			TechnicalDescription: "Descrição técnica de demonstração.",
			Recommendation:       "Recomendação de demonstração.",
		}, &admin.UserID)
		if err != nil {
			return DemoData{}, fmt.Errorf("webtest: seed finding (%s): %w", severity, err)
		}
		findingID[severity] = f.ID
	}

	return DemoData{
		Admin: admin, Pentester: pentester,
		ClientID: client.ID, EngagementID: engagement.ID, AssetID: asset.ID, FindingID: findingID,
	}, nil
}
