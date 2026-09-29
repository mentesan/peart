// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";

/**
 * PeartHeaderTitle translates the current page's own title next to "PEART" in the header. It is
 * the one piece of header text every page shell used to bake in as literal English HTML
 * (`<span class="app-header-title">Findings</span>`), the only header text that never went through
 * `t()` the way `<peart-nav>` and `<peart-header-identity>` already do -- a plain `<span>` in a
 * static page shell (ADR 0014: no data inside the shell) has no component of its own to call
 * `ensureCatalogLoaded()` from, so it stayed hardcoded in English regardless of the session's own
 * locale. This element exists only to give that title a place to call `this.t(key)` from.
 * @element peart-header-title
 * @attr {string} key
 */
export class PeartHeaderTitle extends BaseElement {
  static properties = {
    key: { type: String },
  };

  constructor() {
    super();
    this.key = "";
  }

  render() {
    return html`${this.key ? this.t(this.key) : ""}`;
  }
}
customElements.define("peart-header-title", PeartHeaderTitle);
