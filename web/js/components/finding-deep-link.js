// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import "./finding-drawer.js";
import "./list-state.js";

/**
 * PeartFindingDeepLink is what /finding.html?id=... is now: the address of one finding, opening the
 * same drawer the findings list opens (task FINAL-3b).
 *
 * The page used to mount the editor, the publish dialog and the annotator itself, which made it a
 * second frame around the editor and a second place for that frame to drift from the list's own. It
 * mounts peart-finding-drawer instead, so both entrances show the identical thing -- that component
 * is the single description of what working on a finding looks like.
 *
 * A redirect into the list (findings.html?engagement=...&finding=...) was the other way to collapse
 * the two, and it was not taken: this page is reached with a finding id and nothing else, so the
 * redirect would have to fetch the finding first to learn its engagement, turning every deep link --
 * including the fifty-odd in this repository's own browser tests -- into a fetch plus a JavaScript
 * navigation, which is the exact shape that has produced "inspected target navigated" flakiness here
 * twice already. One shared component, two thin entrances, no navigation in the middle.
 *
 * Behind the drawer the page shows the finding's own heading rather than an empty page, so closing
 * the drawer leaves something coherent instead of a blank screen -- and the back button still goes
 * back where the reader came from.
 */
export class PeartFindingDeepLink extends BaseElement {
  static properties = {
    _findingId: { state: true },
    _finding: { state: true },
    _status: { state: true },
    _errorKey: { state: true },
  };

  constructor() {
    super();
    this._findingId = new URLSearchParams(window.location.search).get("id") ?? "";
    /** @type {import("../api.js").Finding | null} */
    this._finding = null;
    this._status = "loading";
    this._errorKey = "findingEditor.loadError";
  }

  async connectedCallback() {
    await super.connectedCallback();
    if (!this._findingId) {
      // An address with no id is a different failure from an address whose finding cannot be read,
      // and saying so is the difference between "you followed a broken link" and "try again".
      this._errorKey = "findingEditor.noneSelected";
      this._status = "error";
      return;
    }
    try {
      this._finding = await api.getFinding(this._findingId);
      this._status = "ready";
    } catch {
      this._status = "error";
    }
  }

  /** Reopens the drawer after it is closed, since on this page the drawer is the page's own content:
   * there is no list behind it to return to. */
  async _reopen() {
    /** @type {import("./finding-drawer.js").PeartFindingDrawer | null} */
    const drawer = this.querySelector("peart-finding-drawer");
    await drawer?.open();
  }

  render() {
    if (this._status === "loading") {
      return html`<peart-list-state state="loading" message=${this.t("findingEditor.loading")}></peart-list-state>`;
    }
    if (this._status === "error" || !this._finding) {
      return html`<peart-list-state state="error" message=${this.t(this._errorKey)}></peart-list-state>`;
    }
    const f = this._finding;
    return html`
      <div class="peart-page-head">
        <div>
          <h2>${f.display_id} — ${f.title}</h2>
          <p class="peart-page-head-sub">
            <a href="/findings.html?engagement=${encodeURIComponent(f.engagement_id)}">
              ${this.t("findingEditor.backToFindings")}
            </a>
          </p>
        </div>
        <button class="peart-button peart-button--primary" type="button" @click=${this._reopen}>
          ${this.t("common.edit")}
        </button>
      </div>
      <peart-finding-drawer finding-id=${this._findingId} open-on-load></peart-finding-drawer>
    `;
  }
}
customElements.define("peart-finding-deep-link", PeartFindingDeepLink);
