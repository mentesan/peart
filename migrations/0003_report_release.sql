-- Explicit release of a generated report to the client.
--
-- The publication model was designed carefully for findings and then forgotten for the artefacts
-- built out of them. Without these columns the portal has no criterion to filter on, so every PDF
-- a pentester generates while adjusting a profile at two in the morning would appear in the client
-- portal the moment it finished rendering.
--
-- Same principle as ADR 0006: nothing reaches the client without an explicit act. Generating is
-- cheap and repeatable; releasing is a decision.
--
-- Release is reversible, and unreleasing is not a cover up: it removes the artefact from the portal
-- while the audit trail keeps both events. What was already downloaded is gone from our control
-- either way, which docs/security.md section 13 already declares.

ALTER TABLE generated_report ADD COLUMN released_at TEXT;
ALTER TABLE generated_report ADD COLUMN released_by TEXT REFERENCES user_account (id) ON DELETE RESTRICT;

-- The portal reads through this index and never sees an unreleased row.
CREATE INDEX idx_report_released ON generated_report (engagement_id, released_at)
    WHERE released_at IS NOT NULL;
