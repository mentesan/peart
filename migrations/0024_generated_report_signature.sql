-- Task REPORT-SIGNED-IMPORT item 3: the artefact an admin gets back from an external signing
-- provider (ICP-Brasil, eIDAS, ...) for a milestone already released through PEART, imported and
-- attached to that generated_report row. One at most per report -- the UNIQUE index below, the same
-- shape idx_rendition_evidence already gives evidence_rendition -- since re-signing the same
-- milestone is a new milestone, not a second signature on the one PEART already has.
--
-- enc_scheme is pinned to 'none' unconditionally, tighter than generated_report's own
-- CHECK (enc_scheme IN ('age', 'none')): this table only ever exists to be served by the portal
-- (ADR 0007, docs/security.md section 7.1's "renditions client_facing / relatórios gerados: texto
-- claro"), so there is no legitimate 'age' row here, ever -- unlike generated_report, whose own
-- CHECK still allows for a future internal-only artefact class that would need to stay encrypted.
--
-- provider and signed_at are non-empty by CHECK, not merely NOT NULL DEFAULT '': the ticket names
-- both required operator input ("provedor, data da assinatura"), only reference is optional, and this
-- codebase's own convention is to make an always-required invariant structural where a CHECK can say
-- it, the same way generated_report's own CHECK (status <> 'failed' OR error <> '') does for its
-- error column. Whether generated_report_id itself already names a released report is not something
-- a CHECK can express (it depends on that other row's own released_at, a different table) -- the
-- store layer enforces that instead, in the same transaction, the same split ReleaseGeneratedReport
-- itself already draws between what SQL can guarantee and what application code must.
CREATE TABLE generated_report_signature (
    id                   TEXT PRIMARY KEY,
    generated_report_id  TEXT NOT NULL REFERENCES generated_report (id) ON DELETE CASCADE,
    storage_path         TEXT NOT NULL,
    size_bytes           INTEGER NOT NULL,
    sha256               TEXT NOT NULL,
    enc_scheme           TEXT NOT NULL DEFAULT 'none' CHECK (enc_scheme = 'none'),
    provider             TEXT NOT NULL CHECK (provider <> ''),
    signed_at            TEXT NOT NULL CHECK (signed_at <> ''),
    reference            TEXT NOT NULL DEFAULT '',
    imported_by          TEXT REFERENCES user_account (id) ON DELETE RESTRICT,
    imported_at          TEXT NOT NULL
) STRICT;

CREATE UNIQUE INDEX idx_generated_report_signature_report ON generated_report_signature (generated_report_id);
