// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// Notification type values. Mirrors migrations/0028_notification.sql's own CHECK on
// notification.type exactly -- see that migration's doc comment for the two events these name and
// why the table carries identifier and classification only, never content.
const (
	NotificationTypeFindingPublished = "finding_published"
	NotificationTypeReportReady      = "report_ready"
)

// insertNotification is task NOTIFICATIONS-1's own dedicated write path -- not a reuse of any
// other entity's own insert -- for notification's insert-only, identifiers-and-classification-only
// shape. It must run inside tx, the caller's own transaction (Publish or ReleaseGeneratedReport):
// the notification row is atomic with the event it announces, on purpose, so a publish that rolls
// back never leaves an orphaned notification and a committed publish never silently fails to
// announce itself.
//
// engagementID resolves to its own client_id here, denormalised onto the row so the portal
// (task NOTIFICATIONS-2) can filter by the logged-in client with no join -- the one piece neither
// Publish's own Finding nor ReleaseGeneratedReport's own GeneratedReport already carries.
func insertNotification(
	ctx context.Context, tx *sql.Tx, s *Store, notifType, engagementID, subjectID string, severity *domain.Severity,
) error {
	clientID, err := engagementClientID(ctx, tx, engagementID)
	if err != nil {
		return fmt.Errorf("resolve client of engagement %s for notification: %w", engagementID, err)
	}

	now := time.Now().UTC()
	_, err = tx.ExecContext(ctx, `
		INSERT INTO notification (id, type, engagement_id, client_id, subject_id, severity, occurred_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		s.ids.NewULID(now), notifType, engagementID, clientID, subjectID, severity, formatTime(now),
	)
	if err != nil {
		return fmt.Errorf("insert notification: %w", err)
	}
	return nil
}

// engagementClientID resolves engagementID's own client_id inside an already-open transaction or
// query. The one lookup insertNotification needs that no caller already has in hand -- see that
// function's own doc comment.
func engagementClientID(ctx context.Context, q querier, engagementID string) (string, error) {
	var clientID string
	err := q.QueryRowContext(ctx, `SELECT client_id FROM engagement WHERE id = ?`, engagementID).Scan(&clientID)
	if err != nil {
		return "", wrapNotFound(err)
	}
	return clientID, nil
}

// effectiveSeverity is the severity a client actually sees for f: severity_adjusted when the
// pentester has set one, else the finding's own severity -- api/openapi.yaml's own
// severity_adjusted doc comment states this same precedence for the portal's own display, and
// task NOTIFICATIONS-1's own trigger (Publish, publish.go) checks this value, never the unadjusted
// one, against the severities configured to notify.
func effectiveSeverity(f Finding) domain.Severity {
	if f.SeverityAdjusted != nil {
		return *f.SeverityAdjusted
	}
	return f.Severity
}

// severityNotifies reports whether sev is in notifySeverities -- Publish's own membership check
// against the config-resolved list (config.Config.NotifySeverities), pulled out to its own named
// function rather than an inline loop so the "which list, which value" question has one place to
// read, not one per call site.
func severityNotifies(sev domain.Severity, notifySeverities []domain.Severity) bool {
	for _, s := range notifySeverities {
		if s == sev {
			return true
		}
	}
	return false
}
