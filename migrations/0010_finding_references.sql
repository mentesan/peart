-- References: a client-facing content field for links/CVEs/advisories the pentester cites for a
-- finding, reported directly ("Faltou também o Campo 'Referências'") and positioned right before
-- exploitation_steps in CONTENT_FIELD_KEYS (web/js/components/finding-fields.js), the same "extra
-- fields" area every content field past the always-visible three already lives in.
--
-- Client-facing, unlike its new neighbour exploitation_steps: it belongs in finding_revision's own
-- snapshot (domain.FindingSnapshot, internal/store/publish.go's snapshotFromFinding) and is gated
-- by a report profile's own field visibility (internal/httpapi/profile.go's reportProfileFieldKeys),
-- the same treatment defense_note/deepening_impact/chain_note already get -- not one of the five
-- internal_only fields docs/prd.md section 4.2 names, which never leave this column at all.
--
-- Also added to library_item: a reusable template's own go-to references (an OWASP page, a CWE
-- entry) are exactly the kind of thing worth templating the same way executive_summary and
-- defense_note already are copied byte for byte into a finding at creation time
-- (CreateFindingFromLibraryItem, internal/store/finding.go).

ALTER TABLE finding ADD COLUMN references_note TEXT NOT NULL DEFAULT '';
ALTER TABLE library_item ADD COLUMN references_note TEXT NOT NULL DEFAULT '';
