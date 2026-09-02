-- cwe_version freezes the third provenance axis (task COMPLIANCE-FROZEN-PROVENANCE): migrations/0022
-- already froze crosswalk_version and nist_revision per row, at release time, but not which MITRE CWE
-- version the crosswalk's own mappings were checked against (compliance.NISTCrosswalk.CWEVersion,
-- task COMPLIANCE-PROVENANCE-LICENSE) -- so a document's own re-rendered provenance line, for a
-- report that had already been released, still cited the crosswalk's CURRENT cwe_version rather than
-- whichever one was actually in effect at that release. This column, plus internal/report/loader.go
-- reading it back for a released report instead of the live crosswalk, closes that gap.
ALTER TABLE generated_report_compliance_control ADD COLUMN cwe_version TEXT NOT NULL DEFAULT '';

-- Backfill, principled: only the v1.0 crosswalk has ever existed (catalogs/crosswalks/
-- cwe-nist-800-53-rev5-1.0.yaml), and it declares cwe_version 4.20, so every row already frozen was
-- necessarily frozen against that value. The WHERE clause ties the backfill to the crosswalk_version
-- each row already recorded, not a bare literal update -- a future crosswalk revision, and the rows a
-- release under it would freeze, needs its own migration and its own WHERE clause, never this one
-- reused unconditionally.
UPDATE generated_report_compliance_control SET cwe_version = '4.20' WHERE crosswalk_version = '1.0';
