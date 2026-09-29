// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// Finding is the mutable working copy of a finding: the row a pentester edits day to day.
// Published, client-facing content is a separate, immutable thing entirely -- a snapshot in
// finding_revision, produced by the publish flow (a later task) -- and nothing here writes to it.
type Finding struct {
	ID           string
	EngagementID string
	AssetID      string
	// Seq and DisplayID are assigned once, by CreateFinding or CreateFindingFromLibraryItem, from
	// the engagement's own counter, and are absent from FindingInput: there is no update path that
	// could change either.
	Seq       int
	DisplayID string

	Title    string
	Class    domain.FindingClass
	Severity domain.Severity

	SeverityAdjusted     *domain.Severity
	SeverityAdjustReason string
	SeverityAdjustedBy   *string
	SeverityAdjustedAt   *string

	CVSSVector *string
	CVSSScore  *float64

	// VerificationStatus is derived from the finding's retest history and is written only by the
	// retest service (a later task); it has no counterpart in FindingInput.
	VerificationStatus domain.VerificationStatus

	Disposition       domain.Disposition
	DispositionReason string
	DispositionBy     *string
	DispositionAt     *string

	// RemediationDueDays is the number of days the client has to remediate, counted from report
	// delivery: auto-defaulted by severity at creation (domain.Severity.DefaultRemediationDueDays),
	// always editable afterward. RemediationDueOn is the derived absolute date: nil until the
	// finding is first included in a released report, written exactly once, by
	// ReleaseGeneratedReport in report.go, and never touched by anything else -- see that function's
	// own doc comment and docs/data-model.md section 5. Neither field has a counterpart the other
	// way: RemediationDueDays never appears in a SELECT that also computes an overdue expression, and
	// RemediationDueOn is never part of FindingInput.
	RemediationDueDays *int
	RemediationDueOn   *string

	ExecutiveSummary     string
	TechnicalDescription string
	Recommendation       string
	// Risk is the business exposure this finding creates -- what the organization stands to lose --
	// distinct from TechnicalDescription (the "what") and from the occasional DeepeningImpact
	// (which elaborates the technical consequence). Client-facing, optional, rendered only when
	// non-empty: unlike ExecutiveSummary/TechnicalDescription/Recommendation, it is never required
	// by domain.FindingSnapshot.Validate.
	Risk                  string
	ReferencesNote        string
	DefenseNote           string
	DeepeningImpact       string
	ChainNote             string
	ExploitationSteps     string
	ReproductionChecklist string
	ObjectionDraft        string
	PresentationNotes     string

	OriginTestCaseID *string

	// OriginTechniqueID and OriginStepID are set once, at creation, only by
	// CreateFindingFromTechnique (finding_from_technique.go): which technique and which methodology
	// step the finding was raised from. Like OriginTestCaseID, neither has a counterpart in
	// FindingInput -- an ordinary caller of CreateFinding cannot fabricate them -- and both are nil
	// for a finding that did not come from a technique.
	//
	// They are provenance, not the answer to "what does this finding cover": that is
	// finding_technique, the mutable, ordered list of techniques this finding satisfies (task
	// FINAL-1). These two record where it was born and never change afterward; that list is edited
	// for the life of the finding, and the two are deliberately kept apart.
	OriginTechniqueID *string
	OriginStepID      *string

	// LibraryItemID and LibraryItemVersion are set once, at creation, when the finding came from a
	// library item; they exist for statistics only. Nothing in this package, or any future one,
	// reads through them to re-derive a field: the fields above were copied byte for byte at
	// creation time, and stay whatever they were copied to regardless of what the library item
	// becomes afterward.
	LibraryItemID      *string
	LibraryItemVersion *int

	// PublishedRevisionID is set only by Publish, in publish.go. HasPendingChanges is derived by
	// UpdateFinding from whether PublishedRevisionID is already set, and cleared only by Publish;
	// neither has a counterpart in FindingInput.
	PublishedRevisionID *string
	HasPendingChanges   bool

	Mappings []domain.FindingMapping

	CreatedBy *string
	CreatedAt string
	UpdatedAt string
}

// FindingInput is the subset of Finding a caller supplies on create or update. Like
// EngagementInput and AssetInput, UpdateFinding overwrites every field this struct has: an empty
// value is a value to write, not "leave unchanged".
type FindingInput struct {
	AssetID  string
	Title    string
	Class    domain.FindingClass
	Severity domain.Severity

	SeverityAdjusted     *domain.Severity
	SeverityAdjustReason string
	SeverityAdjustedBy   *string
	SeverityAdjustedAt   *string

	CVSSVector *string
	CVSSScore  *float64

	Disposition       domain.Disposition
	DispositionReason string
	DispositionBy     *string
	DispositionAt     *string

	// RemediationDueDays is the only remediation-deadline field FindingInput carries: RemediationDueOn
	// is derived and cannot be set directly by any caller (see Finding's own doc comment). nil on
	// create means "use domain.Severity.DefaultRemediationDueDays"; nil on update means "no window
	// configured", not "unchanged" -- UpdateFinding overwrites every field, same as every other one.
	RemediationDueDays *int

	ExecutiveSummary      string
	TechnicalDescription  string
	Recommendation        string
	Risk                  string
	ReferencesNote        string
	DefenseNote           string
	DeepeningImpact       string
	ChainNote             string
	ExploitationSteps     string
	ReproductionChecklist string
	ObjectionDraft        string
	PresentationNotes     string

	OriginTestCaseID *string
	Mappings         []domain.FindingMapping
}

// CreateFinding inserts a new Finding in engagementID, scoped to in.AssetID, which must already
// belong to that engagement: a foreign key alone would only prove the asset exists somewhere, not
// that it belongs to the scope being written into, and every write to finding must check belonging
// itself (docs/data-model.md section 6, item 11).
//
// seq and display_id are assigned here, from the engagement's own counter, in the same
// transaction as the insert.
func (s *Store) CreateFinding(ctx context.Context, engagementID string, in FindingInput, createdBy *string) (Finding, error) {
	var f Finding
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireAssetInEngagement(ctx, tx, engagementID, in.AssetID); err != nil {
			return err
		}

		seq, code, err := nextFindingSeq(ctx, tx, engagementID)
		if err != nil {
			return err
		}

		f = newFindingFromInput(s, engagementID, in, createdBy, seq, code, time.Now().UTC())

		if err := insertFinding(ctx, tx, f); err != nil {
			return err
		}
		f.Mappings, err = replaceFindingMappings(ctx, tx, s, f.ID, f.Mappings)
		return err
	})
	if err != nil {
		return Finding{}, fmt.Errorf("store: create finding in engagement %s: %w", engagementID, err)
	}
	return f, nil
}

