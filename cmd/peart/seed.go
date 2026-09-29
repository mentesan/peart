// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"

	"github.com/mentesan/peart/internal/config"
	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/framework"
	"github.com/mentesan/peart/internal/store"
)

// cmdSeed parses the seed subcommand's flags and populates the resolved database, already
// migrated, with the fictional engagement docs/prd.md section 18 asks every installation to be
// able to produce in one command: "avaliação em dois minutos, captura de tela para o README e
// reprodução de bug em issue." -key and -evidence-root, left unset, come from -config's own
// master_key_path and evidence_root when -config is given, or from the same local-dev layout a
// fresh checkout with no config.yaml yet already assumes; a real installation names its own paths
// explicitly, or points -config at the same file `peart serve` reads.
func cmdSeed(args []string) int {
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dbPath := fs.String("db", "", "path to the SQLite database, already migrated (overrides db_path read from -config)")
	configPath := fs.String("config", "", "path to config.yaml to read db_path, master_key_path and evidence_root from")
	keyPath := fs.String("key", "", "path to the master identity file, created if it does not exist (overrides master_key_path read from -config)")
	evidenceRoot := fs.String("evidence-root", "", "directory evidence files are written to (overrides evidence_root read from -config)")
	catalogPath := fs.String("catalog", "catalogs/peart-web-baseline-1.0-en.yaml", "path to the seed framework catalogue")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	resolvedDBPath, err := resolveDBPath(*dbPath, *configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "seed: %v\n", err)
		return 2
	}
	resolvedKeyPath, resolvedEvidenceRoot := *keyPath, *evidenceRoot
	if *configPath != "" {
		cfg, err := config.Load(*configPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "seed: %v\n", err)
			return 2
		}
		if resolvedKeyPath == "" {
			resolvedKeyPath = cfg.MasterKeyPath
		}
		if resolvedEvidenceRoot == "" {
			resolvedEvidenceRoot = cfg.EvidenceRoot
		}
	}
	if resolvedKeyPath == "" {
		resolvedKeyPath = "./data/master.key"
	}
	if resolvedEvidenceRoot == "" {
		resolvedEvidenceRoot = "./data/evidence"
	}

	if err := runSeed(context.Background(), seedConfig{
		dbPath: resolvedDBPath, keyPath: resolvedKeyPath, evidenceRoot: resolvedEvidenceRoot, catalogPath: *catalogPath,
	}, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "seed: %v\n", err)
		return 1
	}
	return 0
}

// seedConfig is runSeed's own input, split from cmdSeed's flag parsing the same way cmdSpecDiff and
// cmdFsck split process-level flag handling from the plain, testable function underneath it.
type seedConfig struct {
	dbPath, keyPath, evidenceRoot, catalogPath string
}

