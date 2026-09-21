-- The kind of document a generated report is, kept apart from the encoding it is written in
-- (ADR 0018). Until now `format` carried both: 'pdf', 'markdown' and 'xlsx' are encodings, while
-- 'kit' is a kind of document whose encoding happens to be fixed. The retest summary is a second
-- kind, and adding it as a format value would have repeated that conflation and, worse, required
-- rebuilding this table to widen a CHECK -- over three dependent tables and four migrations' worth
-- of added columns, on rows that are reports already delivered to clients.
--
-- So this is ADD COLUMN only. Nothing is rebuilt, no PRAGMA foreign_keys is touched, and every row
-- that already exists becomes 'full' by the default. 'kit' stays a format, the single documented
-- exception to what `format` now means: it never reaches a client, and moving it would cost exactly
-- the rebuild this avoids.
--
-- Both cross-column rules below are column constraints rather than table constraints, because
-- SQLite has no ALTER TABLE ... ADD CONSTRAINT: a table-level CHECK can only arrive with a rebuild.
-- A column CHECK may read the other columns of its own row, so the guarantee is the same one a
-- table constraint would give, and it applies to every future INSERT and UPDATE of either column.

-- The summary is a PDF and only a PDF: that is the form that circulates outside the system and the
-- one that can be signed. A second encoding for it is a decision to take with a reason, not a state
-- the database lets someone reach by accident.
ALTER TABLE generated_report ADD COLUMN document_kind TEXT NOT NULL DEFAULT 'full'
    CHECK (document_kind IN ('full', 'retest_summary')
           AND (document_kind <> 'retest_summary' OR format = 'pdf'));

-- The full report this summary was generated against, frozen at generation (ADR 0018, decision 2):
-- what is stored here and what is printed in the document are the same report, decided once. Null
-- when no released full report existed at that moment, which the summary then says in writing.
--
-- ON DELETE CASCADE because a summary's reference block is about that report: with the row gone
-- there is nothing for the stored id to mean. And only a summary may carry one -- a full report
-- pointing at another full report would be a shape nothing in this design has a reading for.
ALTER TABLE generated_report ADD COLUMN summary_of_report_id TEXT
    REFERENCES generated_report (id) ON DELETE CASCADE
    CHECK (summary_of_report_id IS NULL OR document_kind = 'retest_summary');
