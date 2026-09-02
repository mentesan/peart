package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mentesan/peart/internal/compliance"
)

// ComplianceControlOverride is one specialist's own curated correction to a finding's derived
// compliance controls (task COMPLIANCE-OVERRIDE-CHECKPOINT), mirroring
// migrations/0022_compliance_control_override.sql column for column. Relation and Confidence are
// nil for OpRemove, set for OpAdd and OpRefine -- the same shape the table's own CHECK constraint
// enforces. CreatedBy and CreatedAt are this row's own audit trail, the same "who and when, never
// frozen into a snapshot" role finding.severity_adjusted_by/severity_adjusted_at already play
// (internal/domain/revision.go's own doc comment), kept here instead because an override, unlike a
// severity adjustment, has no single owning finding column to sit next to.
type ComplianceControlOverride struct {
	ID         string
	FindingID  string
	Framework  string
	Control    string
	Op         compliance.Op
	Relation   *string
	Confidence *string
	Condition  string
	CreatedBy  *string
	CreatedAt  string
}

// ComplianceControlOverrideInput is what a caller supplies to UpsertComplianceControlOverride: the
// same fields compliance.Override carries, Framework and Control naming which row this call targets.
type ComplianceControlOverrideInput struct {
	Framework  string
	Control    string
	Op         compliance.Op
	Relation   string
	Confidence string
	Condition  string
}

