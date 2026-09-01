-- compliance_control_override is a specialist's own curated correction to a finding's derived
-- compliance-framework controls (task COMPLIANCE-OVERRIDE-CHECKPOINT, slice 2 of the compliance
-- mapping feature -- slice 1, task COMPLIANCE-NIST-SLICE, is the live CWE -> NIST 800-53 derivation
-- this table sits on top of, never replaces).
--
-- The derived mapping (internal/compliance.DeriveNISTControls, a CWE crosswalk union) is computed,
-- never stored -- "nada é gravado no achado; é computado," slice 1's own principle. This table is the
-- opposite: the one piece of compliance data that IS written, because a human curation decision has
-- to survive a later change to the crosswalk or to the finding's own linked techniques. "O derivado
-- fica vivo, a sobreposição curada congela" -- the same split PEART already uses for severity
-- (finding.severity vs. finding.severity_adjusted): one column always reflects the current computed
-- state, the other is a standing human correction that nothing recomputes away.
--
-- Three operations name what a row means, not what recomputing derived would ever produce on its
-- own: 'add' introduces a control the crosswalk did not derive; 'remove' suppresses one the crosswalk
-- does derive -- and keeps suppressing it even if a later crosswalk edit or a relinked technique makes
-- the crosswalk derive it again, because a removal is a decision about THIS finding, not a comment on
-- whether the crosswalk is right; 'refine' keeps a derived control but overrides its own relation,
-- confidence and condition. relation/confidence/condition are only meaningful for 'add' and 'refine'
-- (an override's own values then take precedence over whatever the same control would have derived to,
-- task COMPLIANCE-OVERRIDE-CHECKPOINT section 2's own "override explícito vence"); 'remove' carries
-- none of the three, since there is nothing left to describe once a control is suppressed.
--
-- framework is a plain string, not a CHECK'd enum: NIST-800-53 is the only value any code in this
-- repository ever writes today, but the whole point of this table is that ISO 27001, LGPD and CIS
-- slices to come reuse it unmodified -- internal/compliance's own ComposeControls is already generic
-- over framework, and constraining this column to today's one value here would force exactly the
-- reopening this task's own ticket says the schema must not need.
--
-- One row per (finding, framework, control): curating the same control twice is a correction to the
-- earlier decision, not a second one, so a later PUT upserts in place (ON CONFLICT) rather than
-- appending a second row -- current curated state, no history of every edit, the same "current state,
-- no log" shape finding's own severity_adjusted columns already use. created_by/created_at record who
-- made the CURRENT decision and when, for auditability (task's own requirement), re-stamped on every
-- upsert exactly like severity_adjusted_by/severity_adjusted_at already are.
CREATE TABLE compliance_control_override (
    id            TEXT PRIMARY KEY,
    finding_id    TEXT NOT NULL REFERENCES finding (id) ON DELETE CASCADE,
    framework     TEXT NOT NULL,
    control       TEXT NOT NULL,
    op            TEXT NOT NULL CHECK (op IN ('add', 'remove', 'refine')),
    relation      TEXT,
    confidence    TEXT,
    condition     TEXT NOT NULL DEFAULT '',
    created_by    TEXT REFERENCES user_account (id) ON DELETE RESTRICT,
    created_at    TEXT NOT NULL,
    CHECK (
        (op = 'remove' AND relation IS NULL AND confidence IS NULL AND condition = '')
        OR
        (op IN ('add', 'refine') AND relation IS NOT NULL AND confidence IS NOT NULL)
    )
) STRICT;

CREATE UNIQUE INDEX idx_compliance_control_override_unique
    ON compliance_control_override (finding_id, framework, control);

-- generated_report_compliance_control is what a report release freezes (task COMPLIANCE-OVERRIDE-
-- CHECKPOINT section 4): the composed (derived + override) controls the DPO's own review step showed,
-- at the moment release actually happened. Not the same freeze finding_revision already performs --
-- that one is per finding, at publish, and holds content; this one is per report, at release, and
-- holds the compliance view. A catalogue or technique-link change after release must never rewrite
-- what an already-released report is understood to have shown, the live-versus-frozen split this
-- task's own tests are built around; a report still in draft (never released) has no rows here at
-- all, and keeps reading the live, current composition every time, same as before this table existed.
--
-- crosswalk_version and nist_revision are copied per row, not looked up from a separate "which
-- crosswalk did this report use" column on generated_report: a future report mixing frameworks (once
-- ISO/LGPD slices land) needs the citable provenance to travel with each row's own framework, not
-- live at the report level where it would only ever be able to name one.
CREATE TABLE generated_report_compliance_control (
    id               TEXT PRIMARY KEY,
    report_id        TEXT NOT NULL REFERENCES generated_report (id) ON DELETE CASCADE,
    finding_id       TEXT NOT NULL REFERENCES finding (id) ON DELETE RESTRICT,
    framework        TEXT NOT NULL,
    control          TEXT NOT NULL,
    relation         TEXT NOT NULL,
    confidence       TEXT NOT NULL,
    condition        TEXT NOT NULL DEFAULT '',
    curated          INTEGER NOT NULL CHECK (curated IN (0, 1)),
    crosswalk_version TEXT NOT NULL DEFAULT '',
    nist_revision     TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX idx_generated_report_compliance_control_report ON generated_report_compliance_control (report_id);
CREATE INDEX idx_generated_report_compliance_control_finding ON generated_report_compliance_control (finding_id);
