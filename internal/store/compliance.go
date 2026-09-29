// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mentesan/peart/internal/compliance"
)

// optInComplianceFrameworks is the closed set of framework identifiers
// SetEngagementComplianceFrameworks accepts as a per-engagement opt-in row: compliance.FrameworkLGPD
// and compliance.FrameworkGDPR today. compliance.FrameworkNIST80053 is deliberately absent -- it is
// never a row in engagement_compliance_framework, see GetEnabledComplianceFrameworks' own doc
// comment -- so naming it here is rejected with ErrComplianceFrameworkAlwaysOn, not silently treated
// as unknown. Mirrors internal/httpapi/compliance.go's own optInComplianceFrameworks var, kept
// separate on purpose: this is the store's own independent validation, not a shared reference to the
// HTTP layer's copy, the same defense-in-depth SetEngagementFrameworks already gives
// ErrUnknownFramework against a caller that skipped the HTTP layer entirely.
var optInComplianceFrameworks = map[string]bool{
	compliance.FrameworkLGPD: true,
	compliance.FrameworkGDPR: true,
}

// ErrComplianceFrameworkAlwaysOn means SetEngagementComplianceFrameworks was asked to toggle
// compliance.FrameworkNIST80053. NIST is implicit and always part of the enabled set (see
// GetEnabledComplianceFrameworks), never a per-engagement opt-in row, so naming it here is a
// validation error, not a silently accepted no-op or a duplicate row.
var ErrComplianceFrameworkAlwaysOn = errors.New("store: NIST-800-53 is always enabled and cannot be toggled")

// ErrUnknownComplianceFramework means SetEngagementComplianceFrameworks was asked to enable a
// framework outside optInComplianceFrameworks. A future framework (a third privacy law, ISO 27001)
// is added by extending that set, never by relaxing this check.
var ErrUnknownComplianceFramework = errors.New("store: not a known opt-in compliance framework")

// GetEnabledComplianceFrameworks returns the full set of compliance frameworks engagementID has
// enabled: compliance.FrameworkNIST80053 always first, since NIST is the installation's own
// always-on baseline and never a row in engagement_compliance_framework (docs/data-model.md section
// 8's own note on this table explains why: an explicit NIST row would have to be seeded in both
// CreateEngagement and the engagement clone, and would force a distinction between "no opt-in
// frameworks" and "never configured" that the implicit model never needs to draw), followed by
// engagementID's own opt-in rows in a stable, deterministic order (alphabetical, via ORDER BY) with
// no duplicate. An engagement with no rows returns exactly {NIST-800-53} -- "só NIST," the same
// behaviour every engagement created before this table existed already has, unconditionally.
//
// The caller is expected to have already confirmed engagementID exists and is visible to the actor
// (requireEngagement, the same precondition ListEngagementFrameworks relies its own caller for):
// this is a plain read with no existence check of its own, and would otherwise return {NIST-800-53}
// for a made-up id, indistinguishable from a real engagement with no opt-in rows.
//
// Extension point for a future NIST-disable feature (a privacy-only engagement, a real want not yet
// asked for): that would replace this implicit-always-NIST model with an explicit set, most likely
// by writing compliance.FrameworkNIST80053 itself as an ordinary opt-in row and dropping the
// unconditional prefix below -- not by adding a second flag alongside the existing one.
func (s *Store) GetEnabledComplianceFrameworks(ctx context.Context, engagementID string) ([]string, error) {
	return getEnabledComplianceFrameworks(ctx, s.db, engagementID)
}

