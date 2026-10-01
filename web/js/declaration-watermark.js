// SPDX-License-Identifier: AGPL-3.0-only

/**
 * When this browser last looked at an engagement's client declarations.
 *
 * A timestamp in localStorage, per engagement, and nothing on the server. It is the symmetric of what
 * the portal's own notification centre already does (web/portal/js/notification-state.js): read-only
 * signalling, "seen" kept in the browser, no table and no column.
 *
 * The accepted cost is the same one that file records, and it is written here so nobody later reads it
 * as a defect: a pentester who changes machine, or clears site data, sees the count full again. The
 * declaration itself is never lost -- it is on the finding, where it has always been -- so what is
 * forgotten is only whether this browser had already noticed it.
 *
 * Why a timestamp and not a set of identifiers: a declaration is replaced by a newer one on the same
 * finding, so a per-finding "seen" flag would have to be invalidated by something, and that something
 * is the instant. One comparison, no bookkeeping, and it survives a finding gaining a second
 * declaration.
 */

const PREFIX = "peart.declarations.seen.";

/**
 * Every read and write is wrapped: localStorage throws in a private window, with site data blocked,
 * and during a thumbnail capture. A screen that cannot remember what it saw still has to draw.
 * @param {string} engagementId
 * @returns {string} the stored instant, or "" when there is none or storage is unavailable
 */
export function lastSeenDeclaration(engagementId) {
  if (!engagementId) return "";
  try {
    return window.localStorage.getItem(PREFIX + engagementId) ?? "";
  } catch {
    return "";
  }
}

/**
 * Records that this browser has seen declarations up to and including `instant`.
 *
 * Never moves the mark backwards: the findings list may be opened on a filtered view that happens to
 * exclude the newest declaration, and a mark that went back would make an old declaration look new
 * again on the next visit.
 * @param {string} engagementId
 * @param {string} instant RFC 3339, as the API stamps it
 */
export function markDeclarationsSeen(engagementId, instant) {
  if (!engagementId || !instant) return;
  try {
    const current = lastSeenDeclaration(engagementId);
    if (current && current >= instant) return;
    window.localStorage.setItem(PREFIX + engagementId, instant);
  } catch {
    // Nothing to do and nothing to report: the count simply stays full, which is the honest
    // degradation for a browser that cannot remember.
  }
}

/**
 * How many of these findings carry a declaration newer than what this browser has seen.
 *
 * String comparison on RFC 3339 in UTC, which the API always stamps with a trailing Z: lexicographic
 * order is chronological order for that format, and parsing to Date here would add a failure mode
 * (an unparsable stamp becoming NaN and comparing false) for no gain.
 * @param {{client_declaration_at?: string|null}[]} findings
 * @param {string} seen
 * @returns {number}
 */
export function countDeclarationsSince(findings, seen) {
  let n = 0;
  for (const f of findings ?? []) {
    const at = f.client_declaration_at;
    if (at && at > seen) n += 1;
  }
  return n;
}

/**
 * The newest declaration instant among these findings, or "" when none carries one.
 * @param {{client_declaration_at?: string|null}[]} findings
 * @returns {string}
 */
export function newestDeclaration(findings) {
  let newest = "";
  for (const f of findings ?? []) {
    const at = f.client_declaration_at;
    if (at && at > newest) newest = at;
  }
  return newest;
}