// UpsertComplianceControlOverride writes findingID's own override for (Framework, Control), scoped
// to engagementID with the same belonging check every finding write in this package applies.
// Keying the upsert on the table's own (finding_id, framework, control) unique index means calling
// this again for a control already overridden replaces the earlier decision outright -- current
// state, no history, the same shape SetSeverityAdjustment (finding.go) already gives its own
// single-row override. createdBy is stamped fresh on every call, including a replacement: an edited
// override is authored by whoever edited it last, not whoever first created the row.
func (s *Store) UpsertComplianceControlOverride(
	ctx context.Context, engagementID, findingID string, in ComplianceControlOverrideInput, createdBy *string,
) (ComplianceControlOverride, error) {
	var result ComplianceControlOverride
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFindingInEngagement(ctx, tx, engagementID, findingID); err != nil {
			return err
		}

		id := s.ids.NewULID(time.Now().UTC())
		now := formatTime(time.Now().UTC())

		var relation, confidence *string
		if in.Op != compliance.OpRemove {
			relation, confidence = &in.Relation, &in.Confidence
		}
		condition := in.Condition
		if in.Op == compliance.OpRemove {
			condition = ""
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO compliance_control_override
				(id, finding_id, framework, control, op, relation, confidence, condition, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (finding_id, framework, control) DO UPDATE SET
				op = excluded.op, relation = excluded.relation, confidence = excluded.confidence,
				condition = excluded.condition, created_by = excluded.created_by, created_at = excluded.created_at`,
			id, findingID, in.Framework, in.Control, string(in.Op), relation, confidence, condition, createdBy, now,
		); err != nil {
			return fmt.Errorf(
				"upsert compliance control override %s/%s of finding %s: %w", in.Framework, in.Control, findingID, err)
		}

		var err error
		result, err = scanComplianceControlOverride(ctx, tx, findingID, in.Framework, in.Control)
		return err
	})
	if err != nil {
		return ComplianceControlOverride{}, fmt.Errorf(
			"store: upsert compliance control override of finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return result, nil
}

// RemoveComplianceControlOverride deletes one override row by its own id, scoped to engagementID and
// findingID -- reverting that control back to whatever DeriveNISTControls (or a future framework's
// own deriver) produces on its own, with no curation applied. Distinct from an override whose Op is
// OpRemove: that is itself a curated decision (suppressing a derived control) and stays a row in this
// table; this deletes the row entirely, the "undo my curation" action the normal editor needs since
// this is not a release-only special editor (task COMPLIANCE-OVERRIDE-CHECKPOINT section 3).
// Idempotent: removing an override that is already gone is not an error, the same "already in the
// target state" treatment ClearSeverityAdjustment already gives.
func (s *Store) RemoveComplianceControlOverride(ctx context.Context, engagementID, findingID, overrideID string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFindingInEngagement(ctx, tx, engagementID, findingID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM compliance_control_override WHERE id = ? AND finding_id = ?`, overrideID, findingID,
		); err != nil {
			return fmt.Errorf("delete compliance control override %s of finding %s: %w", overrideID, findingID, err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf(
			"store: remove compliance control override %s of finding %s in engagement %s: %w",
			overrideID, findingID, engagementID, err)
	}
	return nil
}

// ListComplianceControlOverrides returns every compliance_control_override row findingID has, across
// every framework, ordered for deterministic display. Scoped to engagementID with the same belonging
// check every finding read in this package applies.
func (s *Store) ListComplianceControlOverrides(
	ctx context.Context, engagementID, findingID string,
) ([]ComplianceControlOverride, error) {
	if err := requireFindingInEngagement(ctx, s.db, engagementID, findingID); err != nil {
		return nil, fmt.Errorf("store: list compliance control overrides of finding %s: %w", findingID, err)
	}
	overrides, err := listComplianceControlOverrides(ctx, s.db, findingID)
	if err != nil {
		return nil, fmt.Errorf("store: list compliance control overrides of finding %s: %w", findingID, err)
	}
	return overrides, nil
}

func listComplianceControlOverrides(
	ctx context.Context, q querier, findingID string,
) (out []ComplianceControlOverride, err error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, finding_id, framework, control, op, relation, confidence, condition, created_by, created_at
		FROM compliance_control_override
		WHERE finding_id = ?
		ORDER BY framework, control`, findingID)
	if err != nil {
		return nil, fmt.Errorf("query compliance control overrides: %w", err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var o ComplianceControlOverride
		var op string
		if err := rows.Scan(
			&o.ID, &o.FindingID, &o.Framework, &o.Control, &op,
			&o.Relation, &o.Confidence, &o.Condition, &o.CreatedBy, &o.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan compliance control override: %w", err)
		}
		o.Op = compliance.Op(op)
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list compliance control overrides: %w", err)
	}
	return out, nil
}

func scanComplianceControlOverride(
	ctx context.Context, q querier, findingID, framework, control string,
) (ComplianceControlOverride, error) {
	var o ComplianceControlOverride
	var op string
	err := q.QueryRowContext(ctx, `
		SELECT id, finding_id, framework, control, op, relation, confidence, condition, created_by, created_at
		FROM compliance_control_override
		WHERE finding_id = ? AND framework = ? AND control = ?`, findingID, framework, control,
	).Scan(
		&o.ID, &o.FindingID, &o.Framework, &o.Control, &op,
		&o.Relation, &o.Confidence, &o.Condition, &o.CreatedBy, &o.CreatedAt,
	)
	if err != nil {
		return ComplianceControlOverride{}, fmt.Errorf("scan compliance control override: %w", wrapNotFound(err))
	}
	o.Op = compliance.Op(op)
	return o, nil
}

// FindingCWEs returns the distinct CWE ids named by every technique findingID is linked to, the same
// live input compliance.DeriveNISTControls resolves into a finding's own NIST controls -- shared,
// exported home for what internal/report/loader.go's own findingCWEs used to compute privately for
// the report alone (task COMPLIANCE-OVERRIDE-CHECKPOINT): ComposedNISTControls below and the editor's
// own read endpoint need the identical collection, and duplicating it a second time would let the two
// silently drift.
func (s *Store) FindingCWEs(ctx context.Context, findingID string) ([]string, error) {
	cwes, err := findingCWEs(ctx, s.db, s, findingID)
	if err != nil {
		return nil, fmt.Errorf("store: list CWEs of finding %s: %w", findingID, err)
	}
	return cwes, nil
}

// findingCWEsLocale is the locale findingCWEs asks getTechniqueDetail for. Any accepted locale would
// do: a technique's own Mappings are frozen-spine, identical across every locale that translates it,
// so the CWEs this collects never depend on which one is requested -- "en" only because it is
// guaranteed to exist, the same reasoning internal/report/loader.go's own former copy of this
// function documented.
const findingCWEsLocale = "en"

// findingCWEs is FindingCWEs' own tx-agnostic core, taking a querier so a future caller inside a
// transaction (the release-time freeze, ComposedNISTControls) reads the same snapshot the rest of
// its own transaction commits or rolls back with.
func findingCWEs(ctx context.Context, q querier, s *Store, findingID string) ([]string, error) {
	links, err := listFindingTechniques(ctx, q, findingID)
	if err != nil {
		return nil, fmt.Errorf("list linked techniques: %w", err)
	}

	seen := make(map[string]bool)
	var cwes []string
	for _, link := range links {
		detail, err := getTechniqueDetail(ctx, q, s, link.TechniqueID, findingCWEsLocale)
		if err != nil {
			return nil, fmt.Errorf("load technique %s: %w", link.TechniqueID, err)
		}
		for _, m := range detail.Mappings {
			if m.Framework != "CWE" || seen[m.Code] {
				continue
			}
			seen[m.Code] = true
			cwes = append(cwes, m.Code)
		}
	}
	return cwes, nil
}

// ComposedNISTControls returns findingID's own final, curation-aware NIST 800-53 control view:
// DeriveNISTControls' live output composed with whatever the specialist has curated
// (compliance.ComposeControls), scoped to engagementID. NIST-specific because DeriveNISTControls --
// the live half of the composition -- is the only framework this codebase can derive today
// (compliance.LoadNISTCrosswalk's own doc comment); ComposeControls itself has no NIST-specific
// behaviour, so a future framework's own ComposedXControls helper would call the same function with
// its own deriver's output and the same overrides list, filtered to its own framework by
// ComposeControls itself.
func (s *Store) ComposedNISTControls(
	ctx context.Context, engagementID, findingID string,
) ([]compliance.ComposedControl, error) {
	if err := requireFindingInEngagement(ctx, s.db, engagementID, findingID); err != nil {
		return nil, fmt.Errorf("store: compose NIST controls of finding %s: %w", findingID, err)
	}
	crosswalk, err := compliance.LoadNISTCrosswalk()
	if err != nil {
		return nil, fmt.Errorf("store: compose NIST controls of finding %s: %w", findingID, err)
	}
	controls, err := composeNISTControls(ctx, s.db, s, crosswalk, findingID)
	if err != nil {
		return nil, fmt.Errorf("store: compose NIST controls of finding %s: %w", findingID, err)
	}
	return controls, nil
}

// composeNISTControls is ComposedNISTControls' own tx-agnostic core, taking both a querier and the
// crosswalk already loaded by the caller: freezeComplianceControlsAtRelease (report.go) calls this
// once per finding in a release's own manifest, inside the same transaction the release itself
// commits or rolls back with, and loads the crosswalk exactly once for the whole release rather than
// once per finding the way a loop of ComposedNISTControls calls would.
func composeNISTControls(
	ctx context.Context, q querier, s *Store, crosswalk compliance.NISTCrosswalk, findingID string,
) ([]compliance.ComposedControl, error) {
	cwes, err := findingCWEs(ctx, q, s, findingID)
	if err != nil {
		return nil, err
	}
	derived := compliance.DeriveNISTControls(crosswalk, cwes)

	stored, err := listComplianceControlOverrides(ctx, q, findingID)
	if err != nil {
		return nil, err
	}
	overrides := make([]compliance.Override, 0, len(stored))
	for _, o := range stored {
		ov := compliance.Override{Framework: o.Framework, Control: o.Control, Op: o.Op, Condition: o.Condition}
		if o.Relation != nil {
			ov.Relation = *o.Relation
		}
		if o.Confidence != nil {
			ov.Confidence = *o.Confidence
		}
		overrides = append(overrides, ov)
	}

	return compliance.ComposeControls(compliance.FrameworkNIST80053, derived, overrides), nil
}

// freezeComplianceControlsAtRelease writes reportID's own generated_report_compliance_control rows,
// ReleaseGeneratedReport's own helper (report.go) -- see that function's doc comment for the design
// this implements. Idempotent per report, the same "only the first time" shape
// fixRemediationDueOnForFirstRelease already gives remediation_due_on: a report already carrying
// frozen rows (a re-release after a withdraw) is left exactly as it was first frozen, never
// recomputed against whatever the catalogue or a finding's own overrides say today -- "o congelado
// fica congelado" applies to this table exactly as much as it does to finding_revision.
// reportID's own manifest is joined through generated_report_revision -> finding_revision to reach
// the finding ids it covers, the identical join fixRemediationDueOnForFirstRelease already uses.
func freezeComplianceControlsAtRelease(ctx context.Context, tx *sql.Tx, s *Store, reportID string) error {
	var already int
	if err := tx.QueryRowContext(ctx,
		`SELECT count(*) FROM generated_report_compliance_control WHERE report_id = ?`, reportID,
	).Scan(&already); err != nil {
		return fmt.Errorf("check frozen compliance controls of report %s: %w", reportID, err)
	}
	if already > 0 {
		return nil
	}

	rows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT fr.finding_id
		FROM generated_report_revision grr
		JOIN finding_revision fr ON fr.id = grr.revision_id
		WHERE grr.report_id = ?`, reportID)
	if err != nil {
		return fmt.Errorf("list findings of report %s: %w", reportID, err)
	}
	var findingIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return errors.Join(fmt.Errorf("scan finding id of report %s: %w", reportID, err), rows.Close())
		}
		findingIDs = append(findingIDs, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("list findings of report %s: %w", reportID, err)
	}
	if len(findingIDs) == 0 {
		return nil
	}

	crosswalk, err := compliance.LoadNISTCrosswalk()
	if err != nil {
		return fmt.Errorf("freeze compliance controls of report %s: %w", reportID, err)
	}

	for _, findingID := range findingIDs {
		controls, err := composeNISTControls(ctx, tx, s, crosswalk, findingID)
		if err != nil {
			return fmt.Errorf("freeze compliance controls of finding %s: %w", findingID, err)
		}
		for _, c := range controls {
			id := s.ids.NewULID(time.Now().UTC())
			curated := 0
			if c.Curated {
				curated = 1
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO generated_report_compliance_control
					(id, report_id, finding_id, framework, control, relation, confidence, condition,
					 curated, crosswalk_version, nist_revision, cwe_version)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				id, reportID, findingID, c.Framework, c.ControlID, c.Relation, c.Confidence, c.Condition,
				curated, crosswalk.Version, crosswalk.NISTRevision, crosswalk.CWEVersion,
			); err != nil {
				return fmt.Errorf(
					"insert frozen compliance control %s/%s of finding %s: %w", c.Framework, c.ControlID, findingID, err)
			}
		}
	}
	return nil
}

