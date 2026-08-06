-- Single use, short lived tokens for account enrolment and second factor reset.
--
-- Task 4.6 needed a way to represent "an administrator issued a link, not yet redeemed" as real
-- state. Neither session, recovery_code nor api_token fits: each already covers a different,
-- already-used purpose. This follows the same shape those tables already establish -- token stored
-- only as a hash, an explicit expiry, and used_at set once redeemed -- rather than a signed,
-- stateless token, which would be the only credential in this schema an administrator could not
-- individually revoke before its natural expiry.
--
-- One row per issued token, not one slot per user: resetting a second factor issues a new token
-- without deleting the old one, so the old, now-superseded token simply expires or is looked up and
-- found already irrelevant (its account is no longer pending in the state that token was issued
-- for). The audit trail this way also keeps every link ever issued, not just the latest.

CREATE TABLE account_enrollment_token (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES user_account (id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    used_at    TEXT,
    created_at TEXT NOT NULL
) STRICT;

CREATE UNIQUE INDEX idx_enrollment_token_hash ON account_enrollment_token (token_hash);
CREATE INDEX idx_enrollment_token_user ON account_enrollment_token (user_id);
