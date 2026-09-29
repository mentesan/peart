// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";

/**
 * PeartLoginBrand is web/login.html's own left column: the product's voice, next to the form.
 *
 * A component rather than static markup in the page, for one reason: its heading and paragraph are
 * translated, and this codebase translates in JavaScript (web/js/i18n.js's own t(), reached here
 * through BaseElement, which guarantees the catalogue is loaded before any component first
 * renders). Static HTML would have had to pick a language at build time, and there is no build
 * (ADR 0014).
 *
 * The terminal below the paragraph is an ornament: it shows what running PEART looks like, it says
 * nothing a reader needs, and it is aria-hidden so a screen reader is not made to spell out a fake
 * command line. The heading and paragraph are not ornaments and are not hidden -- they are the only
 * place this page says what the product is.
 */
export class PeartLoginBrand extends BaseElement {
  render() {
    return html`
      <div class="peart-login-logo">
        <span class="peart-login-mark" aria-hidden="true"><span>&gt;<b>_</b></span></span>
        <span class="peart-login-wordmark">PE<b>A</b>RT</span>
      </div>
      <div class="peart-login-brand-mid">
        <h2>${this.t("login.brandHeading")}</h2>
        <p>${this.t("login.brandLead")}</p>
        <div class="peart-login-terminal" aria-hidden="true">
          <div class="peart-login-terminal-bar"><i></i><i></i><i></i></div>
          <div class="peart-login-terminal-body">
            <div>
              <span class="peart-login-terminal-prompt">&gt;</span> peart serve
              <span class="peart-login-terminal-arg">--config peart.yaml</span>
            </div>
            <div class="peart-login-terminal-note">listening on :8443 · TLS · CSP strict</div>
            <div><span class="peart-login-terminal-prompt">&gt;</span> <span class="peart-login-cursor"></span></div>
          </div>
        </div>
      </div>
      <div class="peart-login-brand-foot">${this.t("login.brandFooter")}</div>
    `;
  }
}
customElements.define("peart-login-brand", PeartLoginBrand);
