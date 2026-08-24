-- Installation-wide fallback text for the nine engagement report narrative fields
-- (migrations/0011_engagement_report_narrative.sql, migrations/0015_engagement_conclusion.sql).
-- Two states, not three: an engagement field left at '' inherits the matching default here; any
-- non-empty engagement value overrides it outright, regardless of what the default holds. An empty
-- default -- the seeded state every existing installation has right after this migration -- means
-- exactly what it means today: no content, the section does not render. Applying this migration
-- therefore changes no report's output until an admin actually sets one of these.
--
-- default_conclusion_text is named to match engagement.conclusion_text
-- (migrations/0015_engagement_conclusion.sql), which has no report_ prefix unlike the other eight's
-- own engagement-side columns; consistency with the field it defaults for wins over consistency
-- with its eight siblings here.

ALTER TABLE installation_settings ADD COLUMN default_report_opening_title TEXT NOT NULL DEFAULT '';
ALTER TABLE installation_settings ADD COLUMN default_report_opening_text TEXT NOT NULL DEFAULT '';
ALTER TABLE installation_settings ADD COLUMN default_confidentiality_text TEXT NOT NULL DEFAULT '';
ALTER TABLE installation_settings ADD COLUMN default_scope_limitations_text TEXT NOT NULL DEFAULT '';
ALTER TABLE installation_settings ADD COLUMN default_test_type_notes TEXT NOT NULL DEFAULT '';
ALTER TABLE installation_settings ADD COLUMN default_objective_text TEXT NOT NULL DEFAULT '';
ALTER TABLE installation_settings ADD COLUMN default_legal_notes_text TEXT NOT NULL DEFAULT '';
ALTER TABLE installation_settings ADD COLUMN default_contact_info_text TEXT NOT NULL DEFAULT '';
ALTER TABLE installation_settings ADD COLUMN default_conclusion_text TEXT NOT NULL DEFAULT '';
