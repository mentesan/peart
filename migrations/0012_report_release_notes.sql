-- release_notes is the only free-text part of the automatic version-control table (docs/prd.md's
-- own "controle de versões do documento"): everything else a version-history row shows -- date,
-- version number, author -- is derived from columns this table already has (released_at,
-- released_by, and the row's own position among a engagement's releases), never typed. This one
-- column is what the pentester actually fills in, at release time, to say what changed.
--
-- TEXT NOT NULL DEFAULT '' rather than nullable: a release made before this column existed reads
-- back as "no notes", the same as one where the pentester left the field blank, with no second
-- state to distinguish and nothing for a writer to special-case.

ALTER TABLE generated_report ADD COLUMN release_notes TEXT NOT NULL DEFAULT '';
