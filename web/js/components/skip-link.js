// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";

/**
 * PeartSkipLink is the first focusable element on every internal-surface page (task
 * A11Y-SKIPLINK, WCAG 2.4.1): a keyboard user's very first Tab lands here instead of somewhere
 * inside the repeated header and nav, and activating it moves focus straight into
 * <main id="main-content" tabindex="-1">, skipping that chrome instead of merely scrolling past it.
 * Hidden off-screen until focused (web/shell.css's own .peart-skip-link rule) -- present for a
 * sighted keyboard user only once they reach it, invisible to everyone else.
 */
export class PeartSkipLink extends BaseElement {
  render() {
    return html`<a class="peart-skip-link" href="#main-content">${this.t("a11y.skipToContent")}</a>`;
  }
}
customElements.define("peart-skip-link", PeartSkipLink);
