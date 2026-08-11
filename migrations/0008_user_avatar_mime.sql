-- MIME type of the stored user account avatar, detected at ingest.
--
-- user_account.avatar_path (migration 0001) names where the file sits on disk, but nothing
-- recorded what it actually is: task 11.6 reuses internal/evidence's ingestion pipeline for the
-- avatar, the same one migration 0006 already gave client.logo_path a logo_mime sibling for,
-- which reencodes every accepted image to PNG or JPEG and refuses to trust the caller's declared
-- Content-Type or filename extension for anything (docs/security.md section 5). Serving the file
-- back needs that detected type again, and there is nowhere else to keep it: re-sniffing the file
-- on every download would be redundant work for a value already known once, at upload time.

ALTER TABLE user_account ADD COLUMN avatar_mime TEXT;
