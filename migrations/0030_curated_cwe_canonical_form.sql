-- Task CURATED-CODE-CANONICAL-FORM: a curated CWE stored as bare digits takes the canonical form.
--
-- A CWE curated by hand was stored exactly as typed, so "602" sat beside the "CWE-602" a linked
-- technique contributes. The union matches its two halves by (taxonomy, code), and those are two
-- different pairs: two chips on the card, two entries in the report, for one classification. New
-- writes are now stored as "CWE-<digits>" (store's own canonicalCuratedCode); this brings the rows
-- already written into the same form.
--
-- Only rows whose code is nothing but digits. That is the shape the report came from and the one
-- that can be converted without guessing; the other typed forms new writes accept are left as they
-- are here.
--
-- finding_revision is deliberately NOT touched. A published revision froze the classification as it
-- was on the day, "602" included, and rewriting a snapshot is exactly what ADR 0006 forbids. So after
-- this migration a published finding's working copy says "CWE-602" while its revision still says
-- "602". That divergence is intended, not missed: republishing produces a new revision with its own
-- hash, which is the normal path for any change to the working copy.
--
-- A finding that already holds both "602" and "CWE-602" would collide on idx_mapping_unique once
-- converted, so the bare-digit duplicate is removed first. The canonical row stays, with its label.

DELETE FROM finding_mapping
WHERE taxonomy = 'cwe'
  AND code <> ''
  AND code NOT GLOB '*[^0-9]*'
  AND EXISTS (
      SELECT 1 FROM finding_mapping AS canonical
      WHERE canonical.finding_id = finding_mapping.finding_id
        AND canonical.taxonomy = 'cwe'
        AND canonical.code = 'CWE-' || finding_mapping.code
  );

UPDATE finding_mapping
SET code = 'CWE-' || code
WHERE taxonomy = 'cwe'
  AND code <> ''
  AND code NOT GLOB '*[^0-9]*';
