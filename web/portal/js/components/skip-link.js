// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "/js/base.js";

/**
 * PeartSkipLink is the portal's own copy of the internal surface's own
 * web/js/components/skip-link.js (task A11Y-SKIPLINK, WCAG 2.4.1) -- kept as an independent file
 * rather than an import: ADR 0007 and task 8.14's own acceptance line ("nada compartilhado além
 * dos tokens CSS") rule out sharing anything here beyond design tokens. See the internal copy for
 * the full reasoning; it applies identically to this surface. It is the first focusable element on
 * every portal page: a keyboard user's very first Tab lands here instead of somewhere inside the
 * repeated header, and activating it moves focus straight into
 * <main id="main-content" tabindex="-1">, skipping that chrome instead of merely scrolling past it.
 */
export class PeartSkipLink extends BaseElement {
  render() {
    return html`<a class="peart-skip-link" href="#main-content">${this.t("a11y.skipToContent")}</a>`;
  }
}
customElements.define("peart-skip-link", PeartSkipLink);
