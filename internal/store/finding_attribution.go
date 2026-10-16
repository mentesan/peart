// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
)

// FindingAttributionCount is one bucket of a person's record: how many findings of one class and
// one effective severity they created that reached a released report and were not withdrawn.
type FindingAttributionCount struct {
	Class    string `json:"class"`
	Severity string `json:"severity"`
	Count    int    `json:"count"`
}

// FindingAttribution is one internal account's record, as a profile across classes and severities
// rather than one number. A single total is what invites playing the metric, by splitting one
// finding into three; a profile describes instead of scoring, and keeps an observation from being
// summed with a vulnerability.
type FindingAttribution struct {
	UserID      string                    `json:"user_id"`
	DisplayName string                    `json:"display_name"`
	IsActive    bool                      `json:"is_active"`
	Counts      []FindingAttributionCount `json:"counts"`
}

// findingAttributionQuery is the whole rule, and it is derived at read time on purpose. A
// materialised counter would need invalidating on reclassification, severity adjustment,
// disposition, publication, report release, report withdrawal and retest, and each of those is a
// place to forget; the counter would break the very invariant this exists to keep. Report
// withdrawal is the clearest case: it clears released_at, and the count falls out of this query by
// itself, with no line of logic anywhere.
//
// The four conditions, each doing one job:
//
//   - created_by IS NOT NULL joins the account. The column is nullable, and a finding nobody is
//     recorded as having created belongs in nobody's record.
//   - published_revision_id IS NOT NULL: a draft is not a finding anyone reported yet.
//   - a released generated_report for the engagement: the metric sits behind the review, which is
//     what keeps it from rewarding speed. EXISTS rather than a join, so a second released report
//     does not double every count.
//   - disposition outside false_positive and out_of_scope: this is the condition that inverts the
//     incentive, from "how much I reported" to "how much of what I reported held up".
//
// is_active is deliberately not filtered. A deactivated account keeps its record, which is the
// reason this exists at all; the flag is carried out to the caller instead, as information.
//
// The effective severity is COALESCE(severity_adjusted, severity), the same expression the rest of
// the schema uses, so a severity lowered next year lowers last year's number. That is the ask and
// it is right for an internal statistic, but it means this is not a historical record: the
// immutable snapshot of what went out is finding_revision.snapshot, and a historical version would
// come from there instead. Never from both.
const findingAttributionQuery = `
	SELECT f.created_by,
	       u.display_name,
	       u.is_active,
	       f.class,
	       COALESCE(f.severity_adjusted, f.severity) AS effective_severity,
	       COUNT(*)
	FROM finding f
	JOIN user_account u ON u.id = f.created_by
	WHERE f.published_revision_id IS NOT NULL
	  AND f.disposition NOT IN ('false_positive', 'out_of_scope')
	  AND EXISTS (
	      SELECT 1 FROM generated_report r
	      WHERE r.engagement_id = f.engagement_id AND r.released_at IS NOT NULL
	  )`

const findingAttributionGroupBy = `
	GROUP BY f.created_by, u.display_name, u.is_active, f.class, effective_severity
	ORDER BY u.display_name, f.created_by, f.class, effective_severity`

// FindingAttributionForUser returns one internal account's record. The scope is the account id and
// it is never optional: this is the query the Authenticated() route runs for whoever is asking, and
// a caller that could omit the scope would be one request away from reading everyone's.
func (s *Store) FindingAttributionForUser(ctx context.Context, userID string) (FindingAttribution, error) {
	rows, err := s.db.QueryContext(ctx,
		findingAttributionQuery+"\n\t  AND f.created_by = ?"+findingAttributionGroupBy, userID)
	if err != nil {
		return FindingAttribution{}, fmt.Errorf("query finding attribution for user: %w", err)
	}
	all, err := scanFindingAttribution(rows)
	if err != nil {
		return FindingAttribution{}, fmt.Errorf("query finding attribution for user: %w", err)
	}
	if len(all) == 0 {
		// An account with nothing counted is an empty record, not a missing one: the question
		// "what have I got" has the answer "nothing yet", and it is not a 404.
		return FindingAttribution{UserID: userID, Counts: []FindingAttributionCount{}}, nil
	}
	return all[0], nil
}

// FindingAttributionForAllAccounts returns the record of every account that has one, for the
// AdminOnly() route. An account with nothing counted does not appear: this answers what exists, and
// the list of accounts is GET /users' own question.
func (s *Store) FindingAttributionForAllAccounts(ctx context.Context) ([]FindingAttribution, error) {
	rows, err := s.db.QueryContext(ctx, findingAttributionQuery+findingAttributionGroupBy)
	if err != nil {
		return nil, fmt.Errorf("query finding attribution for all accounts: %w", err)
	}
	all, err := scanFindingAttribution(rows)
	if err != nil {
		return nil, fmt.Errorf("query finding attribution for all accounts: %w", err)
	}
	return all, nil
}

// scanFindingAttribution folds the grouped rows into one record per account, relying on the query's
// own ORDER BY to keep an account's rows together.
func scanFindingAttribution(rows *sql.Rows) ([]FindingAttribution, error) {
	var out []FindingAttribution
	err := scanInto(rows, func(rows *sql.Rows) error {
		var userID, displayName, class, severity string
		var isActive bool
		var count int
		if err := rows.Scan(&userID, &displayName, &isActive, &class, &severity, &count); err != nil {
			return err
		}
		if len(out) == 0 || out[len(out)-1].UserID != userID {
			out = append(out, FindingAttribution{
				UserID:      userID,
				DisplayName: displayName,
				IsActive:    isActive,
				Counts:      []FindingAttributionCount{},
			})
		}
		last := &out[len(out)-1]
		last.Counts = append(last.Counts, FindingAttributionCount{
			Class: class, Severity: severity, Count: count,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
