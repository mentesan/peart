-- The pentester-editable half of the remediation deadline: a day count, not a date.
--
-- finding.remediation_due_on used to be a plain date the pentester picked at any time, including
-- before the finding had ever reached the client -- a deadline set against a delivery that had not
-- happened yet. The real countdown only makes sense from report delivery, so the number the
-- pentester actually controls is how many days the client gets, not which calendar date that turns
-- into: remediation_due_days, auto-defaulted by severity (domain.Severity.DefaultRemediationDueDays)
-- at creation, always editable afterward.
--
-- remediation_due_on itself becomes derived: nil until the finding is first included in a released
-- report, then fixed forever by internal/store/report.go's ReleaseGeneratedReport, the same "written
-- by exactly one service, in the same transaction as the event that triggers it" shape
-- verification_status already has with the retest service (docs/data-model.md section 5). No new
-- constraint on the existing column: it already allows NULL.

ALTER TABLE finding ADD COLUMN remediation_due_days INTEGER;
