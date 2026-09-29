// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import "./list-state.js";

/**
 * PeartMethodologyList is task METHODOLOGIES-SCREEN's own "biblioteca de achados" equivalent for
 * store.Methodology, the execution plane's own ordered plan the cockpit adopts (GET/DELETE
 * /methodologies, GET /methodologies/{ref} -- all existed, tested, since METHODOLOGY-DELETE, with
 * nothing anywhere in the interface calling any of them except cockpit.js's own bind picker,
 * listMethodologies alone). Every route here is Authenticated(), not AdminOnly() -- the same
 * "nothing here is a role-gated action" shape library-list.js already has, since the only mutation
 * this screen offers, delete, is itself scoped by origin, not by role.
 *
 * v1 is deliberately list + read-only detail + delete, not the full CRUD a catalogue screen might
 * suggest: store.CreateMethodology, CloneMethodology and UpdateMethodology all exist, but none has
 * an HTTP route (the same gap DeleteMethodology closed for delete alone, METHODOLOGY-DELETE's own
 * ticket). Deriving or editing a methodology from here would need that route first; inventing a
 * button that calls nothing, or a client-side mutation this store method was never meant to expose
 * without the server's own authorization and validation in front of it, is exactly what CLAUDE.md's
 * own protocol refuses. No "new" button in the toolbar either, for the identical reason: there is
 * no POST /methodologies to call.
 *
 * The list shows every methodology's own origin (system: the embedded baseline, reimport would
 * only recreate it; user: authored or derived locally) as a badge, and "Excluir" only on a
 * user-origin row -- store.DeleteMethodology's own guard (ErrMethodologyNotDeletable) refuses a
 * system-origin methodology with a 409 the button never even attempts to trigger, mirroring the
 * refusal at the point a caller could otherwise reach it, not just relying on the server to catch
 * a mistake this element could avoid rendering in the first place.
 *
 * The detail drawer resolves GET /methodologies/{ref} on open (never eagerly, never cached across
 * rows) and renders the step sequence in position order, each step's own technique links also in
 * position order -- the same execution order cockpit.js's own navigator renders, minus any
 * execution-progress data, which belongs to one engagement's run through the plan, not to the
 * catalogue entry itself. Read-only: no form, no submit, a single Close action either the header
 * "x" or the footer button reaches.
 *
 * A step's own technique link carries only technique_id and external_id (task METHODOLOGIES-SCREEN-2):
 * a methodology's content is locale-agnostic, and a technique's title is not, so the title is
 * resolved client-side, in the interface's own locale, the same join cockpit.js's own
 * _techniqueTitleById and finding-techniques.js's own _loadLinkPairs already do against the same
 * GET /techniques catalogue -- loaded once in _load(), alongside the methodology list itself, not
 * once per drawer open. A technique the catalogue no longer carries (never expected, never fatal)
 * falls back to its own external_id alone.
 *
 * The table's own step and technique counts (StepCount/TechniqueCount) come pre-counted from
 * GET /methodologies -- one query on the server, store.ListMethodologies' own correlated
 * subselects -- never a per-row detail fetch just to size a table cell.
 */
export class PeartMethodologyList extends BaseElement {
  static properties = {
    _status: { state: true },
    _items: { state: true },
    _detailStatus: { state: true },
    _detail: { state: true },
    _techniqueTitleById: { state: true },
  };

  constructor() {
    super();
    this._status = "loading";
    /** @type {Array<import("../api.js").Methodology>} */
    this._items = [];
    this._detailStatus = "idle";
    /** @type {import("../api.js").MethodologyDetail | null} */
    this._detail = null;
    // Reactive, unlike cockpit.js's own _techniqueTitleById, because here the two writes are in the
    // opposite order (task TITLES-AND-OPTIONS-RENDER-WHEN-THEY-ARRIVE). There, the map is built in
    // the same synchronous block as the _status write that follows it, so the render that write
    // triggers already sees it. Here it is built after an await of its own, in a later task, with no
    // reactive write after it: a catalogue arriving second left the drawer showing external ids and
    // nothing ever redrew it, so the titles appeared only if the drawer was closed and opened again.
    /** @type {Map<string, string>} */
    this._techniqueTitleById = new Map();
  }

  async connectedCallback() {
    await super.connectedCallback();
    this._load();
  }

