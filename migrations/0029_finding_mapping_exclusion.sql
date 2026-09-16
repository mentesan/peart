-- Task MAPPING-EXCLUSION: a mapping a technique carries but this finding does not answer to.
--
-- A technique's mappings are a statement about what that test investigates. A finding produced by
-- it may realise only part of that, so a code inherited from the technique can genuinely not apply
-- to the finding in hand. Until now curation could only add, and the only way to keep a wrong code
-- out of the report was to unlink the technique -- which throws away the correct information along
-- with the incorrect one.
--
-- An exclusion removes nothing from the technique. It records, on the finding, that this code does
-- not apply here: the catalogue stays the source of truth and the pentester's decision stays
-- auditable instead of becoming an unexplained absence.
--
-- Its own table rather than an `excluded` flag on finding_mapping, deliberately. A row of
-- finding_mapping means exactly one thing today -- "the pentester asserted this classification" --
-- and it is what feeds the curated half of the union and the published snapshot. A flag would make
-- the row mean assertion OR negation, and every existing reader would have to start filtering.
-- Worse, PUT /findings/{id}/mappings replaces the whole set, so a curation write would erase the
-- exclusions with it unless taught about them. A separate table leaves every current reader
-- untouched.
--
-- The key is the NORMALIZED (taxonomy, code) pair -- the same one GET /findings/{id}/mappings
-- answers with and publication freezes -- because the same code can arrive from more than one
-- linked technique, and the exclusion is about the code, not about which technique carried it.
--
-- The consequence, recorded rather than solved here: if the catalogue renames a code, the exclusion
-- stops matching and the code reappears in the Mappings card. That is the right place for it to
-- surface -- visible, on the screen the pentester reviews -- rather than silently suppressing a
-- code nobody meant to suppress.
--
-- Nothing deletes these rows on unlink. A technique unlinked and linked again must find its
-- exclusion still standing, so the row outlives the link that made it relevant; an exclusion of a
-- code nobody currently inherits is simply inert.
CREATE TABLE finding_mapping_exclusion (
    id         TEXT PRIMARY KEY,
    finding_id TEXT NOT NULL REFERENCES finding (id) ON DELETE CASCADE,
    taxonomy   TEXT NOT NULL CHECK (taxonomy IN ('cwe', 'owasp', 'capec', 'other')),
    code       TEXT NOT NULL
) STRICT;

CREATE UNIQUE INDEX idx_mapping_exclusion_unique ON finding_mapping_exclusion (finding_id, taxonomy, code);
