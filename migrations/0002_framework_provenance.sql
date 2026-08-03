-- Framework provenance, locale and version grouping.
--
-- Rationale in docs/framework-format.md sections 4 and 7. Two decisions land here:
--
--   * A new version of a catalogue is a NEW framework row, grouped by `family`. Engagements keep
--     pointing at the version they adopted, with no data migration and no catalogue revision
--     table. `slug` stays the canonical unique key and encodes family, version and locale, for
--     example "owasp-wstg-4.2-en".
--
--   * `locale` is part of the identity because the system never translates authored content. A
--     Portuguese catalogue is a different file with the same family and version.
--
-- Freezing is derived, not stored: a framework is immutable once a row exists in
-- engagement_framework referencing it. No column, no trigger, no state to keep in sync.

ALTER TABLE framework ADD COLUMN family TEXT NOT NULL DEFAULT '';
ALTER TABLE framework ADD COLUMN locale TEXT NOT NULL DEFAULT 'en';

-- SPDX identifier of the source licence, when the catalogue derives from an external work.
ALTER TABLE framework ADD COLUMN license TEXT NOT NULL DEFAULT '';
-- Required by the importer whenever `license` demands attribution. Rendered wherever the
-- catalogue is displayed and included in the coverage annex.
ALTER TABLE framework ADD COLUMN attribution TEXT NOT NULL DEFAULT '';

-- Set when a consultancy derives a customised copy instead of editing an adopted catalogue.
-- Provenance only: the derived catalogue is an independent copy and never tracks its origin.
ALTER TABLE framework ADD COLUMN derived_from_id TEXT REFERENCES framework (id) ON DELETE SET NULL;

-- Guards against importing the same catalogue twice under different slugs.
CREATE UNIQUE INDEX idx_framework_identity ON framework (family, version, locale);

CREATE INDEX idx_framework_family ON framework (family);

-- Backfill for rows created before this migration. Existing installations have at most the seed
-- catalogue, so the slug is a safe fallback for family.
UPDATE framework SET family = slug WHERE family = '';