  async _load() {
    this._status = "loading";
    // Fired together, genuinely in parallel, the same shape cockpit.js's own _load uses for its
    // methodology and technique fetches: the technique catalogue's own failure is swallowed right
    // here rather than turning the whole screen into an error state over it, since the table and
    // drawer are both fully usable without it -- every technique just falls back to its own
    // external_id wherever a title would have shown (_renderSteps' own ?? below).
    const techniquesPromise = api.listTechniques(document.documentElement.lang).catch(() => []);
    try {
      this._items = await api.listMethodologies();
      this._status = this._items.length === 0 ? "empty" : "ready";
    } catch {
      this._status = "error";
    }
    const techniques = await techniquesPromise;
    // A new Map every time, so Lit's own identity check sees a change and renders: whatever is on
    // screen when the catalogue lands -- the table, a drawer already open on a methodology -- picks
    // the titles up where it stands.
    this._techniqueTitleById = new Map(techniques.map((technique) => [technique.id, technique.title]));
  }

  /** @returns {HTMLDialogElement | null} */
  _drawer() {
    return /** @type {HTMLDialogElement | null} */ (this.querySelector("dialog.peart-drawer"));
  }

  /** Opens the detail drawer for m, resolving its full step/technique detail fresh every time --
   * never cached across rows, so a stale open never shows the wrong methodology's own steps for a
   * beat before the real fetch lands.
   * @param {import("../api.js").Methodology} m */
  async _openDetail(m) {
    this._detailStatus = "loading";
    this._detail = null;
    this._drawer()?.showModal();
    try {
      this._detail = await api.getMethodology(m.id);
      this._detailStatus = "ready";
    } catch {
      this._detailStatus = "error";
    }
  }

  _closeDetail() {
    this._drawer()?.close();
  }

