// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only

/**
 * The notification centre's own browser-remembered read state (task NOTIFICATIONS-2): a single
 * "seen until" timestamp, the newest notification's own occurred_at already shown to this browser,
 * per portal origin. Read state lives here, in the client, on purpose -- the portal's only write
 * route is DELETE /auth/session (task PORTAL-ALLOWLIST's own fail-closed field allowlist and
 * write-scope guard), and this ticket does not add another, so cross-device sync is a deliberately
 * accepted 1.0 gap, not an oversight.
 *
 * Its own module for the same reason web/js/nav-state.js is one: a shared module is what keeps the
 * bell indicator (and any future reader of this state) from each holding a divergent copy. Every
 * access is guarded -- localStorage throws outright, not returns null, in a browser configured to
 * block site data, and a notification badge is not worth a broken page.
 */

const SEEN_UNTIL_KEY = "peart.portal.notifications.seenUntil";

/** occurred_at is formatted with internal/store's own formatTime (time.RFC3339 on a UTC time),
 * fixed-width with a "Z" offset, so plain string comparison already orders correctly -- no Date
 * parsing needed here.
 * @returns {string} the occurred_at of the newest notification already shown to this browser, or
 * "" if none has been seen yet, meaning every notification currently counts as unread. */
export function seenUntil() {
  try {
    return localStorage.getItem(SEEN_UNTIL_KEY) ?? "";
  } catch {
    return "";
  }
}

/** @param {string} occurredAt the newest notification's own occurred_at, recorded once the reader
 * has seen the list that included it. */
export function setSeenUntil(occurredAt) {
  try {
    localStorage.setItem(SEEN_UNTIL_KEY, occurredAt);
  } catch {
    // The badge just does not clear for this page load; nothing else about the page breaks.
  }
}