// newFindingFromInput builds the Finding CreateFinding writes from in, with a fresh id and the seq
// and display_id the caller's own nextFindingSeq call already resolved. Pure -- it touches no
// database itself -- so CreateFindingFromTechnique (finding_from_technique.go) can call it too,
// inside its own transaction, and then set the three origin fields FindingInput has no room for
// before insertFinding ever runs: the exact same construction CreateFinding uses, not a parallel
// copy of it that could drift.
func newFindingFromInput(s *Store, engagementID string, in FindingInput, createdBy *string, seq int, code string, now time.Time) Finding {
	return Finding{
		ID:                    s.ids.NewULID(now),
		EngagementID:          engagementID,
		AssetID:               in.AssetID,
		Seq:                   seq,
		DisplayID:             domain.FindingDisplayID(code, seq),
		Title:                 in.Title,
		Class:                 defaultFindingClass(in.Class),
		Severity:              in.Severity,
		SeverityAdjusted:      in.SeverityAdjusted,
		SeverityAdjustReason:  in.SeverityAdjustReason,
		SeverityAdjustedBy:    in.SeverityAdjustedBy,
		SeverityAdjustedAt:    in.SeverityAdjustedAt,
		CVSSVector:            in.CVSSVector,
		CVSSScore:             in.CVSSScore,
		VerificationStatus:    domain.VerificationOpen,
		Disposition:           defaultDisposition(in.Disposition),
		DispositionReason:     in.DispositionReason,
		DispositionBy:         in.DispositionBy,
		DispositionAt:         in.DispositionAt,
		RemediationDueDays:    remediationDueDaysOrDefault(in.RemediationDueDays, in.Severity),
		ExecutiveSummary:      in.ExecutiveSummary,
		TechnicalDescription:  in.TechnicalDescription,
		Recommendation:        in.Recommendation,
		Risk:                  in.Risk,
		ReferencesNote:        in.ReferencesNote,
		DefenseNote:           in.DefenseNote,
		DeepeningImpact:       in.DeepeningImpact,
		ChainNote:             in.ChainNote,
		ExploitationSteps:     in.ExploitationSteps,
		ReproductionChecklist: in.ReproductionChecklist,
		ObjectionDraft:        in.ObjectionDraft,
		PresentationNotes:     in.PresentationNotes,
		OriginTestCaseID:      in.OriginTestCaseID,
		Mappings:              in.Mappings,
		CreatedBy:             createdBy,
		CreatedAt:             formatTime(now),
		UpdatedAt:             formatTime(now),
	}
}

// remediationDueDaysOrDefault returns days if the caller supplied one, otherwise severity's own
// default (domain.Severity.DefaultRemediationDueDays) -- creation only, per FindingInput's own doc
// comment: UpdateFinding never calls this, an update's nil means no window configured, not "keep the
// default".
func remediationDueDaysOrDefault(days *int, severity domain.Severity) *int {
	if days != nil {
		return days
	}
	d := severity.DefaultRemediationDueDays()
	return &d
}

// libraryItemForCopy is the subset of a library_item row CreateFindingFromLibraryItem copies. It
// is not library CRUD -- that is a later task's job -- just the narrow read this file needs.
type libraryItemForCopy struct {
	Title                string
	Class                string
	Severity             string
	ExecutiveSummary     string
	TechnicalDescription string
	Recommendation       string
	ReferencesNote       string
	DefenseNote          string
	ExploitationSteps    string
	Version              int
}

// CreateFindingFromLibraryItem inserts a new Finding in engagementID, scoped to assetID, seeded
// from libraryItemID: title, class, severity, the summary and recommendation fields, exploitation
// steps, and the item's taxonomy mappings are copied byte for byte at this moment, in the same
// transaction as the rest of the insert. libraryItemID and the item's version at copy time are
// kept on the finding afterward, in LibraryItemID and LibraryItemVersion, only as provenance for
// statistics: library_item_id is declared ON DELETE SET NULL, not RESTRICT, and nothing in this
// package ever reads back through it to re-derive a field. Editing the library item after this
// call has no effect on any finding already created from it -- see
// TestCreateFindingFromLibraryItemIsIndependentOfLaterEdits.
//
// The item's usage_count is incremented in the same transaction: it exists to answer "how often is
// this used", and a copy that created a finding is exactly that.
func (s *Store) CreateFindingFromLibraryItem(ctx context.Context, engagementID, assetID, libraryItemID string, createdBy *string) (Finding, error) {
	var f Finding
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireAssetInEngagement(ctx, tx, engagementID, assetID); err != nil {
			return err
		}

		item, err := readLibraryItemForCopy(ctx, tx, libraryItemID)
		if err != nil {
			return err
		}
		mappings, err := readLibraryItemMappingsForCopy(ctx, tx, libraryItemID)
		if err != nil {
			return err
		}

		seq, code, err := nextFindingSeq(ctx, tx, engagementID)
		if err != nil {
			return err
		}

		now := time.Now().UTC()
		version := item.Version
		f = Finding{
			ID:                   s.ids.NewULID(now),
			EngagementID:         engagementID,
			AssetID:              assetID,
			Seq:                  seq,
			DisplayID:            domain.FindingDisplayID(code, seq),
			Title:                item.Title,
			Class:                domain.FindingClass(item.Class),
			Severity:             domain.Severity(item.Severity),
			VerificationStatus:   domain.VerificationOpen,
			Disposition:          domain.DispositionNone,
			RemediationDueDays:   remediationDueDaysOrDefault(nil, domain.Severity(item.Severity)),
			ExecutiveSummary:     item.ExecutiveSummary,
			TechnicalDescription: item.TechnicalDescription,
			Recommendation:       item.Recommendation,
			ReferencesNote:       item.ReferencesNote,
			DefenseNote:          item.DefenseNote,
			ExploitationSteps:    item.ExploitationSteps,
			LibraryItemID:        &libraryItemID,
			LibraryItemVersion:   &version,
			Mappings:             mappings,
			CreatedBy:            createdBy,
			CreatedAt:            formatTime(now),
			UpdatedAt:            formatTime(now),
		}

		if err := insertFinding(ctx, tx, f); err != nil {
			return err
		}
		stored, err := replaceFindingMappings(ctx, tx, s, f.ID, f.Mappings)
		if err != nil {
			return err
		}
		f.Mappings = stored

		if _, err := tx.ExecContext(ctx,
			`UPDATE library_item SET usage_count = usage_count + 1 WHERE id = ?`, libraryItemID,
		); err != nil {
			return fmt.Errorf("increment usage_count of library item %s: %w", libraryItemID, err)
		}
		return nil
	})
	if err != nil {
		return Finding{}, fmt.Errorf(
			"store: create finding from library item %s in engagement %s: %w", libraryItemID, engagementID, err)
	}
	return f, nil
}

func readLibraryItemForCopy(ctx context.Context, tx *sql.Tx, id string) (libraryItemForCopy, error) {
	var li libraryItemForCopy
	err := tx.QueryRowContext(ctx, `
		SELECT title, class, severity, executive_summary, technical_description, recommendation,
		       references_note, defense_note, exploitation_steps, version
		FROM library_item WHERE id = ?`, id,
	).Scan(&li.Title, &li.Class, &li.Severity, &li.ExecutiveSummary, &li.TechnicalDescription,
		&li.Recommendation, &li.ReferencesNote, &li.DefenseNote, &li.ExploitationSteps, &li.Version)
	if err != nil {
		return libraryItemForCopy{}, fmt.Errorf("read library item %s: %w", id, wrapNotFound(err))
	}
	return li, nil
}

