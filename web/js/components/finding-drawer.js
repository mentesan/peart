// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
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
 *
 * Task EDITOR-ADJUST-4 moves the action buttons (and, on creation, the asset picker) out of
 * whichever panel is mounted and into this element's own real .peart-drawer-head/.peart-drawer-foot:
 * position: sticky inside the scrolling .peart-drawer-body used to float over content and leave a
 * half-line gap at the very end, never a true fixed bar. Since peart-finding-editor and
 * peart-finding-create are separate elements, not this one's own template, this reaches into
 * whichever is mounted with a plain querySelector -- document order, no shadow DOM to cross, the
 * same way _onClose already reaches peart-evidence-annotator -- and calls a public
 * renderFooterActions() (both) or renderAssetHeader() (creation only) each exposes for exactly this.
 * Lit has no way to know a child's own internal state (saving, dirty, which asset is picked) changed
 * on its own, so both of those elements dispatch a bubbling peart-finding-panel-changed after every
 * one of their own updates; this element listens for it on the dialog and requests its own update,
 * which re-runs the same querySelector calls with fresh state.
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
   * save is attempted on the way out and the drawer comes back open when it fails, with the panel's
   * own error visible, rather than the work vanishing silently.
   *
   * Typed text is work in exactly the same way, and used to be dropped here: only the annotator was
   * asked. Whichever panel is mounted -- the creation form or the editor -- is asked now too.
   *
   * The annotator is asked first, keeping the order that was already here. It is rarely the one with
   * anything to flush by this point: closing the annotate canvas saves the drawing before it closes
   * (evidence-annotator.js's own _closeCanvasSaving), so unsaved shapes seldom survive as far as the
   * drawer closing.
   *
   * One contract for all three, since task HYGIENE-2: every saveIfDirty resolves when there was
   * nothing to save or the save went through, and rejects when it failed, having already put its own
   * message on screen. So one catch covers the annotator, the creation form and the editor alike, and
   * any failure reopens the drawer instead of closing it over the work this exists to keep.
   */
  async _onClose() {
    /** @type {import("./evidence-annotator.js").PeartEvidenceAnnotator | null} */
    const annotator = this.querySelector("peart-evidence-annotator");
    const panel = this._createEl() ?? this._editorEl();
    try {
      await annotator?.saveIfDirty();
      await panel?.saveIfDirty();
    } catch {
      // The failing element has already put its own message on screen; the error itself says nothing
      // more, and the drawer reopening over that message is the whole response to it.
      await this.open();
      return;
    }
    // After the saves above, never before: saveIfDirty is what turns typed text into content the
    // check can see, and evaluating first would judge the draft on a state the server does not have
    // yet. A provably empty draft is deleted here and nothing is asked either way -- see
    // finding-create.js's own discardEmptyDraft.
    await this._createEl()?.discardEmptyDraft();
    this.dispatchEvent(new CustomEvent("peart-finding-drawer-closed", { bubbles: true, composed: true }));
  }

  /** @returns {import("./finding-create.js").PeartFindingCreate | null} */
  _createEl() {
    return /** @type {import("./finding-create.js").PeartFindingCreate | null} */ (
      this.querySelector("peart-finding-create")
    );
  }

  /** @returns {import("./finding-editor.js").PeartFindingEditor | null} */
  _editorEl() {
    return /** @type {import("./finding-editor.js").PeartFindingEditor | null} */ (
      this.querySelector("peart-finding-editor")
    );
  }

  /** Re-renders this element so _renderHeaderExtra/_renderFooterActions pick up whatever changed in
   * the child panel that just told us it updated (see this class's own render() for the listener,
   * and finding-editor.js's/finding-create.js's own updated() for why they fire this at all). A
   * plain method rather than an inline arrow in the template so Lit's own event-binding directive
   * never sees a "changed" handler reference to needlessly re-bind on every render. */
  _onPanelChanged() {
    this.requestUpdate();
  }

  /** The asset picker beside "Novo achado" (task EDITOR-ADJUST-4): peart-finding-create owns the
   * asset state and the select itself (renderAssetHeader), reached the same way _onClose already
   * reaches peart-evidence-annotator -- a document-order sibling, not a shadow-DOM child, so a plain
   * querySelector is enough. Only during creation: an existing finding's own asset is not a choice
   * this drawer offers to change. */
  _renderHeaderExtra() {
    if (!this.creating) return html``;
    return this._createEl()?.renderAssetHeader() ?? html``;
  }

  /** The footer actions, in the drawer's own real .peart-drawer-foot rather than sunk into whichever
   * panel happens to be mounted (task EDITOR-ADJUST-4): both peart-finding-editor and
   * peart-finding-create expose renderFooterActions() for exactly this, reached the same
   * document-order way _renderHeaderExtra reaches the asset picker. Re-rendered whenever either
   * panel's own peart-finding-panel-changed bubbles up to this element (see the dialog's own
   * listener below), since Lit has no way to know a child's internal state changed on its own. */
  _renderFooterActions() {
    const panel = this.creating ? this._createEl() : this._editorEl();
    return panel?.renderFooterActions() ?? html``;
  }

  render() {
    if (!this.findingId && !this.creating) return html``;
    return html`
      <dialog
        class="peart-drawer peart-drawer--wide peart-drawer--finding" aria-labelledby="finding-drawer-title"
        @close=${this._onClose}
        @peart-finding-panel-changed=${this._onPanelChanged}
      >
        <header class="peart-drawer-head">
          <h2 id="finding-drawer-title">
            ${this.creating ? this.t("findingCreate.heading") : this.t("findingEditor.drawerTitle")}
          </h2>
          ${this._renderHeaderExtra()}
          <button
            class="peart-drawer-close" type="button" aria-label=${this.t("common.close")}
            @click=${this.close}
          >&times;</button>
        </header>
        <div class="peart-drawer-body">
          ${this.creating ? this._renderCreate() : this._renderEditor()}
        </div>
        <footer class="peart-drawer-foot">${this._renderFooterActions()}</footer>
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
      <peart-evidence-annotator finding-id=${this.findingId} collapsed></peart-evidence-annotator>
      <peart-finding-publish
        finding-id=${this.findingId}
        publication-state=${this._editorEl()?.finding?.publication_state ?? ""}
      ></peart-finding-publish>
    `;
  }
}
customElements.define("peart-finding-drawer", PeartFindingDrawer);
