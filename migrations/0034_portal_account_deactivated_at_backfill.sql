-- When a client's access was withdrawn, recovered from the record of the act.
--
-- Migration 0033 added user_account.deactivated_at and the internal surface started writing it the
-- same day. The client side of the same table did not: SetPortalAccountActive wrote is_active = 0
-- and nothing else, so every portal account already revoked on this installation is byte for byte
-- like one that was invited and never redeemed. The screen that has to tell those two apart cannot,
-- and giving it the column without filling it would have it call every past revocation an
-- unredeemed invite.
--
-- 0033 refused to derive the predicate, and that refusal still holds: neither a live enrolment
-- token nor totp_enabled says what happened, because both are state, and state does not record an
-- act. What is used here is not state. Every revocation of a client account writes an audit event
-- with action 'account.portal_deactivated', subject_type 'user_account' and subject_id set to the
-- account, in the same transaction as the is_active write. Reading that back is recovering what was
-- written down, not inferring it from circumstance.
--
-- The most recent such event wins, because an account can be revoked, restored and revoked again,
-- and the column describes the withdrawal still in force. max() over occurred_at is chronological
-- and not merely alphabetical: every writer stores it as time.Now().UTC() through formatTime, so
-- the text is fixed-width RFC3339 ending in Z, where lexicographic order is time order.
--
-- The source is incomplete by design, and that is accepted rather than worked around. The audit
-- trail has a retention policy, so a revocation older than the window left nothing to read and the
-- account keeps NULL, which is precisely the value 0033 defines as "no withdrawal is on record".
-- Such an account reads on screen as an unredeemed invite until someone revokes it again. This is
-- not a defect to be fixed by guessing a date: an invented instant in an audit-adjacent column is
-- worse than an absent one.
--
-- Three clauses carry the restraint, and each excludes a population this migration has no business
-- touching. kind = 'client' leaves the internal accounts to 0033 and to DeactivateAccount, which
-- already govern them. is_active = 0 leaves alone an account that was revoked and then restored:
-- its events are real, and writing their instant onto a row whose access is currently granted would
-- state the opposite of the truth. deactivated_at IS NULL keeps this from overwriting a value
-- written by the revocation path itself, which is the only authority on rows it has touched.

UPDATE user_account
SET deactivated_at = (
        SELECT max(occurred_at)
        FROM audit_event
        WHERE action = 'account.portal_deactivated'
          AND subject_type = 'user_account'
          AND subject_id = user_account.id
    )
WHERE kind = 'client'
  AND is_active = 0
  AND deactivated_at IS NULL
  AND EXISTS (
        SELECT 1
        FROM audit_event
        WHERE action = 'account.portal_deactivated'
          AND subject_type = 'user_account'
          AND subject_id = user_account.id
    );
