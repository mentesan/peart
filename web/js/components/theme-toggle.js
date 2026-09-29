// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import { toggleTheme } from "../theme.js";

/**
 * PeartThemeToggle flips between the light and dark themes and remembers the choice
 * (web/js/theme.js). It is a button, not a switch, and its label is simply "Theme": there are
 * exactly two, so pressing it always means "give me the other one", and a label that named the
 * current theme would read as a status the button then contradicts the moment it is pressed.
 *
 * Introduced with the login redesign (task REDESIGN-LOGIN), the screen the mockup places the
 * control on. Every other screen already obeys a stored preference, since web/js/base.js applies it
 * on import; they grow their own placement of this control as the redesign trail reaches them.
 */
export class PeartThemeToggle extends BaseElement {
  render() {
    return html`
      <button class="peart-theme-toggle" type="button" @click=${() => toggleTheme()}>
        <span aria-hidden="true">◐</span> ${this.t("theme.label")}
      </button>
    `;
  }
}
customElements.define("peart-theme-toggle", PeartThemeToggle);
