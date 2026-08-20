-- The professional report content that was missing since the report generator itself was built:
-- opening wording, confidentiality paragraph, scope limitations, test type, objective, legal
-- notes, and contact information. Each is optional free text the pentester fills in on the
-- engagement, same shape scope_text/methodology_text already established -- TEXT NOT NULL DEFAULT
-- '' so a writer can test truthiness directly ({{if .Field}}) instead of a second NULL check, and
-- so a report generated before this column had a value never renders an empty section.
--
-- confidentiality_text is deliberately separate from report_profile.confidentiality_label: that
-- one is a short per-profile stamp (e.g. "CONFIDENTIAL"), this one is the per-engagement paragraph
-- explaining what confidentiality means for this delivery. The two coexist.

ALTER TABLE engagement ADD COLUMN report_opening_title TEXT NOT NULL DEFAULT '';
ALTER TABLE engagement ADD COLUMN report_opening_text TEXT NOT NULL DEFAULT '';
ALTER TABLE engagement ADD COLUMN confidentiality_text TEXT NOT NULL DEFAULT '';
ALTER TABLE engagement ADD COLUMN scope_limitations_text TEXT NOT NULL DEFAULT '';
ALTER TABLE engagement ADD COLUMN test_type_notes TEXT NOT NULL DEFAULT '';
ALTER TABLE engagement ADD COLUMN objective_text TEXT NOT NULL DEFAULT '';
ALTER TABLE engagement ADD COLUMN legal_notes_text TEXT NOT NULL DEFAULT '';
ALTER TABLE engagement ADD COLUMN contact_info_text TEXT NOT NULL DEFAULT '';