// runSeed opens dbPath (already migrated -- it does not run migrations itself, matching every
// other cmd/peart subcommand's own division of labor with `make migrate`), then writes one
// complete fictional engagement: a client, an engagement, two assets, the seed catalogue adopted
// with partial coverage, a dozen findings across every severity (published and draft, one with a
// retest history, one with a pending edit after publication, and one whose title carries a payload
// from testdata/payloads/payloads.yaml so a rendering regression shows up on the very first screen
// anyone opens), a few with annotated evidence, and one attack chain linking two of them.
//
// createdBy is nil throughout: seed data is written against a fresh, possibly userless database
// (docs/prd.md section 18's own "sem credencial padrão, com criação obrigatória de administrador
// no primeiro acesso" is a separate concern from this command, and every created_by column this
// package writes to is nullable for exactly this reason).
func runSeed(ctx context.Context, cfg seedConfig, out io.Writer) error {
	db, err := store.Open(cfg.dbPath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() { _ = db.Close() }()
	st := store.New(db)

	master, _, err := crypto.EnsureMasterIdentity(cfg.keyPath)
	if err != nil {
		return fmt.Errorf("ensure master identity: %w", err)
	}
	if err := checkEvidenceRoot(cfg.evidenceRoot); err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.evidenceRoot, 0o700); err != nil {
		return fmt.Errorf("create evidence root: %w", err)
	}

	fw, err := seedCatalogue(ctx, st, cfg.catalogPath)
	if err != nil {
		return err
	}

	client, err := st.CreateClient(ctx, store.ClientInput{
		LegalName: "Acme Consultoria e Comércio Ltda.", DisplayName: "Acme", IsActive: true,
	})
	if err != nil {
		return fmt.Errorf("create client: %w", err)
	}

	engagement, err := st.CreateEngagement(ctx, store.EngagementInput{
		ClientID: client.ID, Title: "Web application and API penetration test",
		Status: domain.EngagementInProgress, Timezone: "America/Sao_Paulo", ReportLocale: "en",
		StartsOn: strPtr("2026-01-05"), EndsOn: strPtr("2026-01-23"),
		TestWindowStart: strPtr("2026-01-06"), TestWindowEnd: strPtr("2026-01-22"),
		SourceIPs: []string{"203.0.113.10", "203.0.113.11"},
		ScopeText: "In scope: app.acme.example (customer-facing web application) and " +
			"api.acme.example (REST API backing the mobile app). Out of scope: the third-party " +
			"payment gateway and any infrastructure not directly operated by Acme.",
		MethodologyText: "OWASP Web Security Testing Guide, adapted per the adopted baseline checklist below.",
	})
	if err != nil {
		return fmt.Errorf("create engagement: %w", err)
	}

	if _, err := db.ExecContext(ctx, `
		INSERT INTO engagement_framework (engagement_id, framework_id, position) VALUES (?, ?, 0)`,
		engagement.ID, fw.ID,
	); err != nil {
		return fmt.Errorf("adopt seed catalogue into engagement: %w", err)
	}

	webApp, err := st.CreateAsset(ctx, engagement.ID, store.AssetInput{
		Name: "app.acme.example", Kind: domain.AssetKindWebApp, TestType: domain.TestTypeGrayBox,
		ScopeText: "Customer-facing web application.",
	})
	if err != nil {
		return fmt.Errorf("create web asset: %w", err)
	}
	api, err := st.CreateAsset(ctx, engagement.ID, store.AssetInput{
		Name: "api.acme.example", Kind: domain.AssetKindAPI, TestType: domain.TestTypeGrayBox,
		ScopeText: "REST API backing the mobile app.",
	})
	if err != nil {
		return fmt.Errorf("create api asset: %w", err)
	}

	if err := seedCoverage(ctx, st, engagement.ID, webApp.ID, fw.ID); err != nil {
		return err
	}

	findings, err := seedFindings(ctx, st, engagement.ID, webApp.ID, api.ID)
	if err != nil {
		return err
	}

	if err := seedEvidence(ctx, st, master, cfg.evidenceRoot, engagement.ID, findings); err != nil {
		return err
	}

	if err := seedAttackChain(ctx, st, engagement.ID, findings); err != nil {
		return err
	}

	writef(out, "seed: client %s, engagement %s (%s), %d findings, catalogue %s adopted\n",
		client.DisplayName, engagement.ID, engagement.Title, len(findings.All), fw.Slug)
	return nil
}

// seedCatalogue reads catalogPath and creates or reconciles it as the installation's seed
// framework, is_seed true, via store.UpsertSeedFramework: a fresh database gets the catalogue
// inserted; re-running `peart seed` against a database that already has it (a corrected catalogue
// file, or simply running the command twice) reconciles the existing row in place rather than
// failing with ErrFrameworkIdentityConflict -- docs/framework-format.md section 4's own
// "reimportado à vontade" reaching this CLI path too. Adopting it into the engagement (the one
// INSERT into engagement_framework runSeed makes directly over the raw *sql.DB store.Open already
// handed it) is the caller's own job: adopting a framework into an engagement (PUT
// /engagements/{id}/frameworks in api/openapi.yaml) has no store method of its own yet -- internal/
// store/framework.go's own ListEngagementFrameworks doc comment says so directly -- the same gap
// internal/webtest/coverage_test.go's own seedCoverageFixture already works around identically.
func seedCatalogue(ctx context.Context, st *store.Store, catalogPath string) (store.Framework, error) {
	// G304 false positive: catalogPath is cmdSeed's own -catalog CLI flag, process-startup only,
	// for the offline `peart seed` command.
	data, err := os.ReadFile(catalogPath) //nolint:gosec
	if err != nil {
		return store.Framework{}, fmt.Errorf("read seed catalogue %s: %w", catalogPath, err)
	}
	cat, err := framework.Import(data)
	if err != nil {
		return store.Framework{}, fmt.Errorf("parse seed catalogue %s: %w", catalogPath, err)
	}
	fw, _, err := st.UpsertSeedFramework(ctx, cat)
	if err != nil {
		return store.Framework{}, fmt.Errorf("seed catalogue: %w", err)
	}
	return fw, nil
}

