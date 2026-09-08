-- Task NOTIFICATIONS-1's own source table: the first of three pieces of the 1.0 minimal
-- notification (no email). The portal's own read-side inbox (task NOTIFICATIONS-2) reads these
-- rows; the outbound webhook (task NOTIFICATIONS-3) relays them. Neither exists yet -- this table
-- is written to and nothing reads it back in application code until those land.
--
-- Identifier and classification columns only, the exact boundary audit_event.detail's own comment
-- already states for that table: "identifiers and counters only, never content field values." No
-- title, description or evidence ever enters a row here -- a compromised or leaked notification row
-- names what happened and to which finding or report, never what it says.
--
-- Insert-only, in audit_event's own spirit: no code path in this repository issues UPDATE or DELETE
-- against this table. Unlike audit_event, this one is not meant to outlive the engagement it
-- belongs to -- it is a live queue for two consumers that have not been built yet, not a permanent
-- historical record -- so, unlike audit_event's own deliberately FK-less engagement_id and
-- client_id (denormalised specifically to survive an engagement purge), both columns here carry a
-- real foreign key: engagement_id cascades with its engagement, and client_id, denormalised purely
-- so the portal can filter by the logged-in client with no join, cascades too rather than
-- RESTRICTing a client deletion that already cannot happen while any engagement of theirs exists
-- (engagement.client_id is itself ON DELETE RESTRICT) -- consistent cleanup semantics on both
-- columns rather than mixing RESTRICT and CASCADE for what is, in practice, the same lifetime.
CREATE TABLE notification (
    id            TEXT PRIMARY KEY,
    type          TEXT NOT NULL CHECK (type IN ('finding_published', 'report_ready')),
    engagement_id TEXT NOT NULL REFERENCES engagement (id) ON DELETE CASCADE,
    client_id     TEXT NOT NULL REFERENCES client (id) ON DELETE CASCADE,
    -- The published finding, or the released report, this row is about.
    subject_id    TEXT NOT NULL,
    -- The finding's own effective severity (severity_adjusted when set, else severity) at the
    -- moment of publication -- NULL for report_ready, which has no severity of its own.
    severity      TEXT CHECK (severity IN ('critical', 'high', 'medium', 'low', 'info')),
    occurred_at   TEXT NOT NULL
) STRICT;

CREATE INDEX idx_notification_engagement ON notification (engagement_id, occurred_at);
