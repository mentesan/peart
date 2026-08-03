-- Generation state for reports.
--
-- The contract promises status pending, ready and failed, and an error field, while the table
-- required storage_path, size_bytes and sha256 to be NOT NULL. Inserting a pending row was
-- structurally impossible: the file does not exist yet, so there is no path and no hash. The two
-- documents were validated independently, each against its own source of truth, which is why the
-- divergence survived several reviews. See the note in CLAUDE.md.
--
-- Relaxing the three columns alone would trade one problem for a worse one: a row claiming to be
-- ready with a null hash, which is exactly the kind of state that lies. The conditional CHECKs
-- below restore the guarantee where it belongs.
--
-- A separate report_job table was considered, so that generated_report would only ever hold real
-- artefacts with every column NOT NULL. Rejected for the v1: it costs a table and a join on the
-- delivery manifest, and changes the shape of a contract that is otherwise correct, in exchange for
-- a guarantee the CHECKs already provide.
--
-- SQLite cannot drop NOT NULL with ALTER COLUMN, so this rebuilds the table following the
-- documented twelve step procedure. Foreign keys are disabled for the duration because
-- generated_report_revision references this table.

PRAGMA foreign_keys = OFF;

CREATE TABLE generated_report_new (
    id            TEXT PRIMARY KEY,
    engagement_id TEXT NOT NULL REFERENCES engagement (id) ON DELETE CASCADE,
    profile_id    TEXT REFERENCES report_profile (id) ON DELETE SET NULL,
    -- Kept denormalised so a deleted profile does not erase what produced the artefact.
    profile_name  TEXT NOT NULL,
    format        TEXT NOT NULL CHECK (format IN ('pdf', 'markdown', 'xlsx', 'kit')),
    locale        TEXT NOT NULL,

    -- Generation is asynchronous. A row exists from the moment the job is accepted.
    status        TEXT NOT NULL DEFAULT 'pending'
                  CHECK (status IN ('pending', 'ready', 'failed')),
    error         TEXT NOT NULL DEFAULT '',

    -- Null until the artefact exists on disk.
    storage_path  TEXT,
    size_bytes    INTEGER,
    sha256        TEXT,
    enc_scheme    TEXT NOT NULL DEFAULT 'age' CHECK (enc_scheme IN ('age', 'none')),

    generated_by  TEXT REFERENCES user_account (id) ON DELETE RESTRICT,
    generated_at  TEXT NOT NULL,

    released_at   TEXT,
    released_by   TEXT REFERENCES user_account (id) ON DELETE RESTRICT,

    -- A ready artefact always has a file, a size and a hash. Without this, relaxing the columns
    -- above would let the table hold a report that claims to be deliverable and is not.
    CHECK (status <> 'ready'
           OR (storage_path IS NOT NULL AND size_bytes IS NOT NULL AND sha256 IS NOT NULL)),
    -- A failure always says why. An empty error on a failed row is a support call with no answer.
    CHECK (status <> 'failed' OR error <> ''),
    -- Releasing something that is not ready is refused by the database, not only by the handler
    -- that returns 409.
    CHECK (released_at IS NULL OR status = 'ready'),
    -- Release is one event: either both columns are set or neither is.
    CHECK ((released_at IS NULL) = (released_by IS NULL))
) STRICT;

INSERT INTO generated_report_new (
    id, engagement_id, profile_id, profile_name, format, locale,
    status, error, storage_path, size_bytes, sha256, enc_scheme,
    generated_by, generated_at, released_at, released_by
)
SELECT
    id, engagement_id, profile_id, profile_name, format, locale,
    'ready', '', storage_path, size_bytes, sha256, enc_scheme,
    generated_by, generated_at, released_at, released_by
FROM generated_report;

DROP TABLE generated_report;

ALTER TABLE generated_report_new RENAME TO generated_report;

CREATE INDEX idx_report_engagement ON generated_report (engagement_id, generated_at);

-- The portal reads through this index and never sees an unreleased row.
CREATE INDEX idx_report_released ON generated_report (engagement_id, released_at)
    WHERE released_at IS NOT NULL;

PRAGMA foreign_keys = ON;