// seedCoverage fills coverageAssetID's coverage partially, not exhaustively: docs/prd.md section
// 18's own "cobertura parcialmente preenchida" is the point -- a just-started asset with every test
// case already ticked would not demonstrate the not_tested default at all. The first category is
// bulk-marked tested_no_finding; a handful of individual test cases elsewhere are marked
// tested_with_finding by hand; everything else is left with no coverage row, the ordinary state
// coverage-matrix.js's own doc comment already explains.
func seedCoverage(ctx context.Context, st *store.Store, engagementID, assetID, frameworkID string) error {
	cases, err := st.ListTestCases(ctx, frameworkID, "", 1000)
	if err != nil {
		return fmt.Errorf("list seed catalogue test cases: %w", err)
	}
	if len(cases) == 0 {
		return fmt.Errorf("seed catalogue has no active test cases")
	}

	firstCategory := cases[0].CategoryID
	if _, err := st.BulkSetCoverage(ctx, engagementID, assetID, firstCategory,
		store.CoverageInput{Status: domain.CoverageTestedNoFinding}, nil,
	); err != nil {
		return fmt.Errorf("bulk set coverage for category %s: %w", firstCategory, err)
	}

	markedWithFinding := 0
	for _, tc := range cases {
		if tc.CategoryID == firstCategory || markedWithFinding >= 3 {
			continue
		}
		if _, err := st.SetCoverage(ctx, engagementID, assetID, tc.ID,
			store.CoverageInput{Status: domain.CoverageTestedWithFinding}, nil,
		); err != nil {
			return fmt.Errorf("set coverage for test case %s: %w", tc.Code, err)
		}
		markedWithFinding++
	}
	return nil
}

// seedFindingSet is seedFindings' own result: every finding it created, plus named handles to the
// specific ones later steps (seedEvidence, seedAttackChain) need to reference by role rather than
// by position in a slice.
type seedFindingSet struct {
	All []store.Finding

	// XSSWithPayload is the finding docs/prd.md section 18's own acceptance line asks for by name:
	// its title carries a payload verbatim from testdata/payloads/payloads.yaml (the
	// "xss-script-inline" entry), so a rendering regression in any output context shows up on the
	// very first screen anyone opens.
	XSSWithPayload store.Finding
	// BrokenAuth carries a retest history.
	BrokenAuth store.Finding
	// CSRF is published, then edited afterward: has_pending_changes stays true until republished.
	CSRF store.Finding
	// SSRF and PrivEsc are the two steps of seedAttackChain's own narrative.
	SSRF    store.Finding
	PrivEsc store.Finding
	// IDOR gets annotated evidence.
	IDOR store.Finding
}

