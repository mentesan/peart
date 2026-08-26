-- edited on methodology and methodology_step, mirroring technique.edited
-- (migrations/0017_execution_plane.sql): marks a system-origin row an installation has since
-- modified in place, so a later reimport of the same (slug, version) methodology -- or of a step
-- belonging to it -- knows not to overwrite the customisation silently. origin already exists on
-- both tables since 0017; this is the missing half of the same provenance pair technique already
-- has, needed now that the methodology importer's own reimport rule depends on it exactly the way
-- ImportBundledTechniques already depends on technique.edited.

ALTER TABLE methodology ADD COLUMN edited INTEGER NOT NULL DEFAULT 0 CHECK (edited IN (0, 1));
ALTER TABLE methodology_step ADD COLUMN edited INTEGER NOT NULL DEFAULT 0 CHECK (edited IN (0, 1));
