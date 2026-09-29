// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"context"
	"database/sql"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"time"

	"bytes"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// Tenant is one client's full, real footprint: a real portal account that can log in through the
// real form, a second TOTP-enabled account for the one test that exercises that step, an
// engagement with one published finding (evidence rendition, one retest with its own evidence) and
// one draft finding never published, and one released and one unreleased report -- enough real
// content for every one of docs/ux-flows.md section 9's six steps to have something to click
// through, and enough for TestPortalCrossTenant404s (portal_test.go) to try reaching every one of
// a second tenant's identifiers.
type Tenant struct {
	ClientID           string
	Email, Password    string
	TOTPEmail          string
	TOTPPassword       string
	TOTPSecret         []byte
	EngagementID       string
	PublishedFindingID string
	DraftFindingID     string
	RenditionID        string
	ReleasedReportID   string
	UnreleasedReportID string
}

// DemoData is what seedDemo creates: two independent tenants, so a cross-tenant test has a real
// second client to try reaching, the same shape internal/portal/isolation_test.go's own buildTenant
// already proved out at the service layer -- this is that same fixture, one layer up, reachable
// over real HTTP through a real browser.
type DemoData struct {
	TenantA Tenant
	TenantB Tenant
}

func seedDemo(ctx context.Context, st *store.Store, db *sql.DB, renditionRoot, reportRoot string) (DemoData, error) {
	a, err := buildTenant(ctx, st, db, renditionRoot, reportRoot, "acme")
	if err != nil {
		return DemoData{}, fmt.Errorf("portaltest: seed tenant acme: %w", err)
	}
	b, err := buildTenant(ctx, st, db, renditionRoot, reportRoot, "beta")
	if err != nil {
		return DemoData{}, fmt.Errorf("portaltest: seed tenant beta: %w", err)
	}
	return DemoData{TenantA: a, TenantB: b}, nil
}

func buildTenant(ctx context.Context, st *store.Store, db *sql.DB, renditionRoot, reportRoot, label string) (Tenant, error) {
	client, err := st.CreateClient(ctx, store.ClientInput{
		LegalName: label + " Consultoria Ltda.", DisplayName: label, IsActive: true,
	})
	if err != nil {
		return Tenant{}, fmt.Errorf("create client: %w", err)
	}

	email := label + "@example.com"
	password := "correct horse battery staple " + label
	userID := "portal-user-" + label
	totpEmail := "totp-" + label + "@example.com"
	totpPassword := "another correct horse " + label
	totpUserID := "portal-totp-user-" + label
	totpSecret, err := auth.GenerateTOTPSecret()
	if err != nil {
		return Tenant{}, fmt.Errorf("generate totp secret: %w", err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO user_account (
			id, kind, client_id, email, display_name, password_hash, totp_enabled, is_active, created_at, updated_at
		) VALUES (?, 'client', ?, ?, ?, ?, 0, 1, ?, ?)`,
		userID, client.ID, email, "Cliente "+label, mustHashPassword(password), now, now,
	); err != nil {
		return Tenant{}, fmt.Errorf("insert portal account: %w", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO user_account (
			id, kind, client_id, email, display_name, password_hash, totp_secret_enc, totp_enabled,
			is_active, created_at, updated_at
		) VALUES (?, 'client', ?, ?, ?, ?, ?, 1, 1, ?, ?)`,
		totpUserID, client.ID, totpEmail, "Cliente "+label+" (TOTP)", mustHashPassword(totpPassword), totpSecret, now, now,
	); err != nil {
		return Tenant{}, fmt.Errorf("insert totp portal account: %w", err)
	}

	engagement, err := st.CreateEngagement(ctx, store.EngagementInput{
		ClientID: client.ID, Title: label + " — teste de intrusão", Timezone: "America/Sao_Paulo",
	})
	if err != nil {
		return Tenant{}, fmt.Errorf("create engagement: %w", err)
	}
	asset, err := st.CreateAsset(ctx, engagement.ID, store.AssetInput{
		Name: label + ".example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		return Tenant{}, fmt.Errorf("create asset: %w", err)
	}

	published, err := st.CreateFinding(ctx, engagement.ID, store.FindingInput{
		AssetID: asset.ID, Title: "Injeção de SQL no formulário de login",
		Class: domain.FindingClassVulnerability, Severity: domain.SeverityHigh,
		ExecutiveSummary:     "Um atacante pode contornar a autenticação.",
		TechnicalDescription: "O formulário de login concatena SQL sem parametrização.",
		Recommendation:       "Utilizar consultas parametrizadas.",
	}, nil)
	if err != nil {
		return Tenant{}, fmt.Errorf("create published finding: %w", err)
	}
	if _, err := st.Publish(ctx, engagement.ID, published.ID, "", nil); err != nil {
		return Tenant{}, fmt.Errorf("publish finding: %w", err)
	}

	if _, err := st.CreateRetest(ctx, engagement.ID, published.ID, store.RetestInput{
		PerformedOn: time.Now().UTC().Format("2006-01-02"), Result: domain.RetestEffective,
		Notes: "Correção confirmada em nova tentativa de exploração.",
	}); err != nil {
		return Tenant{}, fmt.Errorf("create retest: %w", err)
	}
	retests, err := st.ListRetests(ctx, engagement.ID, published.ID)
	if err != nil || len(retests) == 0 {
		return Tenant{}, fmt.Errorf("list retests: %w", err)
	}
	retestID := retests[0].ID

	draft, err := st.CreateFinding(ctx, engagement.ID, store.FindingInput{
		AssetID: asset.ID, Title: "Rascunho nunca publicado",
		Class: domain.FindingClassVulnerability, Severity: domain.SeverityCritical,
	}, nil)
	if err != nil {
		return Tenant{}, fmt.Errorf("create draft finding: %w", err)
	}

	renditionID := "rendition-" + label
	if err := insertRawRenditionFile(ctx, db, renditionRoot, renditionID, engagement.ID, &published.ID, nil, fixturePNG()); err != nil {
		return Tenant{}, fmt.Errorf("insert rendition: %w", err)
	}
	retestRenditionID := "rendition-retest-" + label
	if err := insertRawRenditionFile(ctx, db, renditionRoot, retestRenditionID, engagement.ID, nil, &retestID, fixturePNG()); err != nil {
		return Tenant{}, fmt.Errorf("insert retest rendition: %w", err)
	}

	releasedReportID := "report-released-" + label
	if err := insertRawReportFile(ctx, db, reportRoot, releasedReportID, engagement.ID, true); err != nil {
		return Tenant{}, fmt.Errorf("insert released report: %w", err)
	}
	unreleasedReportID := "report-unreleased-" + label
	if err := insertRawReportFile(ctx, db, reportRoot, unreleasedReportID, engagement.ID, false); err != nil {
		return Tenant{}, fmt.Errorf("insert unreleased report: %w", err)
	}

	return Tenant{
		ClientID: client.ID, Email: email, Password: password,
		TOTPEmail: totpEmail, TOTPPassword: totpPassword, TOTPSecret: totpSecret,
		EngagementID: engagement.ID, PublishedFindingID: published.ID, DraftFindingID: draft.ID,
		RenditionID: renditionID, ReleasedReportID: releasedReportID, UnreleasedReportID: unreleasedReportID,
	}, nil
}

func mustHashPassword(password string) string {
	hash, err := auth.HashPassword(password, fastTestPasswordParams)
	if err != nil {
		panic("portaltest: hash password: " + err.Error())
	}
	return hash
}

// fixturePNG is a small, solid-color PNG: enough for the finding detail page's own <img> to have
// real bytes to load and for a browser test to confirm it actually rendered.
func fixturePNG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 51, G: 102, B: 153, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic("portaltest: encode fixture png: " + err.Error())
	}
	return buf.Bytes()
}

