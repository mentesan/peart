// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html, svg } from "lit";
import { BaseElement } from "/js/base.js";
import * as api from "/js/api.js";
import { severityLabels } from "/js/labels.js";
import { seenUntil, setSeenUntil } from "/js/notification-state.js";

/** Mirrors engagement-detail.js's own formatGeneratedAt: navigator.language, not undefined, so the
 * date tracks the same signal i18n.js's own detectLocale reads for the interface text.
 * @param {string} iso @returns {string} */
function formatOccurredAt(iso) {
  try {
    return new Intl.DateTimeFormat(navigator.language, { dateStyle: "medium", timeStyle: "short" }).format(new Date(iso));
  } catch {
    return iso;
  }
}

/**
 * PeartNotifications is the client portal's read-only notification centre (task NOTIFICATIONS-2):
 * a bell in the header of every protected page, with an unread count, opening a panel that lists
 * the client's own notifications -- a critical/high-severity finding published, or a report
 * released. It shows nothing but identifiers and classification, the same boundary GET
 * /notifications itself keeps (internal/portal/read.go's own PortalNotification doc comment): no
 * title, no description, no evidence, ever.
 *
 * It waits for peart-header-identity's own "peart-session-ready" event instead of racing its own
 * GET /auth/session -- the established convention this tree already uses for a sibling component
 * reacting to another's dispatched event (finding-create.js's own "peart-finding-created", for
 * one), not a parent-child relationship: this element and peart-header-identity are siblings in
 * every page's own header markup. It fetches once per page load; the portal is a plain multi-page
 * app that reloads on every navigation, so there is nothing to poll.
 *
 * Read state -- which notifications a reader has already seen -- lives in localStorage
 * (notification-state.js), never on the server: the portal's only write route is
 * DELETE /auth/session (task PORTAL-ALLOWLIST), and this ticket does not add another. The accepted
 * cost is that "seen" does not sync across devices or browsers -- a client reading on their phone
 * still sees the badge lit on their laptop later. That is a conscious 1.0 trade-off, not an
 * oversight.
 */
export class PeartNotifications extends BaseElement {
  static properties = {
    _notifications: { state: true },
    _open: { state: true },
    _seenUntil: { state: true },
  };

  constructor() {
    super();
    /** @type {import("/js/api.js").PortalNotification[]} */
    this._notifications = [];
    this._open = false;
    this._seenUntil = seenUntil();
    this._onSessionReady = () => this._load();
    this._onDocumentClick = (/** @type {MouseEvent} */ event) => {
      if (this._open && !this.contains(/** @type {Node} */ (event.target))) this._close();
    };
  }

  connectedCallback() {
    super.connectedCallback();
    document.addEventListener("peart-session-ready", this._onSessionReady);
    document.addEventListener("click", this._onDocumentClick);
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    document.removeEventListener("peart-session-ready", this._onSessionReady);
    document.removeEventListener("click", this._onDocumentClick);
  }

  async _load() {
    try {
      this._notifications = await api.listNotifications();
    } catch {
      // No badge, no panel content -- the rest of the page (identity, the page's own actual work)
      // is unaffected by a notifications fetch that failed.
      this._notifications = [];
    }
  }

  /** @returns {number} */
  _unreadCount() {
    if (!this._seenUntil) return this._notifications.length;
    return this._notifications.filter((n) => n.occurred_at > this._seenUntil).length;
  }

  _toggle() {
    if (this._open) {
      this._close();
    } else {
      this._open = true;
    }
  }

  /** Closing the panel is what marks everything currently in it as seen -- opening it without ever
   * closing it (a reader who navigates away through the site's own navigation) intentionally leaves
   * the badge as it was. Acting on an item is not that case: see _markSeen. */
  _close() {
    this._open = false;
    this._markSeen();
  }

  /**
   * Records everything currently listed as seen. Called when the panel closes, and when a reader
   * activates an item -- which is the gesture that proves reading better than any other and was the
   * only one that did not record it: the item is an <a> inside this element, so clicking it fails
   * _onDocumentClick's own "outside" test, the browser navigates, and nothing was written. The bell
   * came back showing 1 after someone had opened the notification and read the report
   * (task ACTING-ON-A-NOTIFICATION-COUNTS-AS-READING-IT).
   *
   * Written from a click handler on the list rather than on each link, and before the navigation
   * rather than after: localStorage.setItem is synchronous and a click handler runs before the
   * default action, so this is ordering and not a race. On the list, so it keeps holding if the item
   * ever stops being a link.
   *
   * It marks the newest of what is listed even when an older item was the one activated, which is
   * what a "seen until" model means and not an oversight -- the whole list was on screen. The reason
   * that model has no per-item state is in notification-state.js, and it is architectural: the
   * portal's only write route is DELETE /auth/session, so per-item state would need a new one.
   */
  _markSeen() {
    if (this._notifications.length === 0) return;
    // GET /notifications' own contract is newest first, so the first row is the newest.
    const newest = this._notifications[0].occurred_at;
    setSeenUntil(newest);
    this._seenUntil = newest;
  }

  /** subject_id is a finding for "finding_published", the engagement's own report tab for
   * "report_ready" -- engagement.html carries no query parameter selecting a tab (out of scope
   * here: nothing in this ticket touches engagement-detail.js), so a report notification lands on
   * the engagement page itself, not deep-linked to its Reports tab.
   * @param {import("/js/api.js").PortalNotification} n @returns {string} */
  _href(n) {
    return n.type === "finding_published"
      ? `/finding.html?id=${encodeURIComponent(n.subject_id)}`
      : `/engagement.html?id=${encodeURIComponent(n.engagement_id)}`;
  }

  render() {
    const unread = this._unreadCount();
    const severities = severityLabels();
    return html`
      <div class="peart-notifications">
        <button type="button" class="peart-notifications-bell" aria-label=${this.t("notifications.bellLabel")}
          aria-expanded=${this._open ? "true" : "false"} @click=${this._toggle}>
          ${svg`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"
            stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M18 8a6 6 0 1 0-12 0c0 7-3 9-3 9h18s-3-2-3-9"/>
            <path d="M13.73 21a2 2 0 0 1-3.46 0"/>
          </svg>`}
          ${unread > 0 ? html`<span class="peart-notifications-badge">${unread}</span>` : ""}
        </button>
        ${this._open ? html`
          <div class="peart-notifications-panel" role="region" aria-label=${this.t("notifications.bellLabel")}>
            ${this._notifications.length === 0
              ? html`<p class="peart-notifications-empty">${this.t("notifications.empty")}</p>`
              : html`
                <ul class="peart-notifications-list" @click=${this._markSeen}>
                  ${this._notifications.map((n) => html`
                    <li class="peart-notifications-item">
                      <a href=${this._href(n)}>
                        <span class="peart-notifications-item-type">
                          ${n.type === "finding_published"
                            ? this.t("notifications.typeFindingPublished")
                            : this.t("notifications.typeReportReady")}
                        </span>
                        <span class="peart-notifications-item-meta">
                          ${n.code}
                          ${n.type === "finding_published" && n.display_id ? html`
                            · ${n.display_id}
                            <span class="peart-severity-badge peart-severity-badge--${n.severity}">
                              ${severities[n.severity ?? ""] ?? n.severity}
                            </span>
                          ` : ""}
                        </span>
                        <span class="peart-notifications-item-time">${formatOccurredAt(n.occurred_at)}</span>
                      </a>
                    </li>
                  `)}
                </ul>
              `}
          </div>
        ` : ""}
      </div>
    `;
  }
}
customElements.define("peart-notifications", PeartNotifications);
