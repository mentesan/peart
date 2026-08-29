-- finding_technique is the many-to-many between a finding and the techniques it satisfies, replacing
-- the single, immutable origin_technique_id as the answer to "what does this finding cover".
--
-- A finding in a real engagement commonly satisfies more than one technique, and forcing it to name
-- one lies about what it covers. The list is mutable and ordered: position 0 is the primary link,
-- the one whose technique leads in the editor, and the rest are references. Reordering or removing a
-- link never touches the finding's own content -- the content is authored once, lives on finding,
-- and is sovereign (claude/design/achado_tecnicas_multivinculo_e_editor_unico.md).
--
-- The step is part of the key, not decoration. Execution coverage is a cell per (asset, step,
-- technique) and one technique can appear in several steps, so a finding that satisfies the same
-- technique under two steps lights two cells and needs two links to say so.
--
-- ON DELETE CASCADE from finding: the link is part of the finding and dies with it. RESTRICT from
-- technique and methodology_step: the same protection execution_coverage already gives those two,
-- for the same reason -- content that engagements point at is not deleted out from under them (task
-- FIX-REIMPORT-NONDESTRUCTIVE is what that rule already cost once).
CREATE TABLE finding_technique (
    id                  TEXT PRIMARY KEY,
    finding_id          TEXT NOT NULL REFERENCES finding (id) ON DELETE CASCADE,
    technique_id        TEXT NOT NULL REFERENCES technique (id) ON DELETE RESTRICT,
    methodology_step_id TEXT NOT NULL REFERENCES methodology_step (id) ON DELETE RESTRICT,
    position            INTEGER NOT NULL,
    created_at          TEXT NOT NULL
) STRICT;

-- One link per (finding, technique, step): linking the same technique under the same step twice is
-- the same statement made twice, not two facts.
CREATE UNIQUE INDEX idx_finding_technique_unique
    ON finding_technique (finding_id, technique_id, methodology_step_id);

-- And one link per position, so "which one is primary" is never ambiguous.
CREATE UNIQUE INDEX idx_finding_technique_position ON finding_technique (finding_id, position);

CREATE INDEX idx_finding_technique_cell ON finding_technique (technique_id, methodology_step_id);

-- Backfill: every finding born from a technique keeps that association, now as its primary link.
-- CreateFindingFromTechnique has always set both origin columns together, so a row with a technique
-- and no step should not exist; the WHERE requires both anyway, because a link without a step names
-- no coverage cell and would be a link this schema cannot honour.
--
-- The id is hex rather than a ULID: ids are generated in Go everywhere else in this codebase, and a
-- migration has no access to that generator. Distinguishable on purpose -- a link whose id is not a
-- ULID is one this backfill created, not one a pentester made.
INSERT INTO finding_technique (id, finding_id, technique_id, methodology_step_id, position, created_at)
SELECT lower(hex(randomblob(16))), id, origin_technique_id, origin_step_id, 0, created_at
  FROM finding
 WHERE origin_technique_id IS NOT NULL
   AND origin_step_id IS NOT NULL;

-- technique_snapshot is retired. It froze the technique's own content into the finding at creation,
-- which the new model replaces outright: the finding's content is authored and sovereign, and the
-- techniques it links are live references the editor reads fresh (the design's own "as abas de
-- referência são sugestões vivas"). Nothing read it but the API response that carried it --
-- internal/report never did -- so the column goes rather than lingering as a field nothing fills.
ALTER TABLE finding DROP COLUMN technique_snapshot;
