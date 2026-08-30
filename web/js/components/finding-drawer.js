// @ts-check
import { html } from "lit";
import { BaseElement } from "../base.js";
import "./finding-create.js";
import "./finding-editor.js";
import "./finding-publish.js";
import "./evidence-annotator.js";

/**
 * PeartFindingDrawer is where a finding is worked on: the editor, its evidence and its publish
 * dialog, inside the side drawer the redesign trail established (task FINAL-3b).
 *
 * It exists so there is one answer to "what does working on a finding look like". The editor used to
 * be embedded twice -- as a sub-row inside the findings table, and standing alone on finding.html --
 * which is two frames around the same element and two places for that frame to drift. This component
 * is the frame; both callers mount it and neither describes it.
 *
 * It also holds creation. A finding being written for the first time is the same activity as a
 * finding being edited, and it used to happen on a different surface with a different shape -- a
 * form standing permanently below the table, with its own asset bootstrap and library picker. That
 * scaffolding is what peart-finding-create is for and it is kept whole; only its frame changed.
 *
 * The editor itself is unchanged. It manages its own lock, dirty tracking, saving, composition tabs
 * and dialogs exactly as it did; this only decides where it renders and when it is visible.
 *
 * The dialogs the editor opens from inside here -- the CVSS picker, the library item dialog -- are
 * <dialog>s of their own, opened with showModal() while this one is already modal. The browser
 * stacks them in the top layer: focus is trapped in the newest, Escape closes the newest, and this
 * drawer is only reached again once they are gone.
 */
export class PeartFindingDrawer extends BaseElement {
  static properties = {
    findingId: { type: String, attribute: "finding-id" },
    engagementId: { type: String, attribute: "engagement-id" },
    creating: { type: Boolean },
    techniqueId: { type: String, attribute: "technique-id" },
    methodologyStepId: { type: String, attribute: "methodology-step-id" },
    assetId: { type: String, attribute: "asset-id" },
    autoEdit: { type: Boolean, attribute: "auto-edit" },
    openOnLoad: { type: Boolean, attribute: "open-on-load" },
    highlightFields: { type: String, attribute: "highlight-fields" },
  };

  constructor() {
    super();
    this.findingId = "";
    this.engagementId = "";
    this.creating = false;
    // Passed straight through to peart-finding-create when the cockpit opens this on a technique
    // (task FINAL-4); empty everywhere else, which is the plain creation this already did.
    this.techniqueId = "";
    this.methodologyStepId = "";
    this.assetId = "";
    this.autoEdit = false;
    this.openOnLoad = false;
    this.highlightFields = "";
  }

  async firstUpdated() {
    if (this.openOnLoad && (this.findingId || this.creating)) await this.open();
  }

  /** @returns {HTMLDialogElement | null} */
  _dialog() {
    return /** @type {HTMLDialogElement | null} */ (this.querySelector("dialog.peart-drawer"));
  }

  /** Opens the drawer on this.findingId. Idempotent: showModal() on an open dialog throws. */
  async open() {
    await this.updateComplete;
    const dialog = this._dialog();
    if (dialog && !dialog.open) dialog.showModal();
  }

  close() {
    this._dialog()?.close();
  }

  /**
   * An annotation drawn but not saved is work, and closing must not throw it away -- the same
   * concern the sub-row this replaced handled by refusing to close. Escape cannot be refused, so the
   * save is attempted on the way out and the drawer comes back open when it fails, with the
   * annotator's own error visible, rather than the shapes vanishing silently.
   */
  async _onClose() {
    /** @type {import("./evidence-annotator.js").PeartEvidenceAnnotator | null} */
    const annotator = this.querySelector("peart-evidence-annotator");
    try {
      await annotator?.saveIfDirty();
    } catch {
      await this.open();
      return;
    }
    this.dispatchEvent(new CustomEvent("peart-finding-drawer-closed", { bubbles: true, composed: true }));
  }

  render() {
    if (!this.findingId && !this.creating) return html``;
    return html`
      <dialog class="peart-drawer peart-drawer--wide peart-drawer--finding" aria-labelledby="finding-drawer-title"
        @close=${this._onClose}>
        <header class="peart-drawer-head">
          <h2 id="finding-drawer-title">
            ${this.creating ? this.t("findingCreate.heading") : this.t("findingEditor.drawerTitle")}
          </h2>
          <button
            class="peart-drawer-close" type="button" aria-label=${this.t("common.close")}
            @click=${this.close}
          >&times;</button>
        </header>
        <div class="peart-drawer-body">
          ${this.creating ? this._renderCreate() : this._renderEditor()}
        </div>
      </dialog>
    `;
  }

  /** The creation scaffolding, unchanged: peart-finding-create carries the asset bootstrap, the
   * library item picker, the origin test case picker and the paste zone, and reads ?asset= and
   * ?test_case= from the URL itself, so the coverage screen's own "create a finding from this test
   * case" link still lands with both already chosen. Task FINAL-4 adds the from-technique seed the
   * cockpit passes through here: the technique, the step it runs in and the asset already selected
   * there, as attributes rather than a URL, so opening this still never navigates. */
  _renderCreate() {
    return html`
      <peart-finding-create
        engagement-id=${this.engagementId}
        technique-id=${this.techniqueId}
        methodology-step-id=${this.methodologyStepId}
        asset-id=${this.assetId}
      ></peart-finding-create>
    `;
  }

  _renderEditor() {
    return html`
      <peart-finding-editor
        finding-id=${this.findingId}
        ?auto-edit=${this.autoEdit}
        highlight-fields=${this.highlightFields}
      ></peart-finding-editor>
      <h3>${this.t("common.evidence")}</h3>
      <peart-evidence-annotator finding-id=${this.findingId}></peart-evidence-annotator>
      <peart-finding-publish finding-id=${this.findingId}></peart-finding-publish>
    `;
  }
}
customElements.define("peart-finding-drawer", PeartFindingDrawer);