// seedFindings creates a dozen findings across every Severity, on both assets, mixing published
// and draft (never published) state, and returns them for seedEvidence and seedAttackChain to
// build on. The create and publish closures below exist so each finding's own creation and
// publication read as one line, not a repeated multi-line block.
func seedFindings(ctx context.Context, st *store.Store, engagementID, webAppID, apiID string) (seedFindingSet, error) {
	var set seedFindingSet

	create := func(in store.FindingInput) (store.Finding, error) {
		f, err := st.CreateFinding(ctx, engagementID, in, nil)
		if err != nil {
			return store.Finding{}, fmt.Errorf("create finding %q: %w", in.Title, err)
		}
		set.All = append(set.All, f)
		return f, nil
	}
	publish := func(f store.Finding) error {
		if _, err := st.Publish(ctx, engagementID, f.ID, "", nil); err != nil {
			return fmt.Errorf("publish finding %q: %w", f.Title, err)
		}
		return nil
	}

	xss, err := create(store.FindingInput{
		AssetID: webAppID, Title: "Reflected XSS via search parameter: <script>alert(1)</script>",
		Class: domain.FindingClassVulnerability, Severity: domain.SeverityCritical,
		CVSSVector: strPtr("CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N"), CVSSScore: floatPtr(6.1),
		ExecutiveSummary: "The site search feature reflects unsanitized user input directly into the " +
			"response, letting an attacker execute arbitrary JavaScript in a victim's browser via a crafted link.",
		TechnicalDescription: "The `q` parameter of GET /search is reflected into the results page inside " +
			"an unescaped HTML context. A request such as `/search?q=<script>alert(1)</script>` returns the " +
			"payload verbatim in the page body, where the browser executes it.",
		Recommendation: "Context-appropriate output encoding for every reflection of user input, and a " +
			"restrictive Content-Security-Policy as a second layer of defense.",
	})
	if err != nil {
		return set, err
	}
	set.XSSWithPayload = xss
	if err := publish(xss); err != nil {
		return set, err
	}

	brokenAuth, err := create(store.FindingInput{
		AssetID: webAppID, Title: "Broken authentication allows session fixation",
		Class: domain.FindingClassVulnerability, Severity: domain.SeverityCritical,
		CVSSVector: strPtr("CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:N"), CVSSScore: floatPtr(9.1),
		ExecutiveSummary: "The application accepts a session identifier chosen before login and keeps it " +
			"valid afterward, letting an attacker hijack a victim's session by fixing it in advance.",
		TechnicalDescription: "The session cookie set on the login page is not rotated after a successful " +
			"authentication. An attacker who sets a known value for that cookie in a victim's browser before " +
			"the victim logs in inherits the authenticated session once login completes.",
		Recommendation: "Issue a new session identifier on every successful authentication, and invalidate " +
			"the pre-login one server side.",
	})
	if err != nil {
		return set, err
	}
	set.BrokenAuth = brokenAuth
	if err := publish(brokenAuth); err != nil {
		return set, err
	}
	if _, err := st.CreateRetest(ctx, engagementID, brokenAuth.ID, store.RetestInput{
		PerformedOn: "2026-01-15", Result: domain.RetestPartiallyEffective,
		Notes: "Session cookie is now rotated after login, but the pre-login value is still accepted for a further 60 seconds.",
	}); err != nil {
		return set, fmt.Errorf("create first retest for %q: %w", brokenAuth.Title, err)
	}
	if _, err := st.CreateRetest(ctx, engagementID, brokenAuth.ID, store.RetestInput{
		PerformedOn: "2026-01-20", Result: domain.RetestEffective,
		Notes: "The grace window was removed; the pre-login session identifier is rejected immediately after rotation.",
	}); err != nil {
		return set, fmt.Errorf("create second retest for %q: %w", brokenAuth.Title, err)
	}

	ssrf, err := create(store.FindingInput{
		AssetID: apiID, Title: "Server-Side Request Forgery in webhook URL validation",
		Class: domain.FindingClassVulnerability, Severity: domain.SeverityHigh,
		CVSSVector: strPtr("CVSS:3.1/AV:N/AC:L/PR:L/UI:N/S:C/C:H/I:L/A:N"), CVSSScore: floatPtr(8.7),
		ExecutiveSummary: "The webhook configuration endpoint fetches an operator-supplied URL server side " +
			"with no restriction on its target, letting an authenticated attacker reach internal-only services.",
		TechnicalDescription: "POST /webhooks accepts a `callback_url` field and issues a server-side HTTP " +
			"request to it during validation, before the webhook is ever saved. Pointing it at " +
			"http://169.254.169.254/ returns cloud metadata in the validation error response.",
		Recommendation: "Resolve and validate the destination against a strict allowlist before the request " +
			"is issued, and refuse any target resolving to a private or link-local address range.",
	})
	if err != nil {
		return set, err
	}
	set.SSRF = ssrf
	if err := publish(ssrf); err != nil {
		return set, err
	}

	privEsc, err := create(store.FindingInput{
		AssetID: apiID, Title: "Privilege escalation via internal admin API reachable through SSRF",
		Class: domain.FindingClassVulnerability, Severity: domain.SeverityHigh,
		CVSSVector: strPtr("CVSS:3.1/AV:N/AC:H/PR:L/UI:N/S:C/C:H/I:H/A:N"), CVSSScore: floatPtr(8.2),
		ExecutiveSummary: "Chained with the SSRF above, an attacker reaches the internal admin API and " +
			"grants their own account administrative privileges with no further authentication.",
		TechnicalDescription: "The internal admin API at http://10.0.4.5:8080/admin/users trusts any caller " +
			"reachable on the internal network. Routing a request to it through the webhook SSRF above lets " +
			"an authenticated, non-admin user promote their own account to admin.",
		Recommendation: "Require a distinct, mutually authenticated credential for the internal admin API, " +
			"independent of network reachability, in addition to closing the SSRF that reaches it.",
	})
	if err != nil {
		return set, err
	}
	set.PrivEsc = privEsc
	if err := publish(privEsc); err != nil {
		return set, err
	}

	idor, err := create(store.FindingInput{
		AssetID: apiID, Title: "Insecure Direct Object Reference in invoice download endpoint",
		Class: domain.FindingClassVulnerability, Severity: domain.SeverityHigh,
		CVSSVector: strPtr("CVSS:3.1/AV:N/AC:L/PR:L/UI:N/S:U/C:H/I:N/A:N"), CVSSScore: floatPtr(6.5),
		ExecutiveSummary: "Any authenticated user can download another customer's invoice by guessing a " +
			"sequential identifier, with no ownership check on the server.",
		TechnicalDescription: "GET /invoices/{id}/download returns the PDF for any numeric id, regardless " +
			"of which account it belongs to. Incrementing the id in a request authenticated as one customer " +
			"returns a different customer's invoice.",
		Recommendation: "Check that the requesting account owns the invoice before returning it, the same " +
			"authorization check every other per-record endpoint in the API already applies.",
	})
	if err != nil {
		return set, err
	}
	set.IDOR = idor
	if err := publish(idor); err != nil {
		return set, err
	}

	storedXSS, err := create(store.FindingInput{
		AssetID: webAppID, Title: "Stored XSS in support ticket comments",
		Class: domain.FindingClassVulnerability, Severity: domain.SeverityMedium,
		ExecutiveSummary: "A support agent's browser executes attacker-controlled script stored in a " +
			"customer ticket comment when the agent opens it.",
		TechnicalDescription: "Ticket comment bodies are stored and rendered without output encoding on " +
			"the agent-facing ticket view. A comment containing an <img onerror> tag executes when an agent opens the ticket.",
		Recommendation: "Apply the same restricted content model and output encoding the public site already uses for user text.",
	})
	if err != nil {
		return set, err
	}
	if err := publish(storedXSS); err != nil {
		return set, err
	}

	csrf, err := create(store.FindingInput{
		AssetID: webAppID, Title: "Cross-Site Request Forgery on account email change",
		Class: domain.FindingClassVulnerability, Severity: domain.SeverityMedium,
		ExecutiveSummary: "The account email change form has no anti-CSRF token, letting an attacker change " +
			"a victim's account email from a page the victim did not intend to submit anything to.",
		TechnicalDescription: "POST /account/email is accepted with only the session cookie as proof of " +
			"origin; SameSite is not set on that cookie. A cross-site form auto-submitted from an attacker's " +
			"page changes the victim's account email while the victim is authenticated.",
		Recommendation: "Add a per-session anti-CSRF token to the form and require it server side, and set the session cookie to SameSite=Strict.",
	})
	if err != nil {
		return set, err
	}
	if err := publish(csrf); err != nil {
		return set, err
	}
	updated, err := st.UpdateFinding(ctx, engagementID, csrf.ID, store.FindingInput{
		AssetID: csrf.AssetID, Title: csrf.Title, Class: csrf.Class, Severity: csrf.Severity,
		ExecutiveSummary: csrf.ExecutiveSummary, Recommendation: csrf.Recommendation,
		TechnicalDescription: csrf.TechnicalDescription + "\n\nRetest note: the vendor has since shipped a partial " +
			"fix rotating the session cookie; anti-CSRF tokens are still absent from the form itself.",
	})
	if err != nil {
		return set, fmt.Errorf("edit %q after publish: %w", csrf.Title, err)
	}
	set.CSRF = updated
	// set.All still holds the pre-edit copy created above; keep it in sync with the finding this
	// command actually leaves half-edited, since seedEvidence and the final count both read set.All.
	set.All[len(set.All)-1] = updated

	cors, err := create(store.FindingInput{
		AssetID: apiID, Title: "Overly permissive CORS configuration",
		Class: domain.FindingClassVulnerability, Severity: domain.SeverityMedium,
		ExecutiveSummary: "The API reflects any Origin header back in Access-Control-Allow-Origin with " +
			"credentials allowed, letting any website read authenticated responses on a victim's behalf.",
		TechnicalDescription: "Every response from api.acme.example carries " +
			"`Access-Control-Allow-Origin: <reflected Origin>` and `Access-Control-Allow-Credentials: true`, " +
			"which together let a script on any origin issue authenticated requests and read the response.",
		Recommendation: "Restrict Access-Control-Allow-Origin to an explicit allowlist of known front-end origins.",
	})
	if err != nil {
		return set, err
	}
	_ = cors // draft: never published, demonstrating the draft publication state

	headers, err := create(store.FindingInput{
		AssetID: webAppID, Title: "Missing security response headers",
		Class: domain.FindingClassObservation, Severity: domain.SeverityLow,
		ExecutiveSummary: "The application does not set several defense-in-depth response headers.",
		TechnicalDescription: "X-Content-Type-Options, Referrer-Policy and a Content-Security-Policy are " +
			"absent from every response observed during testing.",
		Recommendation: "Set the missing headers at the reverse proxy or application layer.",
	})
	if err != nil {
		return set, err
	}
	if err := publish(headers); err != nil {
		return set, err
	}

	verboseErrors, err := create(store.FindingInput{
		AssetID: apiID, Title: "Verbose error messages reveal stack traces",
		Class: domain.FindingClassObservation, Severity: domain.SeverityLow,
		ExecutiveSummary: "An unhandled exception returns a full stack trace, including internal file paths, to the client.",
		TechnicalDescription: "Sending a malformed JSON body to POST /orders returns HTTP 500 with the " +
			"framework's own debug page rendered in the response body.",
		Recommendation: "Disable debug error pages outside development and return a generic error to the client.",
	})
	if err != nil {
		return set, err
	}
	_ = verboseErrors // draft

	oldTLS, err := create(store.FindingInput{
		AssetID: webAppID, Title: "Outdated TLS protocol still negotiable",
		Class: domain.FindingClassObservation, Severity: domain.SeverityInfo,
		ExecutiveSummary: "The web server still accepts TLS 1.0 connections alongside modern protocol versions.",
		TechnicalDescription: "A connection explicitly requesting TLS 1.0 succeeds against app.acme.example, " +
			"though TLS 1.2 and 1.3 are also offered and preferred by default.",
		Recommendation: "Disable TLS versions below 1.2 at the load balancer or web server configuration.",
	})
	if err != nil {
		return set, err
	}
	_ = oldTLS // draft

	fingerprint, err := create(store.FindingInput{
		AssetID: webAppID, Title: "Technology fingerprint reveals framework and library versions",
		Class: domain.FindingClassObservation, Severity: domain.SeverityInfo,
		ExecutiveSummary: "Response headers and static asset paths identify the exact framework and several library versions in use.",
		TechnicalDescription: "The X-Powered-By header and unminified vendor bundle filenames together name " +
			"the application framework and its version, along with two outdated front-end library versions.",
		Recommendation: "Remove version-identifying headers and filenames from production responses; this alone does not close any vulnerability, but it narrows an attacker's initial reconnaissance.",
	})
	if err != nil {
		return set, err
	}
	if err := publish(fingerprint); err != nil {
		return set, err
	}

	return set, nil
}