  /** @param {import("../api.js").Methodology} m */
  async _delete(m) {
    if (!window.confirm(this.t("methodologyList.deleteConfirm"))) return;
    try {
      await api.deleteMethodology(m.id);
      await this._load();
      this.notify(this.t("common.removedToast"));
    } catch (err) {
      // store.ErrMethodologyInUse (adopted by an engagement, or a step referenced by execution
      // coverage or a finding) and, in principle, store.ErrMethodologyNotDeletable both arrive as a
      // 409 whose own detail names the reason -- apiErrorMessage surfaces exactly that text, not a
      // generic failure toast, the same "friendly message via notify" every other REDESIGN screen's
      // own row-action error already follows.
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  /** @param {string} key @param {number} count */
  _tCount(key, count) {
    return this.t(key).replace("{count}", String(count));
  }

  render() {
    return html`
      <div class="peart-list-toolbar">
        <span class="peart-list-toolbar-count">${this._tCount("methodologyList.countLabel", this._items.length)}</span>
      </div>
      ${this._renderDetailDrawer()}
      ${this._status === "loading"
        ? html`<peart-list-state state="loading" message=${this.t("methodologyList.loading")}></peart-list-state>`
        : ""}
      ${this._status === "error"
        ? html`<peart-list-state
            state="error"
            message=${this.t("methodologyList.loadError")}
            @peart-retry=${this._load}
          ></peart-list-state>`
        : ""}
      ${this._status === "empty"
        ? html`<peart-list-state state="empty" message=${this.t("methodologyList.empty")}></peart-list-state>`
        : ""}
      ${this._status === "ready" ? this._renderTable() : ""}
    `;
  }

  _renderTable() {
    return html`
      <table class="peart-table peart-table--card">
        <thead>
          <tr>
            <th>${this.t("field.title")}</th>
            <th>${this.t("methodologyList.versionLabel")}</th>
            <th>${this.t("methodologyList.stepCountLabel")}</th>
            <th>${this.t("methodologyList.techniqueCountLabel")}</th>
            <th>${this.t("methodologyList.originLabel")}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          ${this._items.map((m) => this._renderRow(m))}
        </tbody>
      </table>
    `;
  }

  /** @param {import("../api.js").Methodology} m */
  _renderRow(m) {
    const isUserOrigin = m.origin === "user";
    return html`
      <tr>
        <td>${m.title}</td>
        <td>${m.version}</td>
        <td class="peart-num">${m.step_count}</td>
        <td class="peart-num">${m.technique_count}</td>
        <td>
          <span class="peart-role-badge ${isUserOrigin ? "" : "peart-role-badge--muted"}">
            ${isUserOrigin ? this.t("methodologyList.originUser") : this.t("methodologyList.originSystem")}
          </span>
        </td>
        <td>
          <div class="peart-user-row-actions">
            <button class="peart-button peart-button--secondary" type="button" @click=${() => this._openDetail(m)}>
              ${this.t("common.view")}
            </button>
            ${isUserOrigin
              ? html`
                  <button class="peart-button peart-button--danger" type="button" @click=${() => this._delete(m)}>
                    ${this.t("methodologyList.deleteButton")}
                  </button>
                `
              : ""}
          </div>
        </td>
      </tr>
    `;
  }

  _renderDetailDrawer() {
    const heading = this._detail?.title ?? this.t("methodologyList.detailHeading");
    const isUserOrigin = this._detail?.origin === "user";
    return html`
      <dialog class="peart-drawer peart-drawer--wide" aria-labelledby="methodology-detail-title">
        <header class="peart-drawer-head">
          <div class="peart-methodology-drawer-heading">
            <h2 id="methodology-detail-title">${heading}</h2>
            ${this._detail
              ? html`<p class="peart-methodology-drawer-meta">
                  ${this.t("methodologyList.versionLabel")} ${this._detail.version} ·
                  <span class="peart-role-badge ${isUserOrigin ? "" : "peart-role-badge--muted"}">
                    ${isUserOrigin ? this.t("methodologyList.originUser") : this.t("methodologyList.originSystem")}
                  </span>
                </p>`
              : ""}
          </div>
          <button
            class="peart-drawer-close" type="button" aria-label=${this.t("common.close")}
            @click=${this._closeDetail}
          >&times;</button>
        </header>
        <div class="peart-drawer-body">
          ${this._detailStatus === "loading"
            ? html`<peart-list-state state="loading" message=${this.t("methodologyList.detailLoading")}></peart-list-state>`
            : ""}
          ${this._detailStatus === "error"
            ? html`<peart-list-state state="error" message=${this.t("methodologyList.detailLoadError")}></peart-list-state>`
            : ""}
          ${this._detailStatus === "ready" && this._detail ? this._renderSteps(this._detail) : ""}
        </div>
        <footer class="peart-drawer-foot">
          <button class="peart-button peart-button--secondary" type="button" @click=${this._closeDetail}>
            ${this.t("common.close")}
          </button>
        </footer>
      </dialog>
    `;
  }

  /** Resolves technique's own title through _techniqueTitleById, joined by technique_id (the
   * catalogue's own internal id, not external_id, exactly as cockpit.js's own lookup does) --
   * falling back to just the external_id when the catalogue carries no such technique, never
   * throwing over it.
   * @param {import("../api.js").StepTechnique} technique @returns {string} */
  _techniqueLabel(technique) {
    const title = this._techniqueTitleById.get(technique.technique_id);
    return title ? `${technique.external_id} — ${title}` : technique.external_id;
  }

  /** @param {import("../api.js").MethodologyDetail} detail */
  _renderSteps(detail) {
    if (detail.steps.length === 0) {
      return html`<p>${this.t("methodologyList.stepsEmpty")}</p>`;
    }
    return html`
      <ol class="peart-methodology-steps">
        ${detail.steps.map(
          (step) => html`
            <li class="peart-methodology-step">
              <div class="peart-methodology-step-head">
                <span class="peart-methodology-step-position">${step.position}</span>
                <h3>${step.title}</h3>
                <span class="peart-methodology-step-technique-count">
                  ${this._tCount("methodologyList.stepTechniqueCount", step.techniques.length)}
                </span>
              </div>
              ${step.objective ? html`<p class="peart-methodology-step-objective">${step.objective}</p>` : ""}
              ${step.techniques.length === 0
                ? html`<p class="peart-methodology-step-objective">${this.t("methodologyList.noTechniques")}</p>`
                : html`
                    <ol class="peart-methodology-step-techniques">
                      ${step.techniques.map((technique) => html`<li>${this._techniqueLabel(technique)}</li>`)}
                    </ol>
                  `}
            </li>
          `,
        )}
      </ol>
    `;
  }
}
customElements.define("peart-methodology-list", PeartMethodologyList);
