-- Per-engagement override of the installation's own cover and header images
-- (migrations/0013_installation_settings.sql): nullable everywhere, null meaning "inherit the
-- installation's own default," the same override-or-inherit shape docs/prd.md's own report_locale
-- ("herdado do Engajamento e sobrescrevível") already establishes for a different field. All five
-- columns start null on every existing and future engagement -- nothing here changes what any
-- report renders until a pentester actually uploads one of these images for a specific engagement.
--
-- cover_image_path/cover_image_mime and header_image_path/header_image_mime are each set together
-- and cleared together by the store functions that own them, the same either/or discipline
-- client.logo_path/logo_mime already establish with no paired CHECK of its own (migration 0006):
-- SQLite's ALTER TABLE ADD COLUMN refuses a CHECK that references a column other than the one being
-- added, so this is application discipline, not a schema-enforced invariant, matching the existing
-- precedent exactly rather than inventing a stricter rule for this one pair alone.
--
-- header_image_position is nullable independently of header_image_path: null means "use the
-- installation's own side," distinct from "no header image at all" (a null image path with a
-- non-null position would simply have no effect at render time, the same as a scope_text nobody
-- filled in).

ALTER TABLE engagement ADD COLUMN cover_image_path TEXT;
ALTER TABLE engagement ADD COLUMN cover_image_mime TEXT;
ALTER TABLE engagement ADD COLUMN header_image_path TEXT;
ALTER TABLE engagement ADD COLUMN header_image_mime TEXT;
ALTER TABLE engagement ADD COLUMN header_image_position TEXT CHECK (header_image_position IS NULL OR header_image_position IN ('left', 'right'));