// seedEvidence attaches one annotated screenshot to a few findings: docs/prd.md section 18's own
// "evidências anotadas," plural. The fixture image is a plain 32x32 PNG generated in memory, the
// same synthetic-fixture convention internal/portaltest/seed.go's own fixturePNG uses, since a
// demo does not need a real screenshot to prove the annotation pipeline end to end.
func seedEvidence(
	ctx context.Context, st *store.Store, master *crypto.MasterIdentity, evidenceRoot, engagementID string, findings seedFindingSet,
) error {
	targets := []struct {
		finding store.Finding
		caption string
		shapes  evidence.Shapes
	}{
		{
			finding: findings.XSSWithPayload, caption: "Search results page reflecting the payload unescaped.",
			shapes: evidence.Shapes{{Type: evidence.ShapeRect, X: 2, Y: 2, Width: 26, Height: 8, Color: "#ff0000"}},
		},
		{
			finding: findings.IDOR, caption: "Invoice download response for an incremented id, redacting the account number.",
			shapes: evidence.Shapes{
				{Type: evidence.ShapeArrow, X: 4, Y: 4, X2: 20, Y2: 20, Color: "#ff0000"},
				{Type: evidence.ShapeRedaction, X: 6, Y: 24, Width: 20, Height: 5, Color: "#000000"},
			},
		},
		{
			finding: findings.CSRF, caption: "Auto-submitting cross-site form used to reproduce the account email change.",
			shapes: evidence.Shapes{{Type: evidence.ShapeText, X: 4, Y: 4, Text: "auto-submit on load", Color: "#ff0000"}},
		},
	}

	screenshot := fixturePNG()
	for _, target := range targets {
		ingested, err := evidence.Ingest(bytes.NewReader(screenshot), int64(len(screenshot)), evidence.DefaultLimits)
		if err != nil {
			return fmt.Errorf("ingest fixture image for %q: %w", target.finding.Title, err)
		}
		e, err := st.CreateEvidence(ctx, engagementID, target.finding.ID, ingested, "screenshot.png", target.caption, nil, master, evidenceRoot)
		if err != nil {
			return fmt.Errorf("create evidence for %q: %w", target.finding.Title, err)
		}
		if _, err := st.SetEvidenceAnnotation(ctx, engagementID, e.ID, target.shapes, nil, master, evidenceRoot); err != nil {
			return fmt.Errorf("annotate evidence for %q: %w", target.finding.Title, err)
		}
	}
	return nil
}

