-- risk is a new client-facing content field on finding: the business exposure a finding creates,
-- distinct from technical_description (the "what") and from the occasional deepening_impact (which
-- elaborates the technical consequence). Optional, primary in presentation, rendered only when
-- filled -- unlike the three required content fields, an empty risk on an existing finding must
-- never show an empty "Risks" heading, so an ordinary DEFAULT '' (docs/data-model.md section 1:
-- "texto opcional usa NOT NULL DEFAULT '' em vez de NULL") is exactly the right convention, the
-- same one every other optional text column on finding already follows.
--
-- finding is not empty in a real installation, but SQLite accepts ADD COLUMN with a constant
-- DEFAULT against an existing table without a rebuild -- it only refuses adding a NOT NULL column
-- with no default to a table that already has rows -- so this needs no table recreation the way
-- 0018's own NOT NULL fix over execution_coverage did.

ALTER TABLE finding ADD COLUMN risk TEXT NOT NULL DEFAULT '';