// readLibraryItemMappingsForCopy takes a querier, not only a *sql.Tx: CreateFindingFromLibraryItem
// always calls it inside a transaction, but library.go's own getLibraryItem also needs it outside
// one, for a plain read against s.db.
func readLibraryItemMappingsForCopy(
	ctx context.Context, q querier, itemID string,
) (mappings []domain.FindingMapping, err error) {
	rows, err := q.QueryContext(ctx,
		`SELECT taxonomy, code, label FROM library_item_mapping WHERE item_id = ? ORDER BY taxonomy, code`, itemID)
	if err != nil {
		return nil, fmt.Errorf("read mappings of library item %s: %w", itemID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var m domain.FindingMapping
		if err := rows.Scan(&m.Taxonomy, &m.Code, &m.Label); err != nil {
			return nil, fmt.Errorf("read mappings of library item %s: %w", itemID, err)
		}
		mappings = append(mappings, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read mappings of library item %s: %w", itemID, err)
	}
	return mappings, nil
}

// ImportedFindingSkip is one finding task CLONE-B1's own ImportFindingsForRetest could not import
// into the target engagement, and why: no asset in the target shares the source finding's own asset
// name, or more than one does.
type ImportedFindingSkip struct {
	FindingID string
	Reason    string
}

// ErrImportFindingsDifferentClient means the source and target engagements of
// ImportFindingsForRetest belong to different clients. Importing findings across clients would put
// one client's own vulnerability data into another client's report -- exactly the kind of
// cross-tenant leak docs/security.md's own scoping rules exist to rule out.
var ErrImportFindingsDifferentClient = errors.New("store: source and target engagements belong to different clients")

// ImportFindingsForRetest copies findingIDs -- which must all belong to sourceEngagementID, or the
// whole call fails -- into targetEngagementID, as fresh, clean retest stubs (task CLONE-B1).
// Content (title, class, base severity -- never SeverityAdjusted, the adjustment itself is reset,
// not carried forward -- CVSS, the eleven long-text fields, origin_test_case_id and taxonomy
// mappings) copies verbatim. verification_status, disposition, the severity adjustment and
// remediation_due_days all reset to whatever a brand new finding gets, the same defaults
// insertFinding and remediationDueDaysOrDefault already give CreateFinding's own callers.
// verification_status in particular is never copied from the source: it is derived from retest
// history (domain.DeriveVerificationStatus), and the imported finding has none yet.
//
// Everything else about the source finding -- evidence, retests, published_revision_id,
// has_pending_changes, library item linkage -- stays behind: this copies a finding's own content as
// the starting point for a fresh test cycle, not its history. FindingInput has no field for any of
// those anyway, the same structural guarantee CreateFinding's own callers already rely on; this
// function builds a Finding directly, through the same insertFinding/replaceFindingMappings/
// nextFindingSeq helpers CreateFinding itself calls, rather than going through FindingInput at all,
// since running inside one shared transaction across every finding in the batch is what makes the
// whole import atomic.
//
// Each source finding's own asset is matched into the target by name: source and target must
// already belong to the same client (enforced below), but an asset row is never shared between two
// engagements, so name is the only stable correspondence available (task's own closed decision). No
// asset in the target named the same, or more than one, and that finding is skipped -- reported in
// the returned slice, never created, never a hard error on its own. A hard error (a findingID that
// does not belong to sourceEngagementID, either engagement missing, a client mismatch, a database
// failure) aborts the entire call: nothing is imported, the one-transaction, all-or-nothing shape
// the task's own acceptance criteria name directly.
func (s *Store) ImportFindingsForRetest(
	ctx context.Context, targetEngagementID, sourceEngagementID string, findingIDs []string, createdBy *string,
) (imported []Finding, skipped []ImportedFindingSkip, err error) {
	err = s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		target, err := scanEngagement(ctx, tx, targetEngagementID)
		if err != nil {
			return err
		}
		source, err := scanEngagement(ctx, tx, sourceEngagementID)
		if err != nil {
			return err
		}
		if target.ClientID != source.ClientID {
			return ErrImportFindingsDifferentClient
		}

		sourceAssetNames, err := assetNamesByID(ctx, tx, sourceEngagementID)
		if err != nil {
			return err
		}
		targetAssetIDsByName, err := assetIDsByName(ctx, tx, targetEngagementID)
		if err != nil {
			return err
		}

		for _, findingID := range findingIDs {
			sourceFinding, err := scanFinding(ctx, tx, sourceEngagementID, findingID)
			if err != nil {
				return err
			}

			assetName, ok := sourceAssetNames[sourceFinding.AssetID]
			if !ok {
				return fmt.Errorf("finding %s's own asset %s not found in engagement %s",
					findingID, sourceFinding.AssetID, sourceEngagementID)
			}
			matches := targetAssetIDsByName[assetName]
			switch len(matches) {
			case 0:
				skipped = append(skipped, ImportedFindingSkip{
					FindingID: findingID,
					Reason:    fmt.Sprintf("no asset named %q in the target engagement", assetName),
				})
				continue
			case 1:
				// Exactly one match: proceed to import below.
			default:
				skipped = append(skipped, ImportedFindingSkip{
					FindingID: findingID,
					Reason:    fmt.Sprintf("more than one asset named %q in the target engagement", assetName),
				})
				continue
			}

			seq, code, err := nextFindingSeq(ctx, tx, targetEngagementID)
			if err != nil {
				return err
			}
			now := time.Now().UTC()
			nf := Finding{
				ID:                    s.ids.NewULID(now),
				EngagementID:          targetEngagementID,
				AssetID:               matches[0],
				Seq:                   seq,
				DisplayID:             domain.FindingDisplayID(code, seq),
				Title:                 sourceFinding.Title,
				Class:                 defaultFindingClass(sourceFinding.Class),
				Severity:              sourceFinding.Severity,
				CVSSVector:            sourceFinding.CVSSVector,
				CVSSScore:             sourceFinding.CVSSScore,
				VerificationStatus:    domain.VerificationOpen,
				Disposition:           domain.DispositionNone,
				RemediationDueDays:    remediationDueDaysOrDefault(nil, sourceFinding.Severity),
				ExecutiveSummary:      sourceFinding.ExecutiveSummary,
				TechnicalDescription:  sourceFinding.TechnicalDescription,
				Recommendation:        sourceFinding.Recommendation,
				Risk:                  sourceFinding.Risk,
				ReferencesNote:        sourceFinding.ReferencesNote,
				DefenseNote:           sourceFinding.DefenseNote,
				DeepeningImpact:       sourceFinding.DeepeningImpact,
				ChainNote:             sourceFinding.ChainNote,
				ExploitationSteps:     sourceFinding.ExploitationSteps,
				ReproductionChecklist: sourceFinding.ReproductionChecklist,
				ObjectionDraft:        sourceFinding.ObjectionDraft,
				PresentationNotes:     sourceFinding.PresentationNotes,
				OriginTestCaseID:      sourceFinding.OriginTestCaseID,
				Mappings:              sourceFinding.Mappings,
				CreatedBy:             createdBy,
				CreatedAt:             formatTime(now),
				UpdatedAt:             formatTime(now),
			}
			if err := insertFinding(ctx, tx, nf); err != nil {
				return err
			}
			stored, err := replaceFindingMappings(ctx, tx, s, nf.ID, nf.Mappings)
			if err != nil {
				return err
			}
			nf.Mappings = stored
			imported = append(imported, nf)
		}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf(
			"store: import findings from engagement %s into %s: %w", sourceEngagementID, targetEngagementID, err)
	}
	return imported, skipped, nil
}

// assetNamesByID returns engagementID's own assets, id -> name, for ImportFindingsForRetest to
// resolve a source finding's own asset into the name it must match in the target.
func assetNamesByID(ctx context.Context, q querier, engagementID string) (names map[string]string, err error) {
	rows, err := q.QueryContext(ctx, `SELECT id, name FROM asset WHERE engagement_id = ?`, engagementID)
	if err != nil {
		return nil, fmt.Errorf("list assets of engagement %s: %w", engagementID, err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	names = make(map[string]string)
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("scan asset of engagement %s: %w", engagementID, err)
		}
		names[id] = name
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list assets of engagement %s: %w", engagementID, err)
	}
	return names, nil
}

// assetIDsByName returns engagementID's own assets, name -> every id sharing it: more than one id
// under a key is exactly the ambiguous case ImportFindingsForRetest refuses to guess through.
func assetIDsByName(ctx context.Context, q querier, engagementID string) (byName map[string][]string, err error) {
	rows, err := q.QueryContext(ctx, `SELECT id, name FROM asset WHERE engagement_id = ?`, engagementID)
	if err != nil {
		return nil, fmt.Errorf("list assets of engagement %s: %w", engagementID, err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	byName = make(map[string][]string)
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("scan asset of engagement %s: %w", engagementID, err)
		}
		byName[name] = append(byName[name], id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list assets of engagement %s: %w", engagementID, err)
	}
	return byName, nil
}

// requireAssetInEngagement returns ErrNotFound unless assetID names an Asset that belongs to
// engagementID. It is the check invariant #11 asks for: a foreign key on finding.asset_id alone
// only proves the asset exists somewhere, never that it is the caller's to write into.
func requireAssetInEngagement(ctx context.Context, q querier, engagementID, assetID string) error {
	var exists int
	err := q.QueryRowContext(ctx,
		`SELECT count(*) FROM asset WHERE id = ? AND engagement_id = ?`, assetID, engagementID,
	).Scan(&exists)
	if err != nil {
		return fmt.Errorf("check asset %s belongs to engagement %s: %w", assetID, engagementID, err)
	}
	if exists == 0 {
		return ErrNotFound
	}
	return nil
}

// FindingEngagementID returns the id of the Engagement findingID belongs to, or ErrNotFound. It is
// the one place in this package that reads engagement-scoped data by a bare identifier alone, with
// no engagement already supplied by the caller: api/openapi.yaml addresses a finding through a
// flat path, /findings/{findingId}, unlike asset and coverage which are always reached through
// their engagement's own path segment. It returns nothing about the finding except which
// engagement owns it, so a caller can validate the current session's access to that engagement
// before ever reading real content -- GetFinding still requires and enforces the scope explicitly,
// per invariant #1, so this function only ever narrows what a caller is allowed to ask for next,
// never substitutes for the check itself.
func (s *Store) FindingEngagementID(ctx context.Context, findingID string) (string, error) {
	var engagementID string
	err := s.db.QueryRowContext(ctx, `SELECT engagement_id FROM finding WHERE id = ?`, findingID).Scan(&engagementID)
	if err != nil {
		return "", fmt.Errorf("store: finding engagement of %s: %w", findingID, wrapNotFound(err))
	}
	return engagementID, nil
}

// nextFindingSeq atomically increments engagement.finding_seq and returns the new value together
// with the engagement's code, in one UPDATE ... RETURNING statement. SQLite's own write lock
// serialises concurrent callers through this one statement, so two findings created in the same
// engagement at the same moment still come out with distinct sequence numbers -- proved under
// concurrent goroutines in TestCreateFindingConcurrentSeqIsDistinct -- without this package doing
// any locking of its own.
func nextFindingSeq(ctx context.Context, tx *sql.Tx, engagementID string) (seq int, code string, err error) {
	err = tx.QueryRowContext(ctx,
		`UPDATE engagement SET finding_seq = finding_seq + 1 WHERE id = ? RETURNING finding_seq, code`,
		engagementID,
	).Scan(&seq, &code)
	if err != nil {
		return 0, "", fmt.Errorf("advance finding sequence of engagement %s: %w", engagementID, wrapNotFound(err))
	}
	return seq, code, nil
}

func defaultFindingClass(c domain.FindingClass) domain.FindingClass {
	if c == "" {
		return domain.FindingClassVulnerability
	}
	return c
}

func defaultDisposition(d domain.Disposition) domain.Disposition {
	if d == "" {
		return domain.DispositionNone
	}
	return d
}

// insertFinding deliberately omits verification_status and remediation_due_on from its column list.
// verification_status: the schema's own DEFAULT 'open' supplies it. A brand new finding has no
// retest history, and domain.DeriveVerificationStatus of an empty history is VerificationOpen too,
// so the value the database ends up with either way is identical -- but writing it explicitly here,
// even to the right value, is still a second writer of a column retest.go's
// recomputeVerificationStatus is supposed to be the only one of, and task 2.8 asks that to be
// checked, not assumed. remediation_due_on: task 16.7 makes it a derived value written exactly once,
// by ReleaseGeneratedReport, at first release -- a brand new finding was never released, so the
// column's own implicit NULL is already correct, and writing anything here would make this a second
// writer of that column too. f.Finding still reports VerificationStatus as VerificationOpen and
// RemediationDueOn as nil to its caller, in memory, without a second query to confirm either:
// CreateFinding and CreateFindingFromLibraryItem set those Go fields themselves, which is not a
// database write and so does not count.
func insertFinding(ctx context.Context, tx *sql.Tx, f Finding) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO finding (
			id, engagement_id, asset_id, seq, display_id, title, class, severity,
			severity_adjusted, severity_adjust_reason, severity_adjusted_by, severity_adjusted_at,
			cvss_vector, cvss_score,
			disposition, disposition_reason, disposition_by, disposition_at,
			remediation_due_days,
			executive_summary, technical_description, recommendation, risk, references_note,
			defense_note, deepening_impact, chain_note,
			exploitation_steps, reproduction_checklist, objection_draft, presentation_notes,
			origin_test_case_id, origin_technique_id, origin_step_id,
			library_item_id, library_item_version,
			created_by, created_at, updated_at
		) VALUES (
			?, ?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?,
			?, ?,
			?, ?, ?, ?,
			?,
			?, ?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?,
			?, ?, ?,
			?, ?,
			?, ?, ?
		)`,
		f.ID, f.EngagementID, f.AssetID, f.Seq, f.DisplayID, f.Title, f.Class, f.Severity,
		f.SeverityAdjusted, f.SeverityAdjustReason, f.SeverityAdjustedBy, f.SeverityAdjustedAt,
		f.CVSSVector, f.CVSSScore,
		f.Disposition, f.DispositionReason, f.DispositionBy, f.DispositionAt,
		f.RemediationDueDays,
		f.ExecutiveSummary, f.TechnicalDescription, f.Recommendation, f.Risk, f.ReferencesNote,
		f.DefenseNote, f.DeepeningImpact, f.ChainNote,
		f.ExploitationSteps, f.ReproductionChecklist, f.ObjectionDraft, f.PresentationNotes,
		f.OriginTestCaseID, f.OriginTechniqueID, f.OriginStepID,
		f.LibraryItemID, f.LibraryItemVersion,
		f.CreatedBy, f.CreatedAt, f.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("insert finding: %w", err)
	}
	return nil
}

// replaceFindingMappings replaces findingID's own mappings and returns what it stored, which is not
// always what it was given: codes are put in their canonical form and repeats dropped. Callers that
// hand a Finding back without re-reading it assign the result, so a response never shows a form the
// database does not hold.
func replaceFindingMappings(
	ctx context.Context, tx *sql.Tx, s *Store, findingID string, mappings []domain.FindingMapping,
) ([]domain.FindingMapping, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM finding_mapping WHERE finding_id = ?`, findingID); err != nil {
		return nil, fmt.Errorf("clear mappings of finding %s: %w", findingID, err)
	}
	// Every write of a finding's own mappings passes through here -- the curation route, creation,
	// creation from a library item or a technique, import for retest, and update -- so the canonical
	// form is applied once, for all of them. Deduplicated after it, first entry winning: "602" and
	// "CWE-602" in one set are now the same pair, and the unique index would turn that into a failed
	// write.
	var stored []domain.FindingMapping
	seen := make(map[MappingKey]bool, len(mappings))
	for _, m := range mappings {
		m.Code = canonicalCuratedCode(m.Taxonomy, m.Code)
		k := MappingKey{m.Taxonomy, m.Code}
		if seen[k] {
			continue
		}
		seen[k] = true
		id := s.ids.NewULID(time.Now().UTC())
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO finding_mapping (id, finding_id, taxonomy, code, label) VALUES (?, ?, ?, ?, ?)`,
			id, findingID, m.Taxonomy, m.Code, m.Label,
		); err != nil {
			return nil, fmt.Errorf("insert mapping of finding %s: %w", findingID, err)
		}
		stored = append(stored, m)
	}
	return stored, nil
}

func listFindingMappings(ctx context.Context, q querier, findingID string) (mappings []domain.FindingMapping, err error) {
	rows, err := q.QueryContext(ctx,
		`SELECT taxonomy, code, label FROM finding_mapping WHERE finding_id = ? ORDER BY taxonomy, code`, findingID)
	if err != nil {
		return nil, fmt.Errorf("list mappings of finding %s: %w", findingID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var m domain.FindingMapping
		if err := rows.Scan(&m.Taxonomy, &m.Code, &m.Label); err != nil {
			return nil, fmt.Errorf("list mappings of finding %s: %w", findingID, err)
		}
		mappings = append(mappings, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list mappings of finding %s: %w", findingID, err)
	}
	return mappings, nil
}

// GetFinding returns the Finding identified by findingID, scoped to engagementID. A finding that
// exists but belongs to a different engagement is reported as ErrNotFound, identically to one that
// does not exist, the same belonging check GetAsset applies.
func (s *Store) GetFinding(ctx context.Context, engagementID, findingID string) (Finding, error) {
	f, err := scanFinding(ctx, s.db, engagementID, findingID)
	if err != nil {
		return Finding{}, fmt.Errorf("store: get finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return f, nil
}

func scanFinding(ctx context.Context, q querier, engagementID, findingID string) (Finding, error) {
	var f Finding
	err := q.QueryRowContext(ctx, `
		SELECT id, engagement_id, asset_id, seq, display_id, title, class, severity,
		       severity_adjusted, severity_adjust_reason, severity_adjusted_by, severity_adjusted_at,
		       cvss_vector, cvss_score, verification_status,
		       disposition, disposition_reason, disposition_by, disposition_at,
		       remediation_due_days, remediation_due_on,
		       executive_summary, technical_description, recommendation, risk, references_note,
		       defense_note, deepening_impact, chain_note,
		       exploitation_steps, reproduction_checklist, objection_draft, presentation_notes,
		       origin_test_case_id, origin_technique_id, origin_step_id,
		       library_item_id, library_item_version,
		       published_revision_id, has_pending_changes,
		       created_by, created_at, updated_at
		FROM finding WHERE id = ? AND engagement_id = ?`, findingID, engagementID,
	).Scan(
		&f.ID, &f.EngagementID, &f.AssetID, &f.Seq, &f.DisplayID, &f.Title, &f.Class, &f.Severity,
		&f.SeverityAdjusted, &f.SeverityAdjustReason, &f.SeverityAdjustedBy, &f.SeverityAdjustedAt,
		&f.CVSSVector, &f.CVSSScore, &f.VerificationStatus,
		&f.Disposition, &f.DispositionReason, &f.DispositionBy, &f.DispositionAt,
		&f.RemediationDueDays, &f.RemediationDueOn,
		&f.ExecutiveSummary, &f.TechnicalDescription, &f.Recommendation, &f.Risk, &f.ReferencesNote,
		&f.DefenseNote, &f.DeepeningImpact, &f.ChainNote,
		&f.ExploitationSteps, &f.ReproductionChecklist, &f.ObjectionDraft, &f.PresentationNotes,
		&f.OriginTestCaseID, &f.OriginTechniqueID, &f.OriginStepID,
		&f.LibraryItemID, &f.LibraryItemVersion,
		&f.PublishedRevisionID, &f.HasPendingChanges,
		&f.CreatedBy, &f.CreatedAt, &f.UpdatedAt,
	)
	if err != nil {
		return Finding{}, wrapNotFound(err)
	}

	f.Mappings, err = listFindingMappings(ctx, q, f.ID)
	if err != nil {
		return Finding{}, err
	}
	return f, nil
}

// FindingFilter narrows ListFindings. A zero value matches every Finding of the engagement.
// Severity, given, matches any of the listed values (an OR, not a range); every other field is a
// single exact match; Query matches title or display_id, substring, case-insensitively (SQLite's
// own default LIKE behavior for ASCII). Overdue, non-nil, additionally requires or excludes "past
// remediation_due_on and not yet fixed", api/openapi.yaml's own definition of the filter.
type FindingFilter struct {
	AssetID            string
	Severity           []domain.Severity
	Class              domain.FindingClass
	VerificationStatus domain.VerificationStatus
	Disposition        domain.Disposition
	PublicationState   domain.PublicationState
	Overdue            *bool
	Query              string
	// TechniqueID filters to findings linked to that technique via finding_technique -- the same
	// table execution-rollup's own by_technique count is built from (task COCKPIT-TECHNIQUE-
	// FINDINGS), not FindingOriginTechniqueID (the technique a finding was created from). A finding
	// can satisfy a technique without having been born from it, and the two would otherwise diverge
	// from the rollup's own count for that technique.
	TechniqueID string
}

// FindingSort names the allowed values of api/openapi.yaml's "sort" query parameter on
// GET /engagements/{engagementId}/findings.
type FindingSort string

const (
	FindingSortSeverity         FindingSort = "severity"
	FindingSortDisplayID        FindingSort = "display_id"
	FindingSortUpdatedAt        FindingSort = "updated_at"
	FindingSortRemediationDueOn FindingSort = "remediation_due_on"
	// findingSortDefault is used when a caller passes the empty string, which api/openapi.yaml
	// itself treats as "no preference stated" rather than an invalid enum value.
	findingSortDefault = FindingSortDisplayID
)

// ParseFindingSort converts s to a FindingSort, refusing anything that is not one of the four
// values api/openapi.yaml's "sort" enum declares, and treating "" as findingSortDefault: the
// parameter itself is optional, so an absent one is not a caller error the way an unrecognised one
// is.
func ParseFindingSort(s string) (FindingSort, error) {
	if s == "" {
		return findingSortDefault, nil
	}
	if _, ok := findingSortExprs[FindingSort(s)]; !ok {
		return "", fmt.Errorf("%w: %q", ErrInvalidFindingSort, s)
	}
	return FindingSort(s), nil
}

// ErrInvalidFindingSort means a value is not one of the four sort keys api/openapi.yaml allows.
var ErrInvalidFindingSort = errors.New("store: invalid finding sort")

// findingSortSpec is one allowed sort key's fixed, code-authored SQL ordering expression: CLAUDE.md
// invariant 5, "coluna de ordenação... vem de allowlist, jamais de string interpolada em SQL." A
// sort name a caller supplies is looked up here; nothing about the caller's own text ever reaches
// the query, only the pre-written SQL fragment this package chose for that key.
//
// kind says how to scan and rebind this key's value when resuming from a cursor
// (findingSortValueOf): "int" for the two keys backed by an INTEGER expression (severity's rank,
// seq), "text" for the two backed by TEXT (updated_at, and the COALESCE'd remediation_due_on).
// Scanning every key uniformly as text would silently break seq's numeric order ("10" sorting
// before "9"), which is exactly the bug an allowlist keyed only by name, without also fixing each
// key's comparison type, would not catch.
type findingSortSpec struct {
	expr string
	desc bool
	kind string
}

// findingSortExprs is the allowlist ParseFindingSort and listFindingIDs both read. severity's
// expression mirrors domain.Severity.Rank() exactly; Rank's own doc comment calls itself "the only
// place" gravity order is encoded, and this CASE is the one deliberate exception, since ordering
// and LIMIT have to happen in SQL for keyset pagination to work at all, and SQL cannot call a Go
// method. If Rank() ever changes, this must change with it.
var findingSortExprs = map[FindingSort]findingSortSpec{
	FindingSortSeverity: {
		expr: `CASE severity ` +
			`WHEN 'critical' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 WHEN 'info' THEN 4 ` +
			`ELSE 5 END`,
		desc: false, // worst (lowest rank number) first
		kind: "int",
	},
	// seq, not the display_id text column: every finding a single list call returns shares one
	// engagement code, so ordering by the numeric sequence already is ordering by display_id, without
	// the "10" sorting before "2" bug a plain text sort of the denormalised display_id would have.
	FindingSortDisplayID: {expr: "seq", desc: false, kind: "int"},
	FindingSortUpdatedAt: {expr: "updated_at", desc: true, kind: "text"}, // most recently changed first
	// COALESCE sends a NULL due date to the end under ascending order, "no date set" reads as "not
	// soon", the same sentinel value in the ORDER BY and in every cursor comparison so both treat it
	// identically.
	FindingSortRemediationDueOn: {expr: `COALESCE(remediation_due_on, '9999-12-31')`, desc: false, kind: "text"},
}

// ListFindings returns Findings of engagementID matching filter, ordered per sort, starting
// strictly after the row named by after, up to limit rows. after empty means "from the start";
// this is the keyset shape internal/httpapi/page.go's Paginate expects, including that a caller
// wanting page detection passes limit one larger than the page size it actually wants to show.
func (s *Store) ListFindings(ctx context.Context, engagementID string, filter FindingFilter, sort FindingSort, after string, limit int) ([]Finding, error) {
	ids, err := listFindingIDs(ctx, s.db, engagementID, filter, sort, after, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list findings of engagement %s: %w", engagementID, err)
	}

	findings := make([]Finding, 0, len(ids))
	for _, id := range ids {
		f, err := scanFinding(ctx, s.db, engagementID, id)
		if err != nil {
			return nil, fmt.Errorf("store: list findings of engagement %s: %w", engagementID, err)
		}
		findings = append(findings, f)
	}
	return findings, nil
}

// listFindingIDs builds and runs the filtered, sorted, keyset-paginated query ListFindings needs.
// Every filter and the cursor boundary are bound parameters; the only text this function ever
// interpolates into the query string is spec.expr, itself never anything but one of the four fixed
// strings findingSortExprs names -- selected by map lookup on sort, which ParseFindingSort has
// already restricted to one of those four keys before this function is ever reached.
func listFindingIDs(ctx context.Context, q querier, engagementID string, filter FindingFilter, sort FindingSort, after string, limit int) (ids []string, err error) {
	spec, ok := findingSortExprs[sort]
	if !ok {
		spec = findingSortExprs[findingSortDefault]
	}

	var b strings.Builder
	args := []any{engagementID}
	b.WriteString(`SELECT id FROM finding WHERE engagement_id = ?`)

	if filter.AssetID != "" {
		b.WriteString(` AND asset_id = ?`)
		args = append(args, filter.AssetID)
	}
	if len(filter.Severity) > 0 {
		b.WriteString(` AND severity IN (`)
		for i, sev := range filter.Severity {
			if i > 0 {
				b.WriteString(`, `)
			}
			b.WriteString(`?`)
			args = append(args, string(sev))
		}
		b.WriteString(`)`)
	}
	if filter.Class != "" {
		b.WriteString(` AND class = ?`)
		args = append(args, string(filter.Class))
	}
	if filter.VerificationStatus != "" {
		b.WriteString(` AND verification_status = ?`)
		args = append(args, string(filter.VerificationStatus))
	}
	if filter.Disposition != "" {
		b.WriteString(` AND disposition = ?`)
		args = append(args, string(filter.Disposition))
	}
	switch filter.PublicationState {
	case domain.PublicationDraft:
		b.WriteString(` AND published_revision_id IS NULL`)
	case domain.PublicationPublished:
		b.WriteString(` AND published_revision_id IS NOT NULL AND has_pending_changes = 0`)
	case domain.PublicationPublishedWithPendingChanges:
		b.WriteString(` AND published_revision_id IS NOT NULL AND has_pending_changes = 1`)
	}
	if filter.Overdue != nil {
		const overdueExpr = `remediation_due_on IS NOT NULL AND remediation_due_on < date('now') AND verification_status != 'fixed'`
		if *filter.Overdue {
			b.WriteString(` AND (` + overdueExpr + `)`)
		} else {
			b.WriteString(` AND NOT (` + overdueExpr + `)`)
		}
	}
	if filter.Query != "" {
		b.WriteString(` AND (title LIKE '%' || ? || '%' OR display_id LIKE '%' || ? || '%')`)
		args = append(args, filter.Query, filter.Query)
	}
	if filter.TechniqueID != "" {
		// EXISTS, not a JOIN: a finding linked to the same technique from two different methodology
		// steps (finding_technique's own unique index is on (finding_id, technique_id,
		// methodology_step_id), a step can differ) must still surface exactly once here, the same
		// count execution-rollup's by_technique already gives per technique.
		b.WriteString(` AND EXISTS (
			SELECT 1 FROM finding_technique ft WHERE ft.finding_id = finding.id AND ft.technique_id = ?
		)`)
		args = append(args, filter.TechniqueID)
	}

	if after != "" {
		cursorVal, cursorErr := findingSortValueOf(ctx, q, spec, engagementID, after)
		if cursorErr != nil {
			if errors.Is(cursorErr, ErrNotFound) {
				// The cursor names a row no longer in the resumable set (deleted, or moved out of
				// this filter since the previous page was fetched): there is nothing to resume from,
				// so the honest answer is an empty page, not a guess at where it used to be.
				return nil, nil
			}
			return nil, cursorErr
		}
		op := ">"
		if spec.desc {
			op = "<"
		}
		fmt.Fprintf(&b, ` AND (%s %s ? OR (%s = ? AND id %s ?))`, spec.expr, op, spec.expr, op)
		args = append(args, cursorVal, cursorVal, after)
	}

	dir := "ASC"
	if spec.desc {
		dir = "DESC"
	}
	fmt.Fprintf(&b, ` ORDER BY %s %s, id %s LIMIT ?`, spec.expr, dir, dir)
	args = append(args, limit)

	rows, err := q.QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

// findingSortValueOf returns the value spec.expr evaluates to for the Finding identified by id
// within engagementID, scanned as spec.kind says to: what listFindingIDs needs to resume a keyset
// query positioned by sort key, not by id alone, since id is only ever this package's tiebreaker,
// not the primary ordering a caller asked for.
func findingSortValueOf(ctx context.Context, q querier, spec findingSortSpec, engagementID, id string) (any, error) {
	query := fmt.Sprintf(`SELECT %s FROM finding WHERE id = ? AND engagement_id = ?`, spec.expr)
	if spec.kind == "int" {
		var v int64
		if err := q.QueryRowContext(ctx, query, id, engagementID).Scan(&v); err != nil {
			return nil, wrapNotFound(err)
		}
		return v, nil
	}
	var v string
	if err := q.QueryRowContext(ctx, query, id, engagementID).Scan(&v); err != nil {
		return nil, wrapNotFound(err)
	}
	return v, nil
}

// UpdateFinding overwrites the editable fields of the working copy identified by findingID, scoped
// to engagementID with the same belonging check GetFinding applies. seq, display_id,
// verification_status, remediation_due_on and published_revision_id are not part of FindingInput, so
// there is no SET clause here that could touch any of them: remediation_due_on is written exactly
// once, by ReleaseGeneratedReport, per task 16.7's own design (see Finding's doc comment).
//
// has_pending_changes is the one derived column this method does write, but not from FindingInput:
// markPendingChanges sets it to whether the finding already has a published_revision_id, computed by
// the database in the same transaction. A finding with no published revision yet is a draft, not "pending" in the
// sense docs/ux-flows.md section 5 means; one that was already published and is being edited again
// is exactly the "alterações não publicadas" state that section describes, and Publish (a later
// file) is the only thing that clears it back to false.
func (s *Store) UpdateFinding(ctx context.Context, engagementID, findingID string, in FindingInput) (Finding, error) {
	var f Finding
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireAssetInEngagement(ctx, tx, engagementID, in.AssetID); err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx, `
			UPDATE finding SET
				asset_id = ?, title = ?, class = ?, severity = ?,
				severity_adjusted = ?, severity_adjust_reason = ?, severity_adjusted_by = ?, severity_adjusted_at = ?,
				cvss_vector = ?, cvss_score = ?,
				disposition = ?, disposition_reason = ?, disposition_by = ?, disposition_at = ?,
				remediation_due_days = ?,
				executive_summary = ?, technical_description = ?, recommendation = ?, risk = ?,
				references_note = ?, defense_note = ?, deepening_impact = ?, chain_note = ?,
				exploitation_steps = ?, reproduction_checklist = ?, objection_draft = ?, presentation_notes = ?,
				origin_test_case_id = ?, updated_at = ?
			WHERE id = ? AND engagement_id = ?`,
			in.AssetID, in.Title, defaultFindingClass(in.Class), in.Severity,
			in.SeverityAdjusted, in.SeverityAdjustReason, in.SeverityAdjustedBy, in.SeverityAdjustedAt,
			in.CVSSVector, in.CVSSScore,
			defaultDisposition(in.Disposition), in.DispositionReason, in.DispositionBy, in.DispositionAt,
			in.RemediationDueDays,
			in.ExecutiveSummary, in.TechnicalDescription, in.Recommendation, in.Risk, in.ReferencesNote, in.DefenseNote,
			in.DeepeningImpact, in.ChainNote,
			in.ExploitationSteps, in.ReproductionChecklist, in.ObjectionDraft, in.PresentationNotes,
			in.OriginTestCaseID, formatTime(time.Now().UTC()),
			findingID, engagementID,
		)
		if err != nil {
			return fmt.Errorf("update finding: %w", err)
		}
		if err := requireRowsAffected(result); err != nil {
			return err
		}
		if err := markPendingChanges(ctx, tx, findingID); err != nil {
			return err
		}

		// The stored list is not kept: scanFinding below re-reads the whole finding, mappings included.
		if _, err := replaceFindingMappings(ctx, tx, s, findingID, in.Mappings); err != nil {
			return err
		}

		f, err = scanFinding(ctx, tx, engagementID, findingID)
		return err
	})
	if err != nil {
		return Finding{}, fmt.Errorf("store: update finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return f, nil
}

// ErrFindingPublished is DeleteFinding's own refusal: findingID has at least one finding_revision
// row (published_revision_id is not null). finding_revision.finding_id is ON DELETE CASCADE, so
// nothing at the schema level stops this from destroying a published revision -- CLAUDE.md
// invariant 8 ("nenhum DELETE sobre finding_revision") is what this check exists to uphold instead.
// A finding that has never been published has no finding_revision row to lose in the first place,
// which is the only shape DeleteFinding ever actually reaches: this codebase has no unpublish
// action, so published_revision_id, once set, is never cleared back to null.
var ErrFindingPublished = errors.New("store: finding has been published and cannot be deleted")

// DeleteFinding removes the finding identified by findingID, scoped to engagementID, together with
// everything ON DELETE CASCADE already ties to it at the schema level: evidence, evidence
// annotations, mappings, retests, the edit lock, and (only reachable when never published,
// ErrFindingPublished otherwise) zero finding_revision rows. Evidence's own encrypted files on disk
// are not part of that cascade -- SQLite has no idea root exists -- so this collects every
// evidence_id and storage_path first, deletes the row inside the transaction, and only removes each
// file after the transaction commits: a file removed before a commit that then rolled back would be
// unrecoverable, while a file removed after a successful commit that fails to delete is merely an
// orphan on disk, the same asymmetry DeleteEvidence's own doc comment already accepts.
//
// Coverage is stored, not derived, so every path that removes the last finding↔cell link is
// responsible for re-evaluating that cell -- UnlinkTechnique already does this
// (revertCoverageIfLastFinding), and this is the delete path's own equivalent. finding_technique's
// own finding_id is ON DELETE CASCADE, so the cells this finding touched have to be read before the
// delete, while the links naming them still exist; the revert itself runs after, in the same
// transaction, so it counts the remaining findings on each cell without the one just deleted.
func (s *Store) DeleteFinding(ctx context.Context, engagementID, findingID, evidenceRoot string) error {
	var files []string
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var assetID string
		var publishedRevisionID sql.NullString
		if err := tx.QueryRowContext(ctx,
			`SELECT asset_id, published_revision_id FROM finding WHERE id = ? AND engagement_id = ?`, findingID, engagementID,
		).Scan(&assetID, &publishedRevisionID); err != nil {
			return wrapNotFound(err)
		}
		if publishedRevisionID.Valid {
			return ErrFindingPublished
		}

		rows, err := tx.QueryContext(ctx, `SELECT storage_path FROM evidence WHERE finding_id = ?`, findingID)
		if err != nil {
			return fmt.Errorf("list evidence of finding %s: %w", findingID, err)
		}
		for rows.Next() {
			var path string
			if err := rows.Scan(&path); err != nil {
				return errors.Join(fmt.Errorf("scan evidence of finding %s: %w", findingID, err), rows.Close())
			}
			files = append(files, path)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return fmt.Errorf("list evidence of finding %s: %w", findingID, err)
		}

		type coverageCell struct{ methodologyStepID, techniqueID string }
		var cells []coverageCell
		linkRows, err := tx.QueryContext(ctx,
			`SELECT technique_id, methodology_step_id FROM finding_technique WHERE finding_id = ?`, findingID)
		if err != nil {
			return fmt.Errorf("list linked cells of finding %s: %w", findingID, err)
		}
		for linkRows.Next() {
			var c coverageCell
			if err := linkRows.Scan(&c.techniqueID, &c.methodologyStepID); err != nil {
				return errors.Join(fmt.Errorf("scan linked cell of finding %s: %w", findingID, err), linkRows.Close())
			}
			cells = append(cells, c)
		}
		if err := errors.Join(linkRows.Err(), linkRows.Close()); err != nil {
			return fmt.Errorf("list linked cells of finding %s: %w", findingID, err)
		}

		result, err := tx.ExecContext(ctx, `DELETE FROM finding WHERE id = ? AND engagement_id = ?`, findingID, engagementID)
		if err != nil {
			return fmt.Errorf("delete finding: %w", err)
		}
		if err := requireRowsAffected(result); err != nil {
			return err
		}

		for _, c := range cells {
			if err := revertCoverageIfLastFinding(
				ctx, tx, s, engagementID, assetID, c.methodologyStepID, c.techniqueID,
			); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: delete finding %s in engagement %s: %w", findingID, engagementID, err)
	}

	for _, path := range files {
		if err := os.Remove(evidenceFilePath(evidenceRoot, path)); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("store: delete finding %s in engagement %s: remove evidence file: %w", findingID, engagementID, err)
		}
	}
	return nil
}

// SetSeverityAdjustment records a negotiated severity override for findingID, scoped to
// engagementID with the same belonging check GetFinding applies. Housed as its own action outside
// FindingInput's PATCH/publish lifecycle for the same reason SetDisposition (retest.go) already
// gives disposition: a client negotiation outcome the pentester authors directly, not a
// working-copy edit that would otherwise overwrite it with a PATCH omitting the field.
func (s *Store) SetSeverityAdjustment(
	ctx context.Context, engagementID, findingID string, severity domain.Severity, reason string, setBy *string,
) (Finding, error) {
	var f Finding
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFindingInEngagement(ctx, tx, engagementID, findingID); err != nil {
			return err
		}

		now := formatTime(time.Now().UTC())
		if _, err := tx.ExecContext(ctx, `
			UPDATE finding SET
				severity_adjusted = ?, severity_adjust_reason = ?, severity_adjusted_by = ?, severity_adjusted_at = ?
			WHERE id = ?`,
			string(severity), reason, setBy, now, findingID,
		); err != nil {
			return fmt.Errorf("set severity adjustment of finding %s: %w", findingID, err)
		}
		if err := markPendingChanges(ctx, tx, findingID); err != nil {
			return err
		}

		var err error
		f, err = scanFinding(ctx, tx, engagementID, findingID)
		return err
	})
	if err != nil {
		return Finding{}, fmt.Errorf(
			"store: set severity adjustment of finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return f, nil
}

// ClearSeverityAdjustment removes findingID's severity override, scoped to engagementID, reverting
// display back to the authored severity. Idempotent: clearing an already-unadjusted finding is not
// an error, the same "already in the target state" treatment WithdrawGeneratedReport (report.go)
// gives an already-withdrawn report.
func (s *Store) ClearSeverityAdjustment(ctx context.Context, engagementID, findingID string) (Finding, error) {
	var f Finding
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFindingInEngagement(ctx, tx, engagementID, findingID); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE finding SET
				severity_adjusted = NULL, severity_adjust_reason = '', severity_adjusted_by = NULL, severity_adjusted_at = NULL
			WHERE id = ?`,
			findingID,
		); err != nil {
			return fmt.Errorf("clear severity adjustment of finding %s: %w", findingID, err)
		}
		if err := markPendingChanges(ctx, tx, findingID); err != nil {
			return err
		}

		var err error
		f, err = scanFinding(ctx, tx, engagementID, findingID)
		return err
	})
	if err != nil {
		return Finding{}, fmt.Errorf(
			"store: clear severity adjustment of finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return f, nil
}

// SetFindingMappings replaces findingID's taxonomy mappings wholesale, scoped to engagementID: the
// same full-replacement semantics library item tags (library.go) and attack chain steps
// (attackchain.go) already use elsewhere in this codebase, rather than a diff against what is
// already there.
func (s *Store) SetFindingMappings(
	ctx context.Context, engagementID, findingID string, mappings []domain.FindingMapping,
) ([]domain.FindingMapping, error) {
	var result []domain.FindingMapping
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFindingInEngagement(ctx, tx, engagementID, findingID); err != nil {
			return err
		}
		// Discarded because listFindingMappings below reads the same rows back in their stored order.
		if _, err := replaceFindingMappings(ctx, tx, s, findingID, mappings); err != nil {
			return err
		}
		if err := markPendingChanges(ctx, tx, findingID); err != nil {
			return err
		}

		var err error
		result, err = listFindingMappings(ctx, tx, findingID)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("store: set mappings of finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return result, nil
}