// getEnabledComplianceFrameworks is GetEnabledComplianceFrameworks' own tx-agnostic core (task
// SELECTION-2-FREEZE): freezeComplianceControlsAtRelease calls this inside the same transaction the
// release itself commits or rolls back with, so the frameworks a release freezes are exactly the set
// enabled at that instant, atomic with the release -- never a separate, unguarded read that could
// observe a different set than the rows it goes on to write.
func getEnabledComplianceFrameworks(ctx context.Context, q querier, engagementID string) (out []string, err error) {
	rows, err := q.QueryContext(ctx,
		`SELECT framework FROM engagement_compliance_framework WHERE engagement_id = ? ORDER BY framework`,
		engagementID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: enabled compliance frameworks of engagement %s: %w", engagementID, err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	out = []string{compliance.FrameworkNIST80053}
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			return nil, fmt.Errorf("store: enabled compliance frameworks of engagement %s: %w", engagementID, err)
		}
		// Defensive: SetEngagementComplianceFrameworks never writes NIST as a row, so this never
		// fires against data this package itself wrote, only against a hypothetical row written some
		// other way -- skipping it here is what keeps the promise of no duplicate in that case too.
		if f == compliance.FrameworkNIST80053 {
			continue
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: enabled compliance frameworks of engagement %s: %w", engagementID, err)
	}
	return out, nil
}

