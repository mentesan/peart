-- MIME type of the stored client logo, detected at ingest.
--
-- client.logo_path (migration 0001) names where the file sits on disk, but nothing recorded what
-- it actually is: task 5.12 reuses internal/evidence's ingestion pipeline for the logo, which
-- reencodes every accepted image to PNG or JPEG and refuses to trust the client's declared
-- Content-Type or filename extension for anything (docs/security.md section 5). Serving the file
-- back needs that detected type again, and there is nowhere else to keep it: re-sniffing the file
-- on every download would be redundant work for a value already known once, at upload time.

ALTER TABLE client ADD COLUMN logo_mime TEXT;
