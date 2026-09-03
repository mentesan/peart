-- Task SELECTION-1's own foundation: which compliance frameworks beyond the always-on NIST 800-53
-- baseline an engagement has opted into (today, LGPD and/or GDPR -- internal/compliance's own
-- FrameworkLGPD/FrameworkGDPR). This table stores only the opt-in choices; NIST is never a row here,
-- it is implicit and always part of the enabled set (store.GetEnabledComplianceFrameworks' own doc
-- comment). An empty table for an engagement means "only NIST," which is exactly the behaviour of
-- every engagement that exists before this migration ever runs -- no backfill needed, no report
-- output changes the moment this migration applies.
--
-- framework is a plain string, no FK and no CHECK of the valid set, the same deliberate choice
-- migrations/0022's own compliance_control_override.framework and
-- internal/httpapi/compliance.go's own validComplianceFrameworks already made: the set of accepted
-- compliance frameworks is a constant of code (internal/httpapi/compliance.go's own
-- optInComplianceFrameworks for this table), not a schema shape, so a future framework is added by
-- changing that constant, never by a migration touching this table.
--
-- ON DELETE CASCADE mirrors engagement_framework: the selection belongs to the engagement, not to
-- anything downstream, and disappears with it.
CREATE TABLE engagement_compliance_framework (
    engagement_id TEXT NOT NULL REFERENCES engagement (id) ON DELETE CASCADE,
    framework     TEXT NOT NULL,
    PRIMARY KEY (engagement_id, framework)
) STRICT;
