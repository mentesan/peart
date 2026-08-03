-- PEART initial schema.
-- SQLite, STRICT tables. Identifiers are ULIDs stored as TEXT.
-- Timestamps are RFC 3339 in UTC, e.g. 2026-07-31T14:05:00Z. Dates are YYYY-MM-DD.
-- Booleans are INTEGER constrained to 0 or 1.
-- Enumerations are enforced by CHECK so that an invalid value cannot be written by any client.
-- Required per-connection pragmas are documented in docs/data-model.md and are not set here.

-- ---------------------------------------------------------------------------
-- Meta
-- ---------------------------------------------------------------------------

CREATE TABLE schema_migration (
    version    TEXT PRIMARY KEY,
    applied_at TEXT NOT NULL
) STRICT;

CREATE TABLE app_setting (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL
) STRICT;

-- ---------------------------------------------------------------------------
-- Clients
-- ---------------------------------------------------------------------------

CREATE TABLE client (
    id           TEXT PRIMARY KEY,
    legal_name   TEXT NOT NULL,
    display_name TEXT NOT NULL,
    logo_path    TEXT,
    notes        TEXT NOT NULL DEFAULT '',
    is_active    INTEGER NOT NULL DEFAULT 1 CHECK (is_active IN (0, 1)),
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL
) STRICT;

CREATE TABLE client_contact (
    id            TEXT PRIMARY KEY,
    client_id     TEXT NOT NULL REFERENCES client (id) ON DELETE CASCADE,
    name          TEXT NOT NULL,
    email         TEXT,
    phone         TEXT,
    role          TEXT NOT NULL DEFAULT '',
    -- Authorizers signed off on the test window and appear on the report cover.
    is_authorizer INTEGER NOT NULL DEFAULT 0 CHECK (is_authorizer IN (0, 1)),
    created_at    TEXT NOT NULL
) STRICT;

CREATE INDEX idx_client_contact_client ON client_contact (client_id);

-- ---------------------------------------------------------------------------
-- Users, sessions, authentication
-- ---------------------------------------------------------------------------

CREATE TABLE user_account (
    id              TEXT PRIMARY KEY,
    kind            TEXT NOT NULL CHECK (kind IN ('internal', 'client')),
    -- Internal accounts carry a role and no client. Client accounts carry a client and no role.
    role            TEXT CHECK (role IN ('admin', 'pentester')),
    client_id       TEXT REFERENCES client (id) ON DELETE RESTRICT,
    email           TEXT NOT NULL,
    display_name    TEXT NOT NULL,
    avatar_path     TEXT,
    locale          TEXT NOT NULL DEFAULT 'en',
    password_hash   TEXT NOT NULL,
    totp_secret_enc BLOB,
    totp_enabled    INTEGER NOT NULL DEFAULT 0 CHECK (totp_enabled IN (0, 1)),
    is_active       INTEGER NOT NULL DEFAULT 1 CHECK (is_active IN (0, 1)),
    failed_attempts INTEGER NOT NULL DEFAULT 0,
    locked_until    TEXT,
    last_login_at   TEXT,
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL,
    CHECK (
        (kind = 'internal' AND role IS NOT NULL AND client_id IS NULL)
        OR
        (kind = 'client' AND role IS NULL AND client_id IS NOT NULL)
    ),
    -- TOTP is mandatory for active internal accounts.
    CHECK (kind = 'client' OR totp_enabled = 1 OR is_active = 0)
) STRICT;

CREATE UNIQUE INDEX idx_user_email ON user_account (email);
CREATE INDEX idx_user_client ON user_account (client_id);

CREATE TABLE recovery_code (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES user_account (id) ON DELETE CASCADE,
    code_hash  TEXT NOT NULL,
    used_at    TEXT,
    created_at TEXT NOT NULL
) STRICT;

CREATE INDEX idx_recovery_user ON recovery_code (user_id);

CREATE TABLE session (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES user_account (id) ON DELETE CASCADE,
    surface      TEXT NOT NULL CHECK (surface IN ('internal', 'portal')),
    token_hash   TEXT NOT NULL,
    ip           TEXT NOT NULL DEFAULT '',
    user_agent   TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    expires_at   TEXT NOT NULL,
    revoked_at   TEXT
) STRICT;

CREATE UNIQUE INDEX idx_session_token ON session (token_hash);
CREATE INDEX idx_session_user ON session (user_id);

