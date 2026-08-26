-- Aligns execution_coverage.reason with coverage.reason: NOT NULL DEFAULT '' instead of a
-- genuinely nullable TEXT. migrations/0017_execution_plane.sql left it nullable deliberately,
-- reasoning that a schema-only task defined no write path yet to decide what an absent reason
-- should default to; TECHNIQUES-IMPORTER's own step 0 settles it the same way every other optional
-- text column in this schema is settled (docs/data-model.md section 1: "texto opcional usa NOT
-- NULL DEFAULT '' em vez de NULL"), matching coverage.reason exactly instead of leaving the
-- execution plane's own sibling table as the one exception.
--
-- SQLite cannot add a NOT NULL constraint to an existing column with ALTER TABLE, so this rebuilds
-- the table. execution_coverage is empty -- migrations/0017 introduced it, and no store method has
-- ever written to it since -- and nothing else references it, so this recreates it directly rather
-- than copying rows across, and needs no PRAGMA foreign_keys toggle: dropping a table no other
-- table's own foreign key points at cannot violate anything.

DROP TABLE execution_coverage;

CREATE TABLE execution_coverage (
    id                   TEXT PRIMARY KEY,
    engagement_id        TEXT NOT NULL REFERENCES engagement (id) ON DELETE CASCADE,
    asset_id             TEXT NOT NULL REFERENCES asset (id) ON DELETE CASCADE,
    methodology_step_id  TEXT NOT NULL REFERENCES methodology_step (id) ON DELETE RESTRICT,
    technique_id         TEXT NOT NULL REFERENCES technique (id) ON DELETE RESTRICT,
    status               TEXT NOT NULL DEFAULT 'not_tested' CHECK (status IN (
                             'tested_no_finding', 'tested_with_finding',
                             'not_tested', 'not_applicable')),
    reason               TEXT NOT NULL DEFAULT '',
    origin               TEXT NOT NULL DEFAULT 'manual',
    updated_by           TEXT REFERENCES user_account (id) ON DELETE RESTRICT,
    updated_at           TEXT NOT NULL
) STRICT;

CREATE UNIQUE INDEX idx_execution_coverage_unique
    ON execution_coverage (engagement_id, asset_id, methodology_step_id, technique_id);
CREATE INDEX idx_execution_coverage_engagement ON execution_coverage (engagement_id);