// insertRawRenditionFile writes data to root and inserts the evidence and evidence_rendition rows
// pointing at it, attached to exactly one of findingID or retestID -- the same raw-SQL discipline
// internal/portal/download_test.go's own identically named helper uses: no store method creates
// either row yet (task 6.3's own note).
func insertRawRenditionFile(
	ctx context.Context, db *sql.DB, root, renditionID, engagementID string, findingID, retestID *string, data []byte,
) error {
	now := time.Now().UTC().Format(time.RFC3339)
	evidenceID := renditionID + "-evidence"

	if _, err := db.ExecContext(ctx, `
		INSERT INTO evidence (
			id, engagement_id, finding_id, retest_id, kind, mime, original_filename,
			storage_path, size_bytes, sha256, caption, position, created_at
		) VALUES (?, ?, ?, ?, 'image', 'image/png', 'evidence.png', ?, ?, 'x', 'Evidência de demonstração', 0, ?)`,
		evidenceID, engagementID, findingID, retestID, evidenceID+"-original", len(data), now,
	); err != nil {
		return fmt.Errorf("insert evidence: %w", err)
	}

	storagePath := renditionID + "-file"
	if err := os.WriteFile(filepath.Join(root, storagePath), data, 0o600); err != nil {
		return fmt.Errorf("write rendition file: %w", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO evidence_rendition (
			id, evidence_id, storage_path, size_bytes, sha256, enc_scheme, shapes_hash, created_at
		) VALUES (?, ?, ?, ?, 'x', 'none', 'x', ?)`,
		renditionID, evidenceID, storagePath, len(data), now,
	); err != nil {
		return fmt.Errorf("insert evidence_rendition: %w", err)
	}
	return nil
}

// insertRawReportFile writes a small placeholder PDF-shaped file to root and inserts the
// generated_report row, released or not -- the same raw-SQL discipline
// internal/portal/download_test.go's own identically named helper uses.
func insertRawReportFile(ctx context.Context, db *sql.DB, root, reportID, engagementID string, released bool) error {
	now := time.Now().UTC().Format(time.RFC3339)
	data := []byte("%PDF-1.4 portaltest fixture\n")

	storagePath := reportID + "-file"
	if err := os.WriteFile(filepath.Join(root, storagePath), data, 0o600); err != nil {
		return fmt.Errorf("write report file: %w", err)
	}

	var releasedAt, releasedBy any
	if released {
		releaserID := reportID + "-releaser"
		if _, err := db.ExecContext(ctx, `
			INSERT INTO user_account (
				id, kind, role, email, display_name, password_hash, totp_enabled, is_active, created_at, updated_at
			) VALUES (?, 'internal', 'admin', ?, 'Releaser', 'x', 1, 1, ?, ?)`,
			releaserID, releaserID+"@example.com", now, now,
		); err != nil {
			return fmt.Errorf("insert releaser: %w", err)
		}
		releasedAt, releasedBy = now, releaserID
	}

	if _, err := db.ExecContext(ctx, `
		INSERT INTO generated_report (
			id, engagement_id, profile_name, format, locale, status, storage_path, sha256, size_bytes,
			enc_scheme, generated_at, released_at, released_by
		) VALUES (?, ?, 'default', 'pdf', 'pt-BR', 'ready', ?, 'deadbeefcafe', ?, 'none', ?, ?, ?)`,
		reportID, engagementID, storagePath, len(data), now, releasedAt, releasedBy,
	); err != nil {
		return fmt.Errorf("insert generated_report: %w", err)
	}
	return nil
}
