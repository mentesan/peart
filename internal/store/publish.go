// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// FindingRevision is one immutable, numbered snapshot of a finding's client_facing content, frozen
// at the moment it was published. Per docs/adr/0006, no code path in this package updates or
// deletes a row of this shape; the only removal possible is the cascade of an engagement purge.
type FindingRevision struct {
	ID          string
	FindingID   string
	Number      int
	Snapshot    domain.FindingSnapshot
	ContentHash string
	Note        string
	CreatedBy   *string
	CreatedAt   string
}

// PublishResult is what Publish reports back. Created is false when publishing found the working
// copy's canonical hash identical to the currently published revision's: docs/ux-flows.md section 5
// asks for the user to be told a no-op publish created nothing, and Created is how a caller tells
// the two outcomes apart. ChangedFields is only populated when Created is true and a previous
// revision existed to diff against; a first publish has nothing to compare with, so it is left nil
// rather than reporting every field as "changed."
type PublishResult struct {
	Finding       Finding
	Revision      FindingRevision
	Created       bool
	ChangedFields []string
}

// Publish is the most delicate operation in the system (ADR 0006, docs/ux-flows.md section 5): it
// freezes the finding identified by findingID, scoped to engagementID, into a new finding_revision,
// in the order both documents specify -- validate the draft, compute the canonical hash, compare it
// against the currently published revision, and only then write.
//
// A validation failure, wrapping domain.ErrIncompleteSnapshot, writes nothing at all: whatever
// revision existed before, if any, is untouched, because the failure is returned before this
// function's transaction runs a single write statement. An unchanged hash also writes no new
// revision -- see PublishResult.Created -- but still clears finding.has_pending_changes, since the
// working copy may have been edited and then edited back to match what is already published, which
// is no longer "pending" by any definition docs/ux-flows.md gives the word.
//
// Otherwise, still in the same transaction: the new finding_revision is inserted, numbered one past
// the previous revision (or 1, for a first publish), finding.published_revision_id is pointed at
// it, and finding.has_pending_changes is cleared.
//
// notifySeverities is task NOTIFICATIONS-1's own trigger condition, the config-resolved list
// (config.Config.NotifySeverities) a caller with real configuration passes in; omitted entirely
// (as every pre-existing caller of this widely-used method now does, unchanged) it is simply empty,
// and no severity ever matches an empty list, so no notification row is ever written -- the
// backward-compatible default for the dozens of existing callers that publish a finding for
// reasons that have nothing to do with notifications. When a new revision is actually written
// (Created true; an unchanged republish that only clears has_pending_changes writes nothing new
// for the client to be notified about) and effectiveSeverity(result.Finding) is in the list, one
// notification row is inserted in this same transaction -- atomic with the publish itself, per
// notification.go's own insertNotification doc comment.
func (s *Store) Publish(
	ctx context.Context, engagementID, findingID string, note string, publishedBy *string,
	notifySeverities ...domain.Severity,
) (PublishResult, error) {
	var result PublishResult
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		f, err := scanFinding(ctx, tx, engagementID, findingID)
		if err != nil {
			return err
		}

		// The classification published is the union of what the pentester curated on the finding and
		// what the techniques linked to it map to, frozen here rather than read live at report time:
		// live while the finding is worked on, fixed the moment it is published, the same
		// derived-live/curated-frozen split the compliance design already settled on. Built here, in
		// the transaction, and handed to snapshotFromFinding, which copies fields and does not query.
		inherited, err := inheritedTechniqueMappings(ctx, tx, findingID)
		if err != nil {
			return err
		}
		// Read inside the same transaction as the inherited set: the subtraction happens before the
		// freeze, so a revision is born without the codes the pentester excluded, and the exclusions
		// it was computed against are the ones standing at that moment.
		excluded, err := findingMappingExclusions(ctx, tx, findingID)
		if err != nil {
			return err
		}
		titles, err := s.mappingTitleIndex()
		if err != nil {
			return fmt.Errorf("resolve mapping titles: %w", err)
		}

		snapshot := snapshotFromFinding(f, unionFindingMappings(f.Mappings, inherited, excluded, titles))
		if err := snapshot.Validate(); err != nil {
			return err
		}
		hash, err := snapshot.Hash()
		if err != nil {
			return fmt.Errorf("hash snapshot: %w", err)
		}

		var previous *FindingRevision
		if f.PublishedRevisionID != nil {
			rev, err := scanFindingRevisionByID(ctx, tx, *f.PublishedRevisionID)
			if err != nil {
				return err
			}
			previous = &rev
		}

		if previous != nil && previous.ContentHash == hash {
			if err := clearPendingChanges(ctx, tx, findingID); err != nil {
				return err
			}
			result.Finding, err = scanFinding(ctx, tx, engagementID, findingID)
			if err != nil {
				return err
			}
			result.Revision = *previous
			result.Created = false
			return nil
		}

		number := 1
		if previous != nil {
			number = previous.Number + 1
		}

		now := time.Now().UTC()
		rev := FindingRevision{
			ID:          s.ids.NewULID(now),
			FindingID:   findingID,
			Number:      number,
			Snapshot:    snapshot,
			ContentHash: hash,
			Note:        note,
			CreatedBy:   publishedBy,
			CreatedAt:   formatTime(now),
		}
		if err := insertFindingRevision(ctx, tx, rev); err != nil {
			return err
		}
		if err := setPublishedRevision(ctx, tx, findingID, rev.ID); err != nil {
			return err
		}

		result.Finding, err = scanFinding(ctx, tx, engagementID, findingID)
		if err != nil {
			return err
		}
		result.Revision = rev
		result.Created = true
		if previous != nil {
			result.ChangedFields = domain.Diff(previous.Snapshot, snapshot)
		}

		sev := effectiveSeverity(result.Finding)
		if severityNotifies(sev, notifySeverities) {
			if err := insertNotification(
				ctx, tx, s, NotificationTypeFindingPublished, engagementID, findingID, &sev,
			); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return PublishResult{}, fmt.Errorf("store: publish finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return result, nil
}

// snapshotFromFinding builds the client_facing snapshot Publish freezes, out of the working copy's
// current field values. Every field FindingSnapshot excludes -- verification_status, disposition,
// the internal_only fields, library provenance, adjustment audit metadata -- is exactly the set
// domain.FindingSnapshot's own doc comment names and explains; this function does not decide that
// list; the type does.
//
// mappings arrives as a parameter rather than being read off f, because the published set is the
// union of the finding's own and its techniques' (unionFindingMappings) and f carries only the
// first. It is a parameter and not a query made here for the same reason: this function copies
// fields, and giving it a database of its own would make one small copier into a second place where
// what gets published is decided.
func snapshotFromFinding(f Finding, mappings []domain.FindingMapping) domain.FindingSnapshot {
	return domain.FindingSnapshot{
		DisplayID:            f.DisplayID,
		AssetID:              f.AssetID,
		Title:                f.Title,
		Class:                f.Class,
		Severity:             f.Severity,
		SeverityAdjusted:     f.SeverityAdjusted,
		SeverityAdjustReason: f.SeverityAdjustReason,
		CVSSVector:           f.CVSSVector,
		CVSSScore:            f.CVSSScore,
		ExecutiveSummary:     f.ExecutiveSummary,
		TechnicalDescription: f.TechnicalDescription,
		Recommendation:       f.Recommendation,
		Risk:                 f.Risk,
		ReferencesNote:       f.ReferencesNote,
		DefenseNote:          f.DefenseNote,
		DeepeningImpact:      f.DeepeningImpact,
		ChainNote:            f.ChainNote,
		Mappings:             mappings,
	}
}

func insertFindingRevision(ctx context.Context, tx *sql.Tx, rev FindingRevision) error {
	canonical, err := rev.Snapshot.Canonical()
	if err != nil {
		return fmt.Errorf("canonicalize snapshot for finding revision: %w", err)
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO finding_revision (id, finding_id, number, snapshot, content_hash, note, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		rev.ID, rev.FindingID, rev.Number, string(canonical), rev.ContentHash, rev.Note, rev.CreatedBy, rev.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("insert finding revision: %w", err)
	}
	return nil
}

// setPublishedRevision points finding.published_revision_id at revisionID and clears
// has_pending_changes, the last two writes docs/ux-flows.md section 5 and this task both specify,
// in that order, after the revision itself is already written.
func setPublishedRevision(ctx context.Context, tx *sql.Tx, findingID, revisionID string) error {
	_, err := tx.ExecContext(ctx,
		`UPDATE finding SET published_revision_id = ?, has_pending_changes = 0 WHERE id = ?`,
		revisionID, findingID,
	)
	if err != nil {
		return fmt.Errorf("point finding %s at revision %s: %w", findingID, revisionID, err)
	}
	return nil
}

// markPendingChanges records that findingID was just written in a way publication would freeze, and
// is the one place that decides what that means: pending only for a finding that already has a
// published revision, since a draft has nothing published to differ from. Computed by the database
// in the caller's transaction, so the flag and the write it follows commit or roll back together.
//
// Every write made on the finding itself to an entry of domain.FindingSnapshot calls this (task
// PENDING-CHANGES-COVERS-CLASSIFICATION): UpdateFinding for the fields, SetSeverityAdjustment and
// ClearSeverityAdjustment for the adjusted severity, and -- because Mappings is the union of the
// curated half, the linked techniques and the exclusions -- SetFindingMappings,
// SetFindingMappingExclusions, LinkTechnique and UnlinkTechnique. The catalogue import does not,
// although it rewrites the inherited half of every finding linking an updated technique: that is a
// write to the catalogue, reaching findings of many engagements at once with sets that are often
// identical, and lighting them all is a separate decision. It does not compare anything: a write
// that leaves the snapshot as it was still marks, which is cheaper and harder to get wrong than
// deciding sameness here. Publish is the only thing that clears it.
func markPendingChanges(ctx context.Context, tx *sql.Tx, findingID string) error {
	if _, err := tx.ExecContext(ctx,
		`UPDATE finding SET has_pending_changes = (published_revision_id IS NOT NULL) WHERE id = ?`, findingID,
	); err != nil {
		return fmt.Errorf("mark pending changes of finding %s: %w", findingID, err)
	}
	return nil
}

func clearPendingChanges(ctx context.Context, tx *sql.Tx, findingID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE finding SET has_pending_changes = 0 WHERE id = ?`, findingID)
	if err != nil {
		return fmt.Errorf("clear pending changes of finding %s: %w", findingID, err)
	}
	return nil
}

func scanFindingRevisionByID(ctx context.Context, q querier, id string) (FindingRevision, error) {
	var rev FindingRevision
	var snapshotJSON string
	err := q.QueryRowContext(ctx, `
		SELECT id, finding_id, number, snapshot, content_hash, note, created_by, created_at
		FROM finding_revision WHERE id = ?`, id,
	).Scan(&rev.ID, &rev.FindingID, &rev.Number, &snapshotJSON, &rev.ContentHash, &rev.Note, &rev.CreatedBy, &rev.CreatedAt)
	if err != nil {
		return FindingRevision{}, fmt.Errorf("read finding revision %s: %w", id, wrapNotFound(err))
	}
	if err := json.Unmarshal([]byte(snapshotJSON), &rev.Snapshot); err != nil {
		return FindingRevision{}, fmt.Errorf("decode snapshot of finding revision %s: %w", id, err)
	}
	return rev, nil
}

// ListFindingRevisions returns every FindingRevision of findingID, scoped to engagementID with the
// same belonging check GetFinding applies, newest first -- api/openapi.yaml's own ordering for
// GET /findings/{findingId}/revisions.
func (s *Store) ListFindingRevisions(ctx context.Context, engagementID, findingID string) ([]FindingRevision, error) {
	if err := requireFindingInEngagement(ctx, s.db, engagementID, findingID); err != nil {
		return nil, fmt.Errorf("store: list revisions of finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	revs, err := listFindingRevisions(ctx, s.db, findingID)
	if err != nil {
		return nil, fmt.Errorf("store: list revisions of finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return revs, nil
}

func listFindingRevisions(ctx context.Context, q querier, findingID string) (revs []FindingRevision, err error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, finding_id, number, snapshot, content_hash, note, created_by, created_at
		FROM finding_revision WHERE finding_id = ? ORDER BY number DESC`, findingID)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var rev FindingRevision
		var snapshotJSON string
		if err := rows.Scan(&rev.ID, &rev.FindingID, &rev.Number, &snapshotJSON, &rev.ContentHash, &rev.Note, &rev.CreatedBy, &rev.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(snapshotJSON), &rev.Snapshot); err != nil {
			return nil, err
		}
		revs = append(revs, rev)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return revs, nil
}

// GetFindingRevisionByNumber returns the FindingRevision numbered number, of findingID, scoped to
// engagementID with the same belonging check GetFinding applies. ErrNotFound covers both "no such
// finding" and "no revision with this number exists yet."
func (s *Store) GetFindingRevisionByNumber(ctx context.Context, engagementID, findingID string, number int) (FindingRevision, error) {
	if err := requireFindingInEngagement(ctx, s.db, engagementID, findingID); err != nil {
		return FindingRevision{}, fmt.Errorf(
			"store: get revision %d of finding %s in engagement %s: %w", number, findingID, engagementID, err)
	}
	rev, err := scanFindingRevisionByNumber(ctx, s.db, findingID, number)
	if err != nil {
		return FindingRevision{}, fmt.Errorf(
			"store: get revision %d of finding %s in engagement %s: %w", number, findingID, engagementID, err)
	}
	return rev, nil
}

func scanFindingRevisionByNumber(ctx context.Context, q querier, findingID string, number int) (FindingRevision, error) {
	var rev FindingRevision
	var snapshotJSON string
	err := q.QueryRowContext(ctx, `
		SELECT id, finding_id, number, snapshot, content_hash, note, created_by, created_at
		FROM finding_revision WHERE finding_id = ? AND number = ?`, findingID, number,
	).Scan(&rev.ID, &rev.FindingID, &rev.Number, &snapshotJSON, &rev.ContentHash, &rev.Note, &rev.CreatedBy, &rev.CreatedAt)
	if err != nil {
		return FindingRevision{}, wrapNotFound(err)
	}
	if err := json.Unmarshal([]byte(snapshotJSON), &rev.Snapshot); err != nil {
		return FindingRevision{}, fmt.Errorf("decode snapshot of finding revision %d of finding %s: %w", number, findingID, err)
	}
	return rev, nil
}

// GetFindingRevisionByID returns the FindingRevision identified by id, with no engagement scope
// parameter at all -- the one deliberate exception in this file, mirroring FindingEngagementID's in
// finding.go. It exists only so a caller that already holds a scope-checked Finding can resolve the
// single revision named by that Finding's own PublishedRevisionID (internal/httpapi's
// published_revision field on the Finding response); id must never come from anywhere else,
// especially not a client-supplied path or query parameter, since nothing here re-validates which
// engagement the resulting revision's finding belongs to.
func (s *Store) GetFindingRevisionByID(ctx context.Context, id string) (FindingRevision, error) {
	rev, err := scanFindingRevisionByID(ctx, s.db, id)
	if err != nil {
		return FindingRevision{}, fmt.Errorf("store: get finding revision %s: %w", id, err)
	}
	return rev, nil
}

// GetPublishedSnapshot returns the FindingSnapshot of the finding's currently published revision --
// the exact content docs/adr/0006 says the portal is the only consumer of, and the only finding
// content this package hands back that is guaranteed unaffected by any pending, unpublished edit to
// the working copy. It returns ErrNotFound if the finding has never been published, distinct from
// the finding not existing at all: a caller that cannot tell "no revision yet" from "no such
// finding" cannot render docs/ux-flows.md section 5's "Rascunho nunca publicado" row correctly.
func (s *Store) GetPublishedSnapshot(ctx context.Context, engagementID, findingID string) (domain.FindingSnapshot, error) {
	f, err := scanFinding(ctx, s.db, engagementID, findingID)
	if err != nil {
		return domain.FindingSnapshot{}, fmt.Errorf(
			"store: get published snapshot of finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	if f.PublishedRevisionID == nil {
		return domain.FindingSnapshot{}, fmt.Errorf(
			"store: get published snapshot of finding %s in engagement %s: %w", findingID, engagementID, ErrNotFound)
	}
	rev, err := scanFindingRevisionByID(ctx, s.db, *f.PublishedRevisionID)
	if err != nil {
		return domain.FindingSnapshot{}, fmt.Errorf(
			"store: get published snapshot of finding %s in engagement %s: %w", findingID, engagementID, err)
	}
	return rev.Snapshot, nil
}