// fixturePNG is a plain 32x32 solid-color PNG, generated in memory: enough for Ingest's own magic-
// byte classification and reencode, and small enough that every annotation shape below stays
// comfortably within its bounds.
func fixturePNG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 51, G: 102, B: 153, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic("seed: encode fixture png: " + err.Error())
	}
	return buf.Bytes()
}

// seedAttackChain links the SSRF finding to the privilege escalation it enables into a single
// narrative resolving to critical -- worse than either finding's own severity alone, docs/prd.md
// section 18's own "mais uma cadeia de ataque," built on the minimal store.CreateAttackChain and
// AddAttackChainStep this task adds (internal/store/attackchain.go): the schema has existed since
// migrations/0001_init.sql, but nothing before this task could write to it.
func seedAttackChain(ctx context.Context, st *store.Store, engagementID string, findings seedFindingSet) error {
	chain, err := st.CreateAttackChain(ctx, engagementID, store.AttackChainInput{
		Title:   "From webhook SSRF to full administrative compromise",
		Summary: "An SSRF in webhook URL validation reaches an internal admin API with no independent authentication, letting an ordinary account become an administrator.",
		Narrative: "The webhook configuration endpoint issues a server-side request to an operator-supplied " +
			"URL. Pointing that URL at the internal admin API, only reachable from inside the network, lets an " +
			"authenticated non-admin account call an endpoint that grants administrative privileges with no " +
			"further check. Individually, the SSRF discloses internal responses and the admin API's own " +
			"missing authentication would need network access to exploit; chained, the first finding supplies " +
			"exactly the network position the second one is missing.",
		ResultingSeverity: domain.SeverityCritical,
	}, nil)
	if err != nil {
		return fmt.Errorf("create attack chain: %w", err)
	}

	if _, err := st.AddAttackChainStep(ctx, engagementID, chain.ID, store.AttackChainStepInput{
		FindingID: findings.SSRF.ID, Position: 0, Note: "Reach the internal network through the webhook URL validator.",
	}); err != nil {
		return fmt.Errorf("add SSRF step to attack chain: %w", err)
	}
	if _, err := st.AddAttackChainStep(ctx, engagementID, chain.ID, store.AttackChainStepInput{
		FindingID: findings.PrivEsc.ID, Position: 1, Note: "Call the internal admin API reached above to grant administrative privileges.",
	}); err != nil {
		return fmt.Errorf("add privilege escalation step to attack chain: %w", err)
	}
	return nil
}

// strPtr is a small local convenience, not a shared package: CLAUDE.md forbids a generic "util"
// package, and every store InputStruct in this codebase already expects *string for an optional
// field, so this file needs the address of a literal often enough to name the pattern once.
func strPtr(s string) *string { return &s }

func floatPtr(f float64) *float64 { return &f }
