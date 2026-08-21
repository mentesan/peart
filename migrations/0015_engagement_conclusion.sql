-- The report's own "Conclusão" section (SectionConclusion, internal/report/model.go) has been
-- mandatory in every generated document since the report generator was built, but had no source
-- anywhere in the schema -- the section heading rendered with nothing under it. Same shape every
-- other narrative field already established (migrations/0011_engagement_report_narrative.sql):
-- optional free text on the engagement, TEXT NOT NULL DEFAULT '' so a writer gates the section on
-- plain truthiness and a report generated before this column had a value never renders an empty one.

ALTER TABLE engagement ADD COLUMN conclusion_text TEXT NOT NULL DEFAULT '';
