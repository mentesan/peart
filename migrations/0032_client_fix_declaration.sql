-- The client's own statement about a finding: what they say they fixed (ADR 0021). It is the third
-- axis of the model and it touches neither of the other two.
--
-- finding.verification_status is what the consultancy VERIFIED, derived from the most recent retest
-- and written only by the retest service. finding.disposition is what the consultancy DECLARED about
-- the finding standing. This is what the CLIENT declares, and writing it into either of the others
-- would make the product lie in the one artefact it exists to produce: a report that says "verified"
-- with nobody having verified is worth nothing, and no interface added later repairs that.
--
-- Nothing here reaches finding_revision.snapshot or the render path. The report remains the
-- consultancy's assertion, and what it says about remediation comes from a retest.

-- Append only, and that is the design rather than a convenience. Correcting a declaration is
-- declaring again, and withdrawing one is declaring that too: the row that said "fixed" stays, so
-- nobody can take back what they said after a retest went against it. The same reasoning that makes
-- finding_revision immutable, applied to the other side of the conversation.
CREATE TABLE client_fix_declaration (
    id            TEXT PRIMARY KEY,
    finding_id    TEXT NOT NULL REFERENCES finding (id) ON DELETE CASCADE,

    -- The client's own vocabulary, deliberately sharing no value with verification_status or
    -- disposition. 'withdrawn' is how a client takes a declaration back without anything being
    -- deleted: it is the absence of a claim, stated as a claim, so the history stays readable.
    state         TEXT NOT NULL CHECK (state IN ('fixed', 'mitigated', 'withdrawn')),

    -- What they did, in their words. Optional, stored raw, escaped on output like every other piece
    -- of content in this product: this is the first text a client writes that a pentester reads, and
    -- the hostile-content model already covers it (CLAUDE.md invariants 3 and 4).
    note          TEXT NOT NULL DEFAULT '',

    -- Author as a plain column with a label beside it, never a foreign key, which is the shape
    -- audit_event already uses for actor_user_id and actor_label.
    --
    -- The reason is concrete. disposition_by references user_account with RESTRICT, and a RESTRICT
    -- here would make the portal account that declared impossible to remove -- rebuilding exactly
    -- the dead end that A-PORTAL-ACCOUNT-CAN-BE-REMOVED-NOT-ONLY-SILENCED closed, on a feature whose
    -- whole point is that the client relationship ends one day. With the id and the label on the
    -- row, deleting the account leaves the declaration legible and attributable.
    declared_by       TEXT,
    declared_by_label TEXT NOT NULL DEFAULT '',

    declared_at   TEXT NOT NULL
);

-- The current state of a finding is the newest row for it, so every read is this lookup and it
-- should not scan. Descending on declared_at with the id breaking ties, because two declarations in
-- the same second must still have an order, and a reader must not see them swap between loads.
CREATE INDEX idx_client_fix_declaration_finding
    ON client_fix_declaration (finding_id, declared_at DESC, id DESC);
