-- The three report profiles docs/prd.md section 10 promises ship with every installation:
-- executivo, técnico completo, reteste. Before this migration, report_profile had no writer
-- anywhere in the codebase at all -- not a route, not `peart seed`, not a migration -- so
-- POST /engagements/{id}/reports could never resolve a profile_id against a real row and no
-- installation could generate a single report. Task 9.12.
--
-- Fixed, readable ids instead of a ULID: these three rows are install-time constants seeded once
-- by schema, not runtime data domain.IDGenerator is responsible for.
--
-- Only enabled rows are inserted into report_profile_section and report_profile_field: a section
-- or field absent from either table reads as disabled, the same negação por padrão
-- internal/report/model.go's activeSections and internal/domain.FieldVisibility already apply to
-- a row that simply never existed.

INSERT INTO report_profile (
    id, slug, name, is_builtin, chain_mode, coverage_detail, locale,
    watermark_text, confidentiality_label, created_at, updated_at
) VALUES
    ('builtin-executivo', 'executivo', 'Executivo', 1, 'none', 'none', NULL, '', '',
     '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'),
    ('builtin-tecnico-completo', 'tecnico-completo', 'Técnico completo', 1, 'full', 'item', NULL, '', '',
     '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'),
    ('builtin-reteste', 'reteste', 'Reteste', 1, 'none', 'none', NULL, '', '',
     '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z');

-- Executivo: status-level signal only, no deep technical narrative.
INSERT INTO report_profile_section (profile_id, section_key, enabled, position) VALUES
    ('builtin-executivo', 'strategic_recommendations', 1, 10);
INSERT INTO report_profile_field (profile_id, field_key, enabled) VALUES
    ('builtin-executivo', 'disposition', 1),
    ('builtin-executivo', 'severity_adjusted', 1);

-- Técnico completo: every optional section, every gated field.
INSERT INTO report_profile_section (profile_id, section_key, enabled, position) VALUES
    ('builtin-tecnico-completo', 'attack_chains', 1, 10),
    ('builtin-tecnico-completo', 'strategic_recommendations', 1, 20),
    ('builtin-tecnico-completo', 'remediation_matrix', 1, 30),
    ('builtin-tecnico-completo', 'coverage_annex', 1, 40),
    ('builtin-tecnico-completo', 'technical_attachments', 1, 50),
    ('builtin-tecnico-completo', 'glossary', 1, 60),
    ('builtin-tecnico-completo', 'residual_risks', 1, 70);
INSERT INTO report_profile_field (profile_id, field_key, enabled) VALUES
    ('builtin-tecnico-completo', 'severity_adjusted', 1),
    ('builtin-tecnico-completo', 'severity_adjust_reason', 1),
    ('builtin-tecnico-completo', 'cvss_vector', 1),
    ('builtin-tecnico-completo', 'cvss_score', 1),
    ('builtin-tecnico-completo', 'defense_note', 1),
    ('builtin-tecnico-completo', 'deepening_impact', 1),
    ('builtin-tecnico-completo', 'chain_note', 1),
    ('builtin-tecnico-completo', 'remediation_due_on', 1),
    ('builtin-tecnico-completo', 'mappings', 1),
    ('builtin-tecnico-completo', 'disposition', 1),
    ('builtin-tecnico-completo', 'disposition_reason', 1);

-- Reteste: verification status and remediation deadlines, nothing else.
INSERT INTO report_profile_section (profile_id, section_key, enabled, position) VALUES
    ('builtin-reteste', 'remediation_matrix', 1, 10);
INSERT INTO report_profile_field (profile_id, field_key, enabled) VALUES
    ('builtin-reteste', 'disposition', 1),
    ('builtin-reteste', 'disposition_reason', 1),
    ('builtin-reteste', 'severity_adjusted', 1),
    ('builtin-reteste', 'severity_adjust_reason', 1),
    ('builtin-reteste', 'remediation_due_on', 1);