CREATE TABLE api_token (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES user_account (id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    token_hash   TEXT NOT NULL,
    last_used_at TEXT,
    expires_at   TEXT,
    revoked_at   TEXT,
    created_at   TEXT NOT NULL
) STRICT;

CREATE UNIQUE INDEX idx_api_token_hash ON api_token (token_hash);

-- ---------------------------------------------------------------------------
-- Frameworks
-- ---------------------------------------------------------------------------

CREATE TABLE framework (
    id          TEXT PRIMARY KEY,
    slug        TEXT NOT NULL,
    name        TEXT NOT NULL,
    -- Version of the catalogue itself, as declared by the import file, e.g. "WSTG 4.2".
    version     TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    source_url  TEXT,
    is_seed     INTEGER NOT NULL DEFAULT 0 CHECK (is_seed IN (0, 1)),
    is_active   INTEGER NOT NULL DEFAULT 1 CHECK (is_active IN (0, 1)),
    created_at  TEXT NOT NULL,
    updated_at  TEXT NOT NULL
) STRICT;

CREATE UNIQUE INDEX idx_framework_slug ON framework (slug);

CREATE TABLE test_case_category (
    id           TEXT PRIMARY KEY,
    framework_id TEXT NOT NULL REFERENCES framework (id) ON DELETE CASCADE,
    code         TEXT NOT NULL,
    name         TEXT NOT NULL,
    position     INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE UNIQUE INDEX idx_category_code ON test_case_category (framework_id, code);

CREATE TABLE test_case (
    id           TEXT PRIMARY KEY,
    framework_id TEXT NOT NULL REFERENCES framework (id) ON DELETE CASCADE,
    category_id  TEXT NOT NULL REFERENCES test_case_category (id) ON DELETE CASCADE,
    -- Stable identifier from the import file. Never regenerated, never reused.
    code         TEXT NOT NULL,
    title        TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    position     INTEGER NOT NULL DEFAULT 0,
    is_active    INTEGER NOT NULL DEFAULT 1 CHECK (is_active IN (0, 1))
) STRICT;

CREATE UNIQUE INDEX idx_test_case_code ON test_case (framework_id, code);
CREATE INDEX idx_test_case_category ON test_case (category_id);

-- ---------------------------------------------------------------------------
-- Report profiles
-- ---------------------------------------------------------------------------

CREATE TABLE report_profile (
    id                    TEXT PRIMARY KEY,
    slug                  TEXT NOT NULL,
    name                  TEXT NOT NULL,
    is_builtin            INTEGER NOT NULL DEFAULT 0 CHECK (is_builtin IN (0, 1)),
    chain_mode            TEXT NOT NULL DEFAULT 'none'
                          CHECK (chain_mode IN ('none', 'summary', 'full')),
    coverage_detail       TEXT NOT NULL DEFAULT 'none'
                          CHECK (coverage_detail IN ('none', 'category', 'item')),
    -- NULL means inherit the engagement locale.
    locale                TEXT,
    watermark_text        TEXT NOT NULL DEFAULT '',
    confidentiality_label TEXT NOT NULL DEFAULT '',
    created_at            TEXT NOT NULL,
    updated_at            TEXT NOT NULL
) STRICT;

CREATE UNIQUE INDEX idx_profile_slug ON report_profile (slug);

CREATE TABLE report_profile_section (
    profile_id  TEXT NOT NULL REFERENCES report_profile (id) ON DELETE CASCADE,
    section_key TEXT NOT NULL,
    enabled     INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    position    INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (profile_id, section_key)
) STRICT;

CREATE TABLE report_profile_field (
    profile_id TEXT NOT NULL REFERENCES report_profile (id) ON DELETE CASCADE,
    field_key  TEXT NOT NULL,
    enabled    INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    PRIMARY KEY (profile_id, field_key)
) STRICT;

-- ---------------------------------------------------------------------------
-- Engagements and assets
-- ---------------------------------------------------------------------------

CREATE TABLE engagement (
    id                    TEXT PRIMARY KEY,
    client_id             TEXT NOT NULL REFERENCES client (id) ON DELETE RESTRICT,
    -- Human readable code, format <YEAR>-<SEQ>, e.g. 2026-014. Immutable.
    code                  TEXT NOT NULL,
    title                 TEXT NOT NULL,
    status                TEXT NOT NULL DEFAULT 'planning'
                          CHECK (status IN ('planning', 'in_progress', 'reporting', 'closed')),
    lead_user_id          TEXT REFERENCES user_account (id) ON DELETE RESTRICT,
    starts_on             TEXT,
    ends_on               TEXT,
    test_window_start     TEXT,
    test_window_end       TEXT,
    timezone              TEXT NOT NULL DEFAULT 'UTC',
    report_locale         TEXT NOT NULL DEFAULT 'en',
    -- Governs what the client portal shows for this engagement.
    portal_profile_id     TEXT REFERENCES report_profile (id) ON DELETE SET NULL,
    scope_text            TEXT NOT NULL DEFAULT '',
    methodology_text      TEXT NOT NULL DEFAULT '',
    retention_until       TEXT,
    retention_owner       TEXT NOT NULL DEFAULT '',
    -- Per-engagement data key, wrapped by the installation master key.
    -- Cleared by the purge command; destroying it is what makes old backups unreadable.
    data_key_enc          BLOB,
    data_key_destroyed_at TEXT,
    -- Monotonic counter backing finding.seq. Never decremented, even after deletions.
    finding_seq           INTEGER NOT NULL DEFAULT 0,
    created_at            TEXT NOT NULL,
    updated_at            TEXT NOT NULL
) STRICT;

CREATE UNIQUE INDEX idx_engagement_code ON engagement (code);
CREATE INDEX idx_engagement_client ON engagement (client_id);

CREATE TABLE engagement_source_ip (
    id            TEXT PRIMARY KEY,
    engagement_id TEXT NOT NULL REFERENCES engagement (id) ON DELETE CASCADE,
    address       TEXT NOT NULL,
    note          TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX idx_source_ip_engagement ON engagement_source_ip (engagement_id);

CREATE TABLE engagement_member (
    engagement_id TEXT NOT NULL REFERENCES engagement (id) ON DELETE CASCADE,
    user_id       TEXT NOT NULL REFERENCES user_account (id) ON DELETE RESTRICT,
    added_at      TEXT NOT NULL,
    PRIMARY KEY (engagement_id, user_id)
) STRICT;

CREATE TABLE engagement_framework (
    engagement_id TEXT NOT NULL REFERENCES engagement (id) ON DELETE CASCADE,
    framework_id  TEXT NOT NULL REFERENCES framework (id) ON DELETE RESTRICT,
    position      INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (engagement_id, framework_id)
) STRICT;

CREATE TABLE asset (
    id            TEXT PRIMARY KEY,
    engagement_id TEXT NOT NULL REFERENCES engagement (id) ON DELETE CASCADE,
    name          TEXT NOT NULL,
    kind          TEXT NOT NULL CHECK (kind IN (
                      'web_app', 'api', 'mobile_app', 'network',
                      'cloud', 'desktop_app', 'iot', 'other')),
    kind_other    TEXT NOT NULL DEFAULT '',
    test_type     TEXT NOT NULL DEFAULT 'gray_box'
                  CHECK (test_type IN ('black_box', 'gray_box', 'white_box')),
    scope_text    TEXT NOT NULL DEFAULT '',
    position      INTEGER NOT NULL DEFAULT 0,
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL,
    CHECK (kind <> 'other' OR kind_other <> '')
) STRICT;

CREATE INDEX idx_asset_engagement ON asset (engagement_id);

-- ---------------------------------------------------------------------------
-- Coverage
-- ---------------------------------------------------------------------------

CREATE TABLE coverage (
    id            TEXT PRIMARY KEY,
    engagement_id TEXT NOT NULL REFERENCES engagement (id) ON DELETE CASCADE,
    asset_id      TEXT NOT NULL REFERENCES asset (id) ON DELETE CASCADE,
    test_case_id  TEXT NOT NULL REFERENCES test_case (id) ON DELETE RESTRICT,
    status        TEXT NOT NULL DEFAULT 'not_tested' CHECK (status IN (
                      'tested_no_finding', 'tested_with_finding',
                      'not_tested', 'not_applicable')),
    reason        TEXT NOT NULL DEFAULT '',
    -- 'manual' rows are never overwritten by a later bulk action on the category.
    origin        TEXT NOT NULL DEFAULT 'default'
                  CHECK (origin IN ('default', 'bulk', 'manual')),
    updated_by    TEXT REFERENCES user_account (id) ON DELETE RESTRICT,
    updated_at    TEXT NOT NULL,
    -- A deliberate non-default "not tested" or "not applicable" must carry a reason.
    CHECK (origin = 'default' OR status NOT IN ('not_tested', 'not_applicable') OR reason <> '')
) STRICT;

CREATE UNIQUE INDEX idx_coverage_unique ON coverage (asset_id, test_case_id);
CREATE INDEX idx_coverage_engagement ON coverage (engagement_id);

-- ---------------------------------------------------------------------------
-- Finding library
-- ---------------------------------------------------------------------------

CREATE TABLE library_item (
    id                    TEXT PRIMARY KEY,
    title                 TEXT NOT NULL,
    class                 TEXT NOT NULL DEFAULT 'vulnerability'
                          CHECK (class IN ('vulnerability', 'observation', 'defect')),
    severity              TEXT NOT NULL
                          CHECK (severity IN ('critical', 'high', 'medium', 'low', 'info')),
    executive_summary     TEXT NOT NULL DEFAULT '',
    technical_description TEXT NOT NULL DEFAULT '',
    recommendation        TEXT NOT NULL DEFAULT '',
    defense_note          TEXT NOT NULL DEFAULT '',
    exploitation_steps    TEXT NOT NULL DEFAULT '',
    -- Bumped on every edit. Copied into finding.library_item_version at use time.
    version               INTEGER NOT NULL DEFAULT 1,
    usage_count           INTEGER NOT NULL DEFAULT 0,
    is_active             INTEGER NOT NULL DEFAULT 1 CHECK (is_active IN (0, 1)),
    created_by            TEXT REFERENCES user_account (id) ON DELETE RESTRICT,
    created_at            TEXT NOT NULL,
    updated_at            TEXT NOT NULL
) STRICT;

CREATE TABLE library_item_mapping (
    id       TEXT PRIMARY KEY,
    item_id  TEXT NOT NULL REFERENCES library_item (id) ON DELETE CASCADE,
    taxonomy TEXT NOT NULL CHECK (taxonomy IN ('cwe', 'owasp', 'capec', 'other')),
    code     TEXT NOT NULL,
    label    TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE UNIQUE INDEX idx_lib_mapping_unique ON library_item_mapping (item_id, taxonomy, code);

CREATE TABLE library_item_tag (
    item_id TEXT NOT NULL REFERENCES library_item (id) ON DELETE CASCADE,
    tag     TEXT NOT NULL,
    PRIMARY KEY (item_id, tag)
) STRICT;

-- ---------------------------------------------------------------------------
-- Findings
-- ---------------------------------------------------------------------------

CREATE TABLE finding (
    id            TEXT PRIMARY KEY,
    engagement_id TEXT NOT NULL REFERENCES engagement (id) ON DELETE CASCADE,
    asset_id      TEXT NOT NULL REFERENCES asset (id) ON DELETE CASCADE,
    -- Sequence within the engagement. Immutable once assigned.
    seq           INTEGER NOT NULL,
    -- Denormalised "<engagement.code>-<seq>", e.g. 2026-014-07. Immutable, quoted to the client.
    display_id    TEXT NOT NULL,

    title         TEXT NOT NULL,
    class         TEXT NOT NULL DEFAULT 'vulnerability'
                  CHECK (class IN ('vulnerability', 'observation', 'defect')),
    severity      TEXT NOT NULL
                  CHECK (severity IN ('critical', 'high', 'medium', 'low', 'info')),
    severity_adjusted      TEXT
                  CHECK (severity_adjusted IN ('critical', 'high', 'medium', 'low', 'info')),
    severity_adjust_reason TEXT NOT NULL DEFAULT '',
    severity_adjusted_by   TEXT REFERENCES user_account (id) ON DELETE RESTRICT,
    severity_adjusted_at   TEXT,

    cvss_vector   TEXT,
    cvss_score    REAL,

    -- Derived from the most recent retest. Written only by the retest service. Never editable.
    verification_status TEXT NOT NULL DEFAULT 'open' CHECK (verification_status IN (
                      'open', 'partially_fixed', 'fixed', 'reopened')),
    -- Declared, independent of verification.
    disposition        TEXT NOT NULL DEFAULT 'none' CHECK (disposition IN (
                      'none', 'risk_accepted', 'false_positive', 'out_of_scope')),
    disposition_reason TEXT NOT NULL DEFAULT '',
    disposition_by     TEXT REFERENCES user_account (id) ON DELETE RESTRICT,
    disposition_at     TEXT,

    remediation_due_on TEXT,

    -- Working copy. Published content lives in finding_revision.snapshot.
    executive_summary      TEXT NOT NULL DEFAULT '',
    technical_description  TEXT NOT NULL DEFAULT '',
    recommendation         TEXT NOT NULL DEFAULT '',
    defense_note           TEXT NOT NULL DEFAULT '',
    deepening_impact       TEXT NOT NULL DEFAULT '',
    chain_note             TEXT NOT NULL DEFAULT '',
    -- internal_only fields. Never selected by the portal surface.
    exploitation_steps     TEXT NOT NULL DEFAULT '',
    reproduction_checklist TEXT NOT NULL DEFAULT '',
    objection_draft        TEXT NOT NULL DEFAULT '',
    presentation_notes     TEXT NOT NULL DEFAULT '',

    origin_test_case_id   TEXT REFERENCES test_case (id) ON DELETE SET NULL,
    library_item_id       TEXT REFERENCES library_item (id) ON DELETE SET NULL,
    library_item_version  INTEGER,

    published_revision_id TEXT REFERENCES finding_revision (id) ON DELETE RESTRICT,
    has_pending_changes   INTEGER NOT NULL DEFAULT 0 CHECK (has_pending_changes IN (0, 1)),

    created_by    TEXT REFERENCES user_account (id) ON DELETE RESTRICT,
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL,

    -- CVSS is structurally absent for anything that is not a vulnerability.
    CHECK (class = 'vulnerability' OR (cvss_vector IS NULL AND cvss_score IS NULL)),
    CHECK (cvss_score IS NULL OR (cvss_score >= 0.0 AND cvss_score <= 10.0)),
    CHECK (severity_adjusted IS NULL OR severity_adjust_reason <> ''),
    CHECK (disposition = 'none' OR disposition_reason <> '')
) STRICT;

CREATE UNIQUE INDEX idx_finding_seq ON finding (engagement_id, seq);
CREATE UNIQUE INDEX idx_finding_display ON finding (display_id);
CREATE INDEX idx_finding_asset ON finding (asset_id);
CREATE INDEX idx_finding_engagement_sev ON finding (engagement_id, severity);
CREATE INDEX idx_finding_published ON finding (engagement_id, published_revision_id);

CREATE TABLE finding_revision (
    id           TEXT PRIMARY KEY,
    finding_id   TEXT NOT NULL REFERENCES finding (id) ON DELETE CASCADE,
    number       INTEGER NOT NULL,
    -- JSON snapshot of the client_facing fields at publication time. Immutable.
    snapshot     TEXT NOT NULL,
    -- SHA-256 of the canonical snapshot, used to skip no-op publications.
    content_hash TEXT NOT NULL,
    note         TEXT NOT NULL DEFAULT '',
    created_by   TEXT REFERENCES user_account (id) ON DELETE RESTRICT,
    created_at   TEXT NOT NULL
) STRICT;

CREATE UNIQUE INDEX idx_revision_number ON finding_revision (finding_id, number);

CREATE TABLE finding_lock (
    finding_id  TEXT PRIMARY KEY REFERENCES finding (id) ON DELETE CASCADE,
    user_id     TEXT NOT NULL REFERENCES user_account (id) ON DELETE CASCADE,
    acquired_at TEXT NOT NULL,
    expires_at  TEXT NOT NULL
) STRICT;

CREATE TABLE finding_mapping (
    id         TEXT PRIMARY KEY,
    finding_id TEXT NOT NULL REFERENCES finding (id) ON DELETE CASCADE,
    taxonomy   TEXT NOT NULL CHECK (taxonomy IN ('cwe', 'owasp', 'capec', 'other')),
    code       TEXT NOT NULL,
    label      TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE UNIQUE INDEX idx_mapping_unique ON finding_mapping (finding_id, taxonomy, code);

CREATE TABLE retest (
    id           TEXT PRIMARY KEY,
    finding_id   TEXT NOT NULL REFERENCES finding (id) ON DELETE CASCADE,
    performed_on TEXT NOT NULL,
    result       TEXT NOT NULL CHECK (result IN (
                     'effective', 'partially_effective', 'ineffective')),
    notes        TEXT NOT NULL DEFAULT '',
    performed_by TEXT REFERENCES user_account (id) ON DELETE RESTRICT,
    created_at   TEXT NOT NULL
) STRICT;

CREATE INDEX idx_retest_finding ON retest (finding_id, performed_on);

-- Sparse by design: one row only where a finding departs from the profile default.
CREATE TABLE report_profile_field_override (
    profile_id TEXT NOT NULL REFERENCES report_profile (id) ON DELETE CASCADE,
    finding_id TEXT NOT NULL REFERENCES finding (id) ON DELETE CASCADE,
    field_key  TEXT NOT NULL,
    visible    INTEGER NOT NULL CHECK (visible IN (0, 1)),
    PRIMARY KEY (profile_id, finding_id, field_key)
) STRICT;

-- ---------------------------------------------------------------------------
-- Attack chains
-- ---------------------------------------------------------------------------

CREATE TABLE attack_chain (
    id            TEXT PRIMARY KEY,
    engagement_id TEXT NOT NULL REFERENCES engagement (id) ON DELETE CASCADE,
    title         TEXT NOT NULL,
    summary       TEXT NOT NULL DEFAULT '',
    narrative     TEXT NOT NULL DEFAULT '',
    -- Authored, not derived: chaining often yields a severity higher than any component.
    resulting_severity TEXT NOT NULL
                  CHECK (resulting_severity IN ('critical', 'high', 'medium', 'low', 'info')),
    created_by    TEXT REFERENCES user_account (id) ON DELETE RESTRICT,
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL
) STRICT;

CREATE INDEX idx_chain_engagement ON attack_chain (engagement_id);

CREATE TABLE attack_chain_step (
    chain_id   TEXT NOT NULL REFERENCES attack_chain (id) ON DELETE CASCADE,
    finding_id TEXT NOT NULL REFERENCES finding (id) ON DELETE CASCADE,
    position   INTEGER NOT NULL,
    note       TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (chain_id, finding_id)
) STRICT;

CREATE UNIQUE INDEX idx_chain_position ON attack_chain_step (chain_id, position);

-- ---------------------------------------------------------------------------
-- Evidence
-- ---------------------------------------------------------------------------

CREATE TABLE evidence (
    id                TEXT PRIMARY KEY,
    engagement_id     TEXT NOT NULL REFERENCES engagement (id) ON DELETE CASCADE,
    finding_id        TEXT REFERENCES finding (id) ON DELETE CASCADE,
    retest_id         TEXT REFERENCES retest (id) ON DELETE CASCADE,
    kind              TEXT NOT NULL CHECK (kind IN ('image', 'video', 'text', 'document')),
    -- MIME type determined from magic bytes at ingest. Never taken from the client.
    mime              TEXT NOT NULL,
    original_filename TEXT NOT NULL DEFAULT '',
    -- Random name, no user-derived component. Relative to the evidence root.
    storage_path      TEXT NOT NULL,
    size_bytes        INTEGER NOT NULL,
    sha256            TEXT NOT NULL,
    enc_scheme        TEXT NOT NULL DEFAULT 'age' CHECK (enc_scheme IN ('age', 'none')),
    caption           TEXT NOT NULL DEFAULT '',
    position          INTEGER NOT NULL DEFAULT 0,
    created_by        TEXT REFERENCES user_account (id) ON DELETE RESTRICT,
    created_at        TEXT NOT NULL,
    -- Attached to exactly one of finding or retest.
    CHECK ((finding_id IS NOT NULL) <> (retest_id IS NOT NULL))
) STRICT;

CREATE INDEX idx_evidence_finding ON evidence (finding_id);
CREATE INDEX idx_evidence_retest ON evidence (retest_id);
CREATE INDEX idx_evidence_engagement ON evidence (engagement_id);

CREATE TABLE evidence_annotation (
    evidence_id TEXT PRIMARY KEY REFERENCES evidence (id) ON DELETE CASCADE,
    -- JSON list of shapes: rect, arrow, text, redaction. Editable while unpublished.
    shapes      TEXT NOT NULL DEFAULT '[]',
    -- SHA-256 of the canonical shapes, used to detect a stale rendition.
    shapes_hash TEXT NOT NULL,
    updated_by  TEXT REFERENCES user_account (id) ON DELETE RESTRICT,
    updated_at  TEXT NOT NULL
) STRICT;

-- Client facing derivative, flattened destructively at publication.
-- This is the only evidence file the portal process may read.
CREATE TABLE evidence_rendition (
    id           TEXT PRIMARY KEY,
    evidence_id  TEXT NOT NULL REFERENCES evidence (id) ON DELETE CASCADE,
    -- Publication that produced it, for traceability. NULL for retest evidence.
    revision_id  TEXT REFERENCES finding_revision (id) ON DELETE SET NULL,
    storage_path TEXT NOT NULL,
    size_bytes   INTEGER NOT NULL,
    sha256       TEXT NOT NULL,
    enc_scheme   TEXT NOT NULL DEFAULT 'age' CHECK (enc_scheme IN ('age', 'none')),
    -- Hash of the annotation set flattened into this file.
    shapes_hash  TEXT NOT NULL,
    created_at   TEXT NOT NULL
) STRICT;

CREATE UNIQUE INDEX idx_rendition_evidence ON evidence_rendition (evidence_id);

-- ---------------------------------------------------------------------------
-- Generated reports
-- ---------------------------------------------------------------------------

CREATE TABLE generated_report (
    id            TEXT PRIMARY KEY,
    engagement_id TEXT NOT NULL REFERENCES engagement (id) ON DELETE CASCADE,
    profile_id    TEXT REFERENCES report_profile (id) ON DELETE SET NULL,
    -- Kept denormalised so a deleted profile does not erase what produced the artefact.
    profile_name  TEXT NOT NULL,
    format        TEXT NOT NULL CHECK (format IN ('pdf', 'markdown', 'xlsx', 'kit')),
    locale        TEXT NOT NULL,
    storage_path  TEXT NOT NULL,
    size_bytes    INTEGER NOT NULL,
    sha256        TEXT NOT NULL,
    enc_scheme    TEXT NOT NULL DEFAULT 'age' CHECK (enc_scheme IN ('age', 'none')),
    generated_by  TEXT REFERENCES user_account (id) ON DELETE RESTRICT,
    generated_at  TEXT NOT NULL
) STRICT;

CREATE INDEX idx_report_engagement ON generated_report (engagement_id, generated_at);

-- Delivery manifest: exactly which revisions went into the artefact.
CREATE TABLE generated_report_revision (
    report_id   TEXT NOT NULL REFERENCES generated_report (id) ON DELETE CASCADE,
    revision_id TEXT NOT NULL REFERENCES finding_revision (id) ON DELETE RESTRICT,
    PRIMARY KEY (report_id, revision_id)
) STRICT;

-- ---------------------------------------------------------------------------
-- Audit
-- ---------------------------------------------------------------------------

-- Insert only. No UPDATE and no DELETE from application code.
-- engagement_id, engagement_code and client_id are deliberately plain columns without
-- foreign keys, so that the record of a purge survives the purge itself.
CREATE TABLE audit_event (
    id              TEXT PRIMARY KEY,
    occurred_at     TEXT NOT NULL,
    surface         TEXT NOT NULL CHECK (surface IN ('internal', 'portal', 'cli', 'system')),
    actor_user_id   TEXT,
    actor_kind      TEXT NOT NULL DEFAULT 'system'
                    CHECK (actor_kind IN ('internal', 'client', 'system')),
    actor_label     TEXT NOT NULL DEFAULT '',
    action          TEXT NOT NULL,
    subject_type    TEXT NOT NULL DEFAULT '',
    subject_id      TEXT NOT NULL DEFAULT '',
    engagement_id   TEXT,
    engagement_code TEXT,
    client_id       TEXT,
    result          TEXT NOT NULL DEFAULT 'success'
                    CHECK (result IN ('success', 'failure', 'denied')),
    ip              TEXT NOT NULL DEFAULT '',
    user_agent      TEXT NOT NULL DEFAULT '',
    -- JSON with identifiers and counters only. Never content field values.
    detail          TEXT NOT NULL DEFAULT '{}'
) STRICT;

CREATE INDEX idx_audit_time ON audit_event (occurred_at);
CREATE INDEX idx_audit_engagement ON audit_event (engagement_id, occurred_at);
CREATE INDEX idx_audit_actor ON audit_event (actor_user_id, occurred_at);