// SetEngagementComplianceFrameworks replaces engagementID's own opt-in compliance-framework rows
// with exactly frameworks, deduplicated, inside one transaction (delete-then-insert, the same shape
// SetEngagementFrameworks already gives engagement_framework). An empty frameworks is valid and
// means "opt out of everything, only NIST" -- clearing the table, not an error.
//
// Returns ErrNotFound if engagementID does not name an existing Engagement, ErrComplianceFrameworkAlwaysOn
// if frameworks names compliance.FrameworkNIST80053 (never a toggle), or ErrUnknownComplianceFramework
// naming the first offending value if frameworks names anything outside optInComplianceFrameworks.
// Callers read the resulting enabled set back with GetEnabledComplianceFrameworks rather than this
// function returning it directly, since GetEnabledComplianceFrameworks alone knows how to prepend
// the implicit NIST baseline.
func (s *Store) SetEngagementComplianceFrameworks(ctx context.Context, engagementID string, frameworks []string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx,
			`SELECT count(*) FROM engagement WHERE id = ?`, engagementID,
		).Scan(&exists); err != nil {
			return fmt.Errorf("check engagement %s exists: %w", engagementID, err)
		}
		if exists == 0 {
			return ErrNotFound
		}

		deduped := make([]string, 0, len(frameworks))
		seen := make(map[string]bool, len(frameworks))
		for _, f := range frameworks {
			if seen[f] {
				continue
			}
			seen[f] = true
			deduped = append(deduped, f)
		}

		for _, f := range deduped {
			if f == compliance.FrameworkNIST80053 {
				return fmt.Errorf("%w: %s", ErrComplianceFrameworkAlwaysOn, f)
			}
			if !optInComplianceFrameworks[f] {
				return fmt.Errorf("%w: %s", ErrUnknownComplianceFramework, f)
			}
		}

		if _, err := tx.ExecContext(ctx,
			`DELETE FROM engagement_compliance_framework WHERE engagement_id = ?`, engagementID,
		); err != nil {
			return fmt.Errorf("clear compliance frameworks of engagement %s: %w", engagementID, err)
		}
		for _, f := range deduped {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO engagement_compliance_framework (engagement_id, framework) VALUES (?, ?)`,
				engagementID, f,
			); err != nil {
				return fmt.Errorf("insert compliance framework %s of engagement %s: %w", f, engagementID, err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: set compliance frameworks of engagement %s: %w", engagementID, err)
	}
	return nil
}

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

// FindingCWEs returns the distinct CWE ids of findingID's own classification -- the union of what the
// pentester curated, what its linked techniques map, and less what it excludes -- which is the live
// input compliance.DeriveNISTControls and DerivePrivacyNexuses both resolve into a finding's own
// controls.
//
// The classification, not one of its sources. This used to walk the linked techniques and read their
// mappings directly, which made it the last surviving duplicate of "what is this finding" after the
// mappings series removed the others, and it showed: excluding a CWE took the code off the card and
// out of the report while the NIST control derived from it stayed. Anything deriving from what a
// finding IS has to read the conclusion.
//
// Both directions, deliberately. An excluded CWE stops deriving, and a hand-curated CWE starts --
// the latter did not happen before. If the classification is the authority, it is the authority both
// ways; that is the rule, not a tolerated side effect.
func (s *Store) FindingCWEs(ctx context.Context, findingID string) ([]string, error) {
	cwes, err := findingCWEs(ctx, s.db, s, findingID)
	if err != nil {
		return nil, fmt.Errorf("store: list CWEs of finding %s: %w", findingID, err)
	}
	return cwes, nil
}

// findingCWEs is FindingCWEs' own tx-agnostic core, taking a querier so a caller inside a transaction
// (the release-time freeze) reads the same snapshot the rest of its own transaction commits or rolls
// back with.
//
// It calls findingUnionMappings rather than assembling the three parts again: the whole point of
// reading the classification is that there is one place where the classification is decided, and a
// second assembly here would be the drift this change exists to end.
//
// Only the cwe taxonomy. The union speaks in four -- cwe, owasp, capec, other -- and the crosswalks
// key on CWE ids alone, so an ASVS or WSTG code entering here would be looked up as though it were
// one and match nothing at best. A curated code the crosswalk does not know derives nothing and that
// is the whole of it: silence, not an error. The pentester wrote a valid classification this
// crosswalk has no entry for, and stopping the screen over that would be out of all proportion.
func findingCWEs(ctx context.Context, q querier, s *Store, findingID string) ([]string, error) {
	union, err := findingUnionMappings(ctx, q, s, findingID)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]bool, len(union))
	var cwes []string
	for _, m := range union {
		if m.Taxonomy != "cwe" || seen[m.Code] {
			continue
		}
		seen[m.Code] = true
		cwes = append(cwes, m.Code)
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

// ComposedPrivacyArticles returns findingID's own derived LGPD or GDPR article view:
// DerivePrivacyNexuses's live output, resolved to framework's own law-specific articles via
// ResolveArticles, scoped to engagementID. Derive-only, unlike ComposedNISTControls: LGPD and GDPR
// have no override route yet (task PRIVACY-CROSSWALK's own explicit boundary --
// httpapi's validComplianceFrameworks stays {NIST}), so there is no compliance.ComposeControls step
// here, only a direct DerivedArticle -> ComposedControl mapping, every entry Curated false. framework
// must be compliance.FrameworkLGPD or compliance.FrameworkGDPR; ComposedControlsForFramework is the
// only caller, and it only ever reaches this function with one of the two.
func (s *Store) ComposedPrivacyArticles(
	ctx context.Context, engagementID, findingID, framework string,
) ([]compliance.ComposedControl, error) {
	if err := requireFindingInEngagement(ctx, s.db, engagementID, findingID); err != nil {
		return nil, fmt.Errorf("store: compose %s articles of finding %s: %w", framework, findingID, err)
	}
	crosswalk, err := compliance.LoadPrivacyCrosswalk()
	if err != nil {
		return nil, fmt.Errorf("store: compose %s articles of finding %s: %w", framework, findingID, err)
	}
	table, err := compliance.LoadNexusArticleTable()
	if err != nil {
		return nil, fmt.Errorf("store: compose %s articles of finding %s: %w", framework, findingID, err)
	}
	controls, err := composePrivacyArticles(ctx, s.db, s, crosswalk, table, framework, findingID)
	if err != nil {
		return nil, fmt.Errorf("store: compose %s articles of finding %s: %w", framework, findingID, err)
	}
	return controls, nil
}

// composePrivacyArticles is ComposedPrivacyArticles' own tx-agnostic core, taking both a querier and
// the privacy crosswalk/nexus-article table already loaded by the caller: freezeComplianceControlsAtRelease
// (report.go) calls this once per finding per enabled privacy framework, inside the same transaction
// the release itself commits or rolls back with, and loads both catalogues exactly once for the whole
// release rather than once per finding -- the same shape composeNISTControls already follows for
// nistCrosswalk.
func composePrivacyArticles(
	ctx context.Context, q querier, s *Store,
	crosswalk compliance.PrivacyCrosswalk, table compliance.NexusArticleTable, framework, findingID string,
) ([]compliance.ComposedControl, error) {
	cwes, err := findingCWEs(ctx, q, s, findingID)
	if err != nil {
		return nil, err
	}
	nexuses := compliance.DerivePrivacyNexuses(crosswalk, cwes)
	articles := compliance.ResolveArticles(framework, table, nexuses)

	out := make([]compliance.ComposedControl, 0, len(articles))
	for _, a := range articles {
		out = append(out, compliance.ComposedControl{
			Framework: a.Framework, ControlID: a.Article, Confidence: a.Confidence, Condition: a.Condition,
		})
	}
	return out, nil
}

// ComposedControlsForFramework is the one dispatch point task SELECTION-2 adds so the report's own
// live compliance path (internal/report/loader.go) can iterate GetEnabledComplianceFrameworks'
// return value without a framework-specific call at each site. compliance.FrameworkNIST80053 reaches
// ComposedNISTControls, compliance.FrameworkLGPD/FrameworkGDPR reach ComposedPrivacyArticles (task
// PRIVACY-CROSSWALK); every other enabled framework returns nil, nil, a legitimate "nothing composed
// yet," not an error. Extending this to a new framework is one more case here, nowhere else the
// report path has to change.
func (s *Store) ComposedControlsForFramework(
	ctx context.Context, engagementID, findingID, framework string,
) ([]compliance.ComposedControl, error) {
	switch framework {
	case compliance.FrameworkNIST80053:
		return s.ComposedNISTControls(ctx, engagementID, findingID)
	case compliance.FrameworkLGPD, compliance.FrameworkGDPR:
		return s.ComposedPrivacyArticles(ctx, engagementID, findingID, framework)
	default:
		return nil, nil
	}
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

// composeControlsForFramework is freezeComplianceControlsAtRelease's own tx-level dispatch, mirroring
// ComposedControlsForFramework's own shape one for one (task SELECTION-2-FREEZE, extended by task
// PRIVACY-CROSSWALK): NIST-800-53 reaches composeNISTControls, unchanged; LGPD/GDPR reach
// composePrivacyArticles; any other enabled framework returns nil, nil, the identical "nothing
// composed yet" the live dispatch already gives it, so the freeze loop below simply writes no row for
// it. nistCrosswalk/privacyCrosswalk/nexusArticleTable are loaded once for the whole release
// (freezeComplianceControlsAtRelease's own caller), not once per finding; privacyCrosswalk and
// nexusArticleTable are the zero value whenever neither LGPD nor GDPR is enabled, never dereferenced
// in that case since this dispatch only reaches the privacy case when one of them is the framework
// being frozen, which only happens when it is in the enabled set the caller loaded them for.
func composeControlsForFramework(
	ctx context.Context, q querier, s *Store, framework, findingID string,
	nistCrosswalk compliance.NISTCrosswalk,
	privacyCrosswalk compliance.PrivacyCrosswalk, nexusArticleTable compliance.NexusArticleTable,
) ([]compliance.ComposedControl, error) {
	switch framework {
	case compliance.FrameworkNIST80053:
		return composeNISTControls(ctx, q, s, nistCrosswalk, findingID)
	case compliance.FrameworkLGPD, compliance.FrameworkGDPR:
		return composePrivacyArticles(ctx, q, s, privacyCrosswalk, nexusArticleTable, framework, findingID)
	default:
		return nil, nil
	}
}

// frozenProvenanceAxesForFramework returns the three provenance axes freezeComplianceControlsAtRelease
// stamps on every row it inserts for framework, from crosswalks already loaded once for the whole
// release. nist_revision has no meaning outside NIST (compliance.ComposedControl's own
// framework-scoped shape) and is always empty for anything else, including LGPD/GDPR: a privacy row's
// crosswalk_version and cwe_version come from privacyCrosswalk instead of nistCrosswalk (task
// PRIVACY-CROSSWALK), but nist_revision stays empty since privacy has no equivalent axis of its own.
// The third citable privacy axis, the law reference itself (LawLGPD/LawGDPR), is not stored here at
// all: it is a fixed Go constant, never versioned per release, so a report writer resolves it purely
// from framework at render time (buildComplianceProvenance's own privacy case) rather than freezing
// it into a column that would only ever hold one of two unchanging values.
func frozenProvenanceAxesForFramework(
	framework string, nistCrosswalk compliance.NISTCrosswalk, privacyCrosswalk compliance.PrivacyCrosswalk,
) (crosswalkVersion, nistRevision, cweVersion string) {
	switch framework {
	case compliance.FrameworkNIST80053:
		return nistCrosswalk.Version, nistCrosswalk.NISTRevision, nistCrosswalk.CWEVersion
	case compliance.FrameworkLGPD, compliance.FrameworkGDPR:
		return privacyCrosswalk.Version, "", privacyCrosswalk.CWEVersion
	default:
		return "", "", ""
	}
}

// hasEnabledPrivacyFramework reports whether frameworks names LGPD or GDPR -- the guard
// freezeComplianceControlsAtRelease uses to decide whether the privacy catalogues are worth loading
// at all for this release. An engagement that never opts into either (every engagement before task
// PRIVACY-CROSSWALK, and every {NIST}-only one after it) never touches either embedded file.
func hasEnabledPrivacyFramework(frameworks []string) bool {
	for _, f := range frameworks {
		if f == compliance.FrameworkLGPD || f == compliance.FrameworkGDPR {
			return true
		}
	}
	return false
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
//
// engagementID is read once for the whole release, and the enabled framework set with it
// (getEnabledComplianceFrameworks, task SELECTION-2-FREEZE) -- inside this same transaction, so the
// set a release freezes is exactly what was enabled at that instant, atomic with the release itself.
// Toggling a framework on or off after this release runs never touches what it already froze, the
// same "o congelado fica congelado" guarantee every other frozen field in this table already gives.
func freezeComplianceControlsAtRelease(ctx context.Context, tx *sql.Tx, s *Store, engagementID, reportID string) error {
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

	enabledFrameworks, err := getEnabledComplianceFrameworks(ctx, tx, engagementID)
	if err != nil {
		return fmt.Errorf("freeze compliance controls of report %s: %w", reportID, err)
	}

	nistCrosswalk, err := compliance.LoadNISTCrosswalk()
	if err != nil {
		return fmt.Errorf("freeze compliance controls of report %s: %w", reportID, err)
	}

	// privacyCrosswalk/nexusArticleTable are loaded once for the whole release too, but only when
	// LGPD or GDPR is actually part of the enabled set this release captured above -- the ordinary
	// {NIST}-only release never touches either embedded file (task PRIVACY-CROSSWALK).
	var privacyCrosswalk compliance.PrivacyCrosswalk
	var nexusArticleTable compliance.NexusArticleTable
	if hasEnabledPrivacyFramework(enabledFrameworks) {
		privacyCrosswalk, err = compliance.LoadPrivacyCrosswalk()
		if err != nil {
			return fmt.Errorf("freeze compliance controls of report %s: %w", reportID, err)
		}
		nexusArticleTable, err = compliance.LoadNexusArticleTable()
		if err != nil {
			return fmt.Errorf("freeze compliance controls of report %s: %w", reportID, err)
		}
	}

	for _, findingID := range findingIDs {
		for _, framework := range enabledFrameworks {
			controls, err := composeControlsForFramework(
				ctx, tx, s, framework, findingID, nistCrosswalk, privacyCrosswalk, nexusArticleTable,
			)
			if err != nil {
				return fmt.Errorf("freeze %s controls of finding %s: %w", framework, findingID, err)
			}
			crosswalkVersion, nistRevision, cweVersion := frozenProvenanceAxesForFramework(
				framework, nistCrosswalk, privacyCrosswalk,
			)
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
					curated, crosswalkVersion, nistRevision, cweVersion,
				); err != nil {
					return fmt.Errorf(
						"insert frozen compliance control %s/%s of finding %s: %w", c.Framework, c.ControlID, findingID, err)
				}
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

// FrameworkProvenance is one compliance framework's own crosswalk provenance -- the three axes a
// report's own provenance line cites for that framework, generalizing what was, before task
// SELECTION-2-FREEZE, a single triple assumed to hold for the whole document. NISTRevision has no
// meaning outside compliance.FrameworkNIST80053 and is empty for any other framework, the same shape
// generated_report_compliance_control's own nist_revision column already gives a non-NIST row.
type FrameworkProvenance struct {
	CrosswalkVersion, NISTRevision, CWEVersion string
}

// ComplianceProvenanceForReport resolves reportID's own frozen crosswalk provenance, one
// FrameworkProvenance per framework the release actually froze rows for
// (freezeComplianceControlsAtRelease), replacing NISTProvenanceForReport's own single, document-level
// triple (task SELECTION-2-FREEZE): "every row shares the same three values" only holds within one
// framework's own rows, not across the whole report, once a second framework can ever be frozen --
// NIST and a privacy framework (task PRIVACY-CROSSWALK) would have unrelated crosswalks and versions,
// and privacy has no nist_revision at all. Every real engagement today still resolves to at most
// {NIST-800-53} in the returned map (privacy has no compositor yet, task PRIVACY-CROSSWALK), so this
// is a structural generalization, not a behavioural one, for the only framework that exists in
// practice.
//
// released is true once reportID has been released at least once (store.GeneratedReport.ReleasedAt).
// A framework absent from the returned map, for a released report, means that framework froze
// nothing at that release -- not an error, just nothing to cite for it (buildComplianceProvenance's
// own tudo-ou-nada rule then omits that framework's whole provenance line). released is false for a
// report never yet released -- the map is then always empty and meaningless, and the caller
// (LoadInput) is expected to fall back to the live crosswalk, its own existing, correct behaviour for
// a draft. The caller must never treat "released but this framework froze nothing" and "not
// released" the same way: the first still means "these are the frozen axes, even when absent," the
// second means "use the live crosswalk instead" -- collapsing the two would either wrongly cite the
// live crosswalk for an already-released report, or wrongly blank the provenance of a report still in
// draft.
func (s *Store) ComplianceProvenanceForReport(
	ctx context.Context, engagementID, reportID string,
) (out map[string]FrameworkProvenance, released bool, err error) {
	r, err := s.GetGeneratedReport(ctx, engagementID, reportID)
	if err != nil {
		return nil, false, fmt.Errorf("store: compliance provenance of report %s: %w", reportID, err)
	}
	if r.ReleasedAt == nil {
		return nil, false, nil
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT framework, crosswalk_version, nist_revision, cwe_version
		FROM generated_report_compliance_control
		WHERE report_id = ?`, reportID,
	)
	if err != nil {
		return nil, true, fmt.Errorf("store: compliance provenance of report %s: %w", reportID, err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	out = make(map[string]FrameworkProvenance)
	for rows.Next() {
		var framework string
		var p FrameworkProvenance
		if err := rows.Scan(&framework, &p.CrosswalkVersion, &p.NISTRevision, &p.CWEVersion); err != nil {
			return nil, true, fmt.Errorf("store: compliance provenance of report %s: %w", reportID, err)
		}
		out[framework] = p
	}
	if err := rows.Err(); err != nil {
		return nil, true, fmt.Errorf("store: compliance provenance of report %s: %w", reportID, err)
	}
	return out, true, nil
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
