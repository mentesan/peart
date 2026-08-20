// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";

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
 *
 * components.html (task 8.4's own "banco de provas do design system") is deliberately NOT in this
 * list, even though the page itself still mounts this element: it is a developer/design reference,
 * not a feature a practicing administrator has any reason to visit day to day, and task 10.1's first
 * version of this file listed it here anyway "for parity" -- confusing a real user into thinking its
 * static demo widgets (a hardcoded loading/empty/error trio that happens to say "clientes" in its
 * example copy) were the real Clients feature. It stays reachable directly at /components.html for
 * whoever is actually building a new component, just not advertised here.
 *
 * Task 10.2 adds "Usuários" (web/users.html), shown only for an admin session -- GET /users is
 * AdminOnly() on the server, same as PeartClientList/PeartEngagementPanel's own create forms, this
 * element fetches the session itself to decide. Unlike PeartHeaderIdentity, a failed session fetch
 * here does not redirect anywhere: it just leaves the item out, the same silent degrade a 403 from
 * clicking it directly would already produce, since components.html mounts this element with no
 * session guard of its own (findings.html, finding.html and coverage.html do not either, deliberately
 * left out of task 10.1's own scope -- see that commit).
 *
 * Task 11.3 adds "Metodologias" (web/methodologies.html) unconditionally, not behind _isAdmin: GET
 * /frameworks is Authenticated(), not AdminOnly() -- any role may read the installation's own
 * catalogue, only importing a new one is admin-only, which the page itself gates.
 *
 * Task 11.4 adds "Biblioteca" (web/library.html) the same way: every /library/items route is
 * Authenticated(), not AdminOnly() at all (docs/prd.md section 9's own reasoning -- the pentester
 * who wrote a good finding is who should be able to save it as a template, not only an admin).
 *
 * Task 15.5 turns the link row into a retractable panel: a laptop-width header with five links
 * plus PeartHeaderIdentity's own name-and-sign-out block, side by side with a page's own title,
 * was the "otimizar espaço" complaint a prior round of feedback already raised about this same
 * header, and it only gets tighter as items are added. The toggle button is the only part of this
 * element still in the header's own horizontal flow; the panel itself is position: fixed
 * (shell.css), so it costs no width until opened. PeartHeaderIdentity is deliberately left where
 * it is, outside this panel: it is this codebase's session guard for every protected page (its own
 * doc comment), and folding it into a panel two independent light-DOM custom elements would have
 * to coordinate open/closed state for is a fragility this element does not need to take on to meet
 * the actual complaint, which was about the five navigation links, not the identity block.
 */
export class PeartNav extends BaseElement {
  static properties = {
    _isAdmin: { state: true },
    _open: { state: true },
  };

  constructor() {
    super();
    this._isAdmin = false;
    this._open = false;
    // Plain field, not a reactive property: updated()'s own guard compares against this rather
    // than trusting Lit's changedProperties, which reports _open's own initial value as "changed"
    // on the very first render same as any real toggle -- a distinction this class needs and
    // changedProperties alone cannot make.
    this._wasOpen = false;
    this._onKeydown = (/** @type {KeyboardEvent} */ e) => {
      if (e.key === "Escape" && this._open) this._close();
    };
  }

  async connectedCallback() {
    await super.connectedCallback();
    document.addEventListener("keydown", this._onKeydown);
    try {
      const session = await api.getSession();
      this._isAdmin = session.role === "admin";
    } catch {
      // No session, or this page has no session guard of its own (components.html): leave the
      // admin-only item out, the same degrade a direct 403 would already produce.
    }
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    document.removeEventListener("keydown", this._onKeydown);
  }

  _toggle() {
    this._open = !this._open;
  }

  _close() {
    this._open = false;
  }

  /**
   * Moves focus with the panel's own open/closed state: onto its first link the instant it opens,
   * back onto the toggle button the instant it closes -- the same reasoning login-form.js's own
   * updated() already gives for the TOTP step, so a keyboard-only caller is never left with focus
   * sitting on (or inside) an element that just became invisible or inert.
   */
  updated() {
    if (this._open === this._wasOpen) return;
    this._wasOpen = this._open;
    if (this._open) {
      /** @type {HTMLAnchorElement | null} */ (this.querySelector("#app-nav-panel a"))?.focus();
    } else {
      /** @type {HTMLButtonElement | null} */ (this.querySelector(".app-nav-toggle"))?.focus();
    }
  }

  render() {
    const path = window.location.pathname;
    const items = [
      { href: "/", label: this.t("nav.panel") },
      { href: "/clients.html", label: this.t("nav.clients") },
      ...(this._isAdmin ? [{ href: "/users.html", label: this.t("nav.users") }] : []),
      { href: "/methodologies.html", label: this.t("nav.methodologies") },
      { href: "/library.html", label: this.t("nav.library") },
      ...(this._isAdmin ? [{ href: "/settings.html", label: this.t("nav.settings") }] : []),
    ];
    return html`
      <button
        type="button" class="app-nav-toggle"
        aria-expanded=${this._open} aria-controls="app-nav-panel" aria-label=${this.t("nav.toggleLabel")}
        @click=${this._toggle}
      >
        ${this._open ? "✕" : "☰"}
      </button>
      ${this._open ? html`<div class="app-nav-backdrop" @click=${this._close}></div>` : ""}
      <nav
        id="app-nav-panel" class="app-nav ${this._open ? "app-nav--open" : ""}"
        aria-hidden=${!this._open} ?inert=${!this._open}
      >
        ${items.map(
          (item) => html`
            <a href=${item.href} aria-current=${path === item.href ? "page" : "false"} @click=${this._close}>
              ${item.label}
            </a>
          `,
        )}
      </nav>
    `;
  }
}
customElements.define("peart-nav", PeartNav);