// GeneratedReportComplianceControl is one row generated_report_compliance_control froze at release
// time (freezeComplianceControlsAtRelease), mirroring migrations/0022's own table column for column:
// the composed control's own shape plus which report it was frozen for and the crosswalk provenance
// current as of that release. Unlike ComposedNISTControls' own live result, every field here is
// exactly what a specific, already-released report said, permanently -- reading it again next year
// returns the same rows even if the crosswalk or a finding's own overrides have changed since.
type GeneratedReportComplianceControl struct {
	ID, ReportID, FindingID                    string
	Framework, Control                         string
	Relation, Confidence, Condition            string
	Curated                                    bool
	CrosswalkVersion, NISTRevision, CWEVersion string
}

// ListGeneratedReportComplianceControls returns every compliance control reportID's own release
// froze, across every finding in its manifest, ordered for deterministic display.
func (s *Store) ListGeneratedReportComplianceControls(
	ctx context.Context, reportID string,
) (out []GeneratedReportComplianceControl, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, report_id, finding_id, framework, control, relation, confidence, condition,
		       curated, crosswalk_version, nist_revision, cwe_version
		FROM generated_report_compliance_control
		WHERE report_id = ?
		ORDER BY finding_id, framework, control`, reportID)
	if err != nil {
		return nil, fmt.Errorf("store: list frozen compliance controls of report %s: %w", reportID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var c GeneratedReportComplianceControl
		var curated int
		if err := rows.Scan(
			&c.ID, &c.ReportID, &c.FindingID, &c.Framework, &c.Control, &c.Relation, &c.Confidence, &c.Condition,
			&curated, &c.CrosswalkVersion, &c.NISTRevision, &c.CWEVersion,
		); err != nil {
			return nil, fmt.Errorf("store: list frozen compliance controls of report %s: %w", reportID, err)
		}
		c.Curated = curated != 0
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list frozen compliance controls of report %s: %w", reportID, err)
	}
	return out, nil
}

// NISTProvenanceForReport resolves reportID's own document-level crosswalk provenance for
// internal/report/loader.go (task COMPLIANCE-FROZEN-PROVENANCE): released is true once reportID has
// been released at least once (store.GeneratedReport.ReleasedAt), in which case crosswalkVersion,
// nistRevision and cweVersion are exactly what freezeComplianceControlsAtRelease froze for it --
// empty when that release's own manifest derived zero controls across every finding, which is not an
// error, just nothing to cite. Every row a single release ever writes shares the same three values
// (freezeComplianceControlsAtRelease loads the crosswalk once per release, not once per row), so any
// one row answers for the whole report; LIMIT 1 is deliberate, not an arbitrary pick.
//
// released is false for a report never yet released -- the three strings are then always empty and
// meaningless, and the caller (LoadInput) is expected to fall back to the live crosswalk, exactly its
// own existing, correct behaviour for a draft. The caller must never treat "released but nothing
// frozen" and "not released" the same way: the first still means "use these three strings, even
// though empty" (buildNISTProvenance's own tudo-ou-nada rule then omits the whole provenance line,
// never a partial citation), the second means "use the live crosswalk instead" -- collapsing the two
// would either wrongly cite the live crosswalk for an already-released report, or wrongly blank the
// provenance of a report still in draft.
func (s *Store) NISTProvenanceForReport(
	ctx context.Context, engagementID, reportID string,
) (crosswalkVersion, nistRevision, cweVersion string, released bool, err error) {
	r, err := s.GetGeneratedReport(ctx, engagementID, reportID)
	if err != nil {
		return "", "", "", false, fmt.Errorf("store: NIST provenance of report %s: %w", reportID, err)
	}
	if r.ReleasedAt == nil {
		return "", "", "", false, nil
	}

	err = s.db.QueryRowContext(ctx, `
		SELECT crosswalk_version, nist_revision, cwe_version
		FROM generated_report_compliance_control
		WHERE report_id = ?
		LIMIT 1`, reportID,
	).Scan(&crosswalkVersion, &nistRevision, &cweVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", "", true, nil
	}
	if err != nil {
		return "", "", "", true, fmt.Errorf("store: NIST provenance of report %s: %w", reportID, err)
	}
	return crosswalkVersion, nistRevision, cweVersion, true, nil
}

// ComplianceReviewFinding is one finding's own live, composed compliance-controls view, as the
// release checkpoint (task COMPLIANCE-OVERRIDE-CHECKPOINT section 4) presents it to the DPO before
// releasing: DisplayID and Title so the review list is readable without a second lookup per finding,
// Controls exactly what ComposedNISTControls itself would return.
type ComplianceReviewFinding struct {
	FindingID, DisplayID, Title string
	Controls                    []compliance.ComposedControl
}

// ComplianceReviewForRelease returns reportID's own manifest, one entry per finding, each with its
// current composed NIST controls -- always live, since this runs strictly before release: the
// review step this backs is what a DPO reads before deciding to release, not after, so there is no
// frozen table to read from yet (that only exists once ReleaseGeneratedReport itself has run).
// Scoped to engagementID with the same belonging check every report read in this package applies.
func (s *Store) ComplianceReviewForRelease(
	ctx context.Context, engagementID, reportID string,
) ([]ComplianceReviewFinding, error) {
	if err := requireReportInEngagement(ctx, s.db, engagementID, reportID); err != nil {
		return nil, fmt.Errorf("store: compliance review of report %s: %w", reportID, err)
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT f.id, f.display_id, f.title
		FROM generated_report_revision grr
		JOIN finding_revision fr ON fr.id = grr.revision_id
		JOIN finding f ON f.id = fr.finding_id
		WHERE grr.report_id = ?
		ORDER BY f.display_id`, reportID)
	if err != nil {
		return nil, fmt.Errorf("store: compliance review of report %s: %w", reportID, err)
	}
	var findings []ComplianceReviewFinding
	for rows.Next() {
		var rf ComplianceReviewFinding
		if err := rows.Scan(&rf.FindingID, &rf.DisplayID, &rf.Title); err != nil {
			return nil, errors.Join(
				fmt.Errorf("store: compliance review of report %s: scan finding: %w", reportID, err), rows.Close())
		}
		findings = append(findings, rf)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, fmt.Errorf("store: compliance review of report %s: %w", reportID, err)
	}
	if len(findings) == 0 {
		return nil, nil
	}

	crosswalk, err := compliance.LoadNISTCrosswalk()
	if err != nil {
		return nil, fmt.Errorf("store: compliance review of report %s: %w", reportID, err)
	}
	for i := range findings {
		controls, err := composeNISTControls(ctx, s.db, s, crosswalk, findings[i].FindingID)
		if err != nil {
			return nil, fmt.Errorf(
				"store: compliance review of report %s: finding %s: %w", reportID, findings[i].FindingID, err)
		}
		findings[i].Controls = controls
	}
	return findings, nil
}
