-- Adds APISEC to technique_mapping.framework's own CHECK constraint.
--
-- Task API-SECURITY-GAPS added four techniques (TECH-API-004, TECH-API-005, TECH-API-006,
-- TECH-BUSL-007) that cross-reference the OWASP API Security Top 10, 2023 edition (task
-- OWASP-API-SECURITY-TOP-10's own bundled framework, catalogs/owasp-api-security-top-10-2023-en.yaml,
-- family owasp-api-security-top-10). That task's own provenance note assumed framework was a free
-- string at every layer, unvalidated against an enum -- true of internal/techniques.Mapping.Framework
-- and internal/framework.Catalogue, both of which really do accept any string, but not of this
-- table: ImportBundledTechniques failed closed on the very first APISEC row with "CHECK constraint
-- failed: framework IN ('WSTG', 'ASVS', 'CWE')". Reported here rather than worked around, per that
-- task's own instruction to stop and report rather than silently route past a real import failure.
--
-- SQLite cannot add a value to an existing CHECK constraint with ALTER TABLE, so this rebuilds the
-- table following the same documented twelve step procedure migration 0004 already established for
-- this repository. No other table holds a foreign key to technique_mapping.id (only
-- technique_mapping.technique_id references technique.id, the ordinary child direction), so this is
-- a narrower rebuild than 0004's: one CHECK clause changes, everything else is copied through as is.

PRAGMA foreign_keys = OFF;

CREATE TABLE technique_mapping_new (
    id           TEXT PRIMARY KEY,
    technique_id TEXT NOT NULL REFERENCES technique (id) ON DELETE CASCADE,
    framework    TEXT NOT NULL CHECK (framework IN ('WSTG', 'ASVS', 'APISEC', 'CWE')),
    code         TEXT NOT NULL,
    version      TEXT,
    title        TEXT
) STRICT;

INSERT INTO technique_mapping_new (id, technique_id, framework, code, version, title)
SELECT id, technique_id, framework, code, version, title
FROM technique_mapping;

DROP TABLE technique_mapping;

ALTER TABLE technique_mapping_new RENAME TO technique_mapping;

CREATE INDEX idx_technique_mapping_technique ON technique_mapping (technique_id);

PRAGMA foreign_keys = ON;
