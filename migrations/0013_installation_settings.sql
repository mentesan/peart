-- The consultancy's own report branding, installation-wide: a cover image and a header image, each
-- optional, plus which side the header image sits on. Distinct from client.logo_path/logo_mime
-- (migrations/0006), which is the pentest CLIENT's own logo, shown once per engagement; this is the
-- one thing every engagement's report shares unless an engagement overrides it (a later migration).
--
-- Exactly one row, ever: id is fixed to the literal 'singleton' and CHECK'd to stay that way, so a
-- caller writing a second row (a bug, not a real second installation) fails the constraint instead
-- of silently splitting configuration across two rows nothing ever picks between. The row is seeded
-- here, by schema, not by application code on first boot: GetInstallationSettings can then be a
-- plain SELECT with no "does the row exist yet" branch anywhere that reads it.
--
-- header_image_position defaults to 'left': WeasyPrint's own @top-left/@top-right page-margin boxes
-- (theme.css) are the only two places a running header image can go, and a paged medium has no
-- meaningful "no preference" third option once a header image exists at all.

CREATE TABLE installation_settings (
    id                    TEXT PRIMARY KEY CHECK (id = 'singleton'),
    cover_image_path      TEXT,
    cover_image_mime      TEXT,
    header_image_path     TEXT,
    header_image_mime     TEXT,
    header_image_position TEXT NOT NULL DEFAULT 'left' CHECK (header_image_position IN ('left', 'right')),
    updated_at            TEXT NOT NULL,

    -- Set together, cleared together -- the same either/or discipline client.logo_path/logo_mime
    -- already establishes (migrations/0006's own doc comment).
    CHECK ((cover_image_path IS NULL) = (cover_image_mime IS NULL)),
    CHECK ((header_image_path IS NULL) = (header_image_mime IS NULL))
) STRICT;

INSERT INTO installation_settings (id, header_image_position, updated_at)
VALUES ('singleton', 'left', '2026-01-01T00:00:00Z');
