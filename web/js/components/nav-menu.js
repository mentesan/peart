// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";

/**
 * PeartNav is task 10.1's own shared navigation, replacing the single hardcoded "Painel" link every
 * authenticated page under web/ carried since task 8.1: findings.html, finding.html and
 * coverage.html each had their own copy of `<nav class="app-nav"><a href="/">Painel</a></nav>`
 * baked into the static shell, and components.html and index.html had none at all. This element
 * renders the same `<nav class="app-nav">` markup every one of those pages already loads
 * shell.css's own rules for, so mounting it is a drop-in replacement wherever the old hardcoded
 * markup was, and a plain addition wherever nothing was there before.
 *
 * The items list is fixed and small on purpose: docs/ux-flows.md section 2's own per-engagement
 * pages (findings.html?engagement=, coverage.html?engagement=, finding.html) need an id this
 * element has no way to supply (ADR 0014, no client-side router), so they stay reachable only from
 * PeartEngagementPanel's own per-row links, never from here. Only pages every authenticated caller
 * can reach with no further context belong in this list.
 */
export class PeartNav extends BaseElement {
  render() {
    const path = window.location.pathname;
    const items = [
      { href: "/", label: this.t("nav.panel") },
      { href: "/clients.html", label: this.t("nav.clients") },
      { href: "/components.html", label: this.t("nav.components") },
    ];
    return html`
      <nav class="app-nav">
        ${items.map(
          (item) => html`
            <a href=${item.href} aria-current=${path === item.href ? "page" : "false"}>${item.label}</a>
          `,
        )}
      </nav>
    `;
  }
}
customElements.define("peart-nav", PeartNav);
