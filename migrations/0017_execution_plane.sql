-- Schema only, for the execution plane: techniques (testing procedures that map onto WSTG/ASVS
-- entries and CWE weaknesses, catalogs/techniques/*.yaml, internal/techniques) and methodologies
-- (an ordered sequence of steps, each a set of techniques) that an engagement can adopt, plus
-- per-(asset, step, technique) coverage tracking analogous to the existing checklist coverage
-- table. No importer and no application logic land in this migration -- just the tables a later
-- task's importer and coverage UI will write to and read from.
--
-- technique mirrors framework/test_case's own two-level shape (a catalogue entry, importable and
-- re-importable), but content is split from identity for a reason test_case never needed: a
-- technique's title, applies_to, references and mappings are frozen across locales (identical
-- translations of the same procedure), while seven fields (objective, requirements, procedure,
-- secure_behavior, evidence, safety, remediation) vary per locale -- exactly the frozen-spine split
-- internal/techniques.integrity_test.go already enforces against the source YAML files. technique
-- itself carries the frozen half; technique_locale carries one locale's own translation of the
-- other seven. origin distinguishes a technique PEART ships (system) from one an installation wrote
-- or customised (user), the same distinction methodology and methodology_step both make for their
-- own rows; edited marks a system technique an installation has since modified in place, so a later
-- re-import of the same external_id knows not to overwrite it silently.
--
-- applies_to (technique) and requirements/procedure/evidence (technique_locale) are stored as JSON
-- text, the same convention evidence_annotation.shapes and finding_revision.snapshot already use
-- for a short structured list that has no reason to become its own relational table. technique's
-- own mappings and references, by contrast, are real child tables (technique_mapping,
-- technique_reference) -- richer, multi-column rows, the same shape finding_mapping and
-- library_item_mapping already use for the same kind of data.
--
-- methodology_step_technique links one step to the techniques it runs, in a chosen order
-- (position), independent of technique_mapping's own WSTG/ASVS/CWE cross-references. An engagement
-- adopts at most one methodology (engagement_methodology, one row per engagement, the same
-- single-owner shape finding_lock already uses for finding_id), unlike engagement_framework, which
-- allows several checklists side by side -- a methodology is the engagement's own testing plan, not
-- one of several reference checklists consulted alongside it.
--
-- execution_coverage is coverage's own sibling for the execution plane: one row per (engagement,
-- asset, methodology_step, technique), same status vocabulary, reason left nullable rather than
-- NOT NULL DEFAULT '' since this task defines no importer or write path yet to decide what an
-- absent reason should default to.
--
-- finding gains three nullable columns recording which technique and step produced it, the same
-- "no reason to have run" default every other origin_*/library_item_* column on finding already
-- has (ALTER TABLE ADD COLUMN, no rebuild needed for a new nullable column). technique_snapshot is
-- a JSON snapshot of the technique's own content at the moment the finding was created from it --
-- the same reasoning finding_revision.snapshot already freezes a point-in-time copy, since the
-- technique itself may be edited or re-imported afterward. origin_test_case_id is untouched.

-- ---------------------------------------------------------------------------
-- Techniques
-- ---------------------------------------------------------------------------

CREATE TABLE technique (
    id          TEXT PRIMARY KEY,
    -- Stable identifier from the technique catalogue file, e.g. TECH-AUTHZ-001. Never regenerated,
    -- never reused.
    external_id TEXT NOT NULL,
    -- Frozen spine (docs/framework-format.md's own sibling reasoning for techniques): identical
    -- across every locale translating this technique, so it lives here, never in technique_locale.
    title       TEXT NOT NULL,
    -- JSON list of asset kinds this technique applies to: any of "web", "rest_api", "graphql".
    applies_to  TEXT NOT NULL DEFAULT '[]',
    origin      TEXT NOT NULL CHECK (origin IN ('system', 'user')),
    -- Set once an installation modifies a system technique in place, so a later re-import of the
    -- same external_id knows not to silently overwrite the local edit.
    edited      INTEGER NOT NULL DEFAULT 0 CHECK (edited IN (0, 1)),
    created_at  TEXT NOT NULL,
    updated_at  TEXT NOT NULL
) STRICT;

CREATE UNIQUE INDEX idx_technique_external_id ON technique (external_id);

-- One locale's own translation of technique's seven translatable fields. Frozen fields (title,
-- applies_to, references, mappings) live on technique and its child tables instead, never
-- duplicated here.
CREATE TABLE technique_locale (
    id              TEXT PRIMARY KEY,
    technique_id    TEXT NOT NULL REFERENCES technique (id) ON DELETE CASCADE,
    locale          TEXT NOT NULL,
    objective       TEXT NOT NULL DEFAULT '',
    -- JSON list of strings.
    requirements    TEXT NOT NULL DEFAULT '[]',
    -- JSON list of strings, in order.
    procedure       TEXT NOT NULL DEFAULT '[]',
    secure_behavior TEXT NOT NULL DEFAULT '',
    -- JSON list of strings.
    evidence        TEXT NOT NULL DEFAULT '[]',
    safety          TEXT NOT NULL DEFAULT '',
    remediation     TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE UNIQUE INDEX idx_technique_locale_unique ON technique_locale (technique_id, locale);

-- A checklist entry or weakness this technique corresponds to. A WSTG or ASVS mapping carries
-- framework, code and version, and leaves title empty -- the title is resolved from the matching
-- framework catalogue (test_case) instead of being duplicated here. A CWE mapping carries
-- framework, code and title, and leaves version empty: CWE has no version of its own to name.
CREATE TABLE technique_mapping (
    id           TEXT PRIMARY KEY,
    technique_id TEXT NOT NULL REFERENCES technique (id) ON DELETE CASCADE,
    framework    TEXT NOT NULL CHECK (framework IN ('WSTG', 'ASVS', 'CWE')),
    code         TEXT NOT NULL,
    version      TEXT,
    title        TEXT
) STRICT;

CREATE INDEX idx_technique_mapping_technique ON technique_mapping (technique_id);

CREATE TABLE technique_reference (
    id           TEXT PRIMARY KEY,
    technique_id TEXT NOT NULL REFERENCES technique (id) ON DELETE CASCADE,
    title        TEXT NOT NULL DEFAULT '',
    publisher    TEXT NOT NULL DEFAULT '',
    type         TEXT NOT NULL DEFAULT '',
    url          TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX idx_technique_reference_technique ON technique_reference (technique_id);

-- ---------------------------------------------------------------------------
-- Methodologies
-- ---------------------------------------------------------------------------

CREATE TABLE methodology (
    id      TEXT PRIMARY KEY,
    slug    TEXT NOT NULL,
    title   TEXT NOT NULL,
    version TEXT NOT NULL,
    origin  TEXT NOT NULL CHECK (origin IN ('system', 'user'))
) STRICT;

CREATE UNIQUE INDEX idx_methodology_slug_version ON methodology (slug, version);

CREATE TABLE methodology_step (
    id             TEXT PRIMARY KEY,
    methodology_id TEXT NOT NULL REFERENCES methodology (id) ON DELETE CASCADE,
    position       INTEGER NOT NULL,
    title          TEXT NOT NULL,
    objective      TEXT NOT NULL DEFAULT '',
    origin         TEXT NOT NULL CHECK (origin IN ('system', 'user'))
) STRICT;

CREATE UNIQUE INDEX idx_methodology_step_position ON methodology_step (methodology_id, position);

-- Which techniques a step runs, and in what order. Independent of technique_mapping's own
-- WSTG/ASVS/CWE cross-references: this is the methodology's own chosen sequence, not a taxonomy.
CREATE TABLE methodology_step_technique (
    id                  TEXT PRIMARY KEY,
    methodology_step_id TEXT NOT NULL REFERENCES methodology_step (id) ON DELETE CASCADE,
    technique_id        TEXT NOT NULL REFERENCES technique (id) ON DELETE RESTRICT,
    position            INTEGER NOT NULL
) STRICT;

CREATE UNIQUE INDEX idx_step_technique_unique ON methodology_step_technique (methodology_step_id, technique_id);

-- An engagement adopts at most one methodology, the same single-owner shape finding_lock already
-- uses for finding_id: the primary key is the owning row's own id, not a separate surrogate one.
CREATE TABLE engagement_methodology (
    engagement_id  TEXT PRIMARY KEY REFERENCES engagement (id) ON DELETE CASCADE,
    methodology_id TEXT NOT NULL REFERENCES methodology (id) ON DELETE RESTRICT
) STRICT;

-- ---------------------------------------------------------------------------
-- Execution coverage
-- ---------------------------------------------------------------------------

-- coverage's own sibling for the execution plane: one row per (engagement, asset,
-- methodology_step, technique) instead of per (asset, test_case). No CHECK tying reason to status
-- yet, unlike coverage's own: the write path that would decide what an absent reason means belongs
-- to a later task, not to this schema-only one.
CREATE TABLE execution_coverage (
    id                   TEXT PRIMARY KEY,
    engagement_id        TEXT NOT NULL REFERENCES engagement (id) ON DELETE CASCADE,
    asset_id             TEXT NOT NULL REFERENCES asset (id) ON DELETE CASCADE,
    methodology_step_id  TEXT NOT NULL REFERENCES methodology_step (id) ON DELETE RESTRICT,
    technique_id         TEXT NOT NULL REFERENCES technique (id) ON DELETE RESTRICT,
    status               TEXT NOT NULL DEFAULT 'not_tested' CHECK (status IN (
                             'tested_no_finding', 'tested_with_finding',
                             'not_tested', 'not_applicable')),
    reason               TEXT,
    origin               TEXT NOT NULL DEFAULT 'manual',
    updated_by           TEXT REFERENCES user_account (id) ON DELETE RESTRICT,
    updated_at           TEXT NOT NULL
) STRICT;

CREATE UNIQUE INDEX idx_execution_coverage_unique
    ON execution_coverage (engagement_id, asset_id, methodology_step_id, technique_id);
CREATE INDEX idx_execution_coverage_engagement ON execution_coverage (engagement_id);

-- ---------------------------------------------------------------------------
-- Finding origin
-- ---------------------------------------------------------------------------

ALTER TABLE finding ADD COLUMN origin_technique_id TEXT REFERENCES technique (id) ON DELETE SET NULL;
ALTER TABLE finding ADD COLUMN origin_step_id TEXT REFERENCES methodology_step (id) ON DELETE SET NULL;
-- JSON snapshot of the originating technique's own content at the moment this finding was created
-- from it -- the same point-in-time-freeze reasoning finding_revision.snapshot already applies,
-- since the technique itself may be edited or re-imported afterward.
ALTER TABLE finding ADD COLUMN technique_snapshot TEXT;
