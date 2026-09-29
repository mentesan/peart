// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { renderFindingContentSections, renderFindingPentesterOnlySection } from "./finding-content-preview.js";
import "./list-state.js";

/**
 * PeartKitView is the "kit de montagem" (manual assembly kit), reported directly to no longer be a
 * downloadable file: the kit is "apoio de rascunho do pentester" (GenerateKit's own doc comment,
 * internal/report/markdown.go), never a delivered artifact -- it never went through the portal
 * (domain.ReportFormat.Releasable refuses it outright) and its old download always came out named
 * "report.kit", which nothing opens. Rather than fixing the download, this replaces it with a live,
 * always-current view: every finding in the engagement, published or still a draft (a drafting aid
 * has to show everything the pentester has written so far, not just what has gone through
 * publication), its own content fields, and its own image evidence, so the pentester can select and
 * copy text and right-click-copy images straight out of the page into whatever they are assembling
 * the real deliverable in (typically a Word document, later exported to PDF and handed to the
 * client, per the reported workflow this screen exists for).
 *
 * Deliberately not a generated report: no job, no status, nothing stored. Every field renders
 * through renderFindingContentSections/renderFindingPentesterOnlySection (finding-content-preview.js)
 * exactly as findings-list.js's own "Expandir" and finding-editor.js's own read-only view already do
 * -- the same escaping, the same behaviour, no new Markdown-to-HTML rendering introduced anywhere.
 * Evidence images use the same same-origin, cookie-authenticated endpoint
 * (api.evidenceContentURL) evidence-annotator.js already renders `<img>` tags from; only image kind
 * evidence is shown (reported directly: this kit is pentester-only, so video/text evidence stays out
 * of scope here the same way loadFindingAssets already limits the PDF path to images).
 *
 * Reads `?engagement=` off its own location, the same convention every other engagement-scoped page
 * with no client-side router already uses (ADR 0014).
 *
 * @element peart-kit-view
 */
export class PeartKitView extends BaseElement {
  static properties = {
    _status: { state: true },
    _errorMessage: { state: true },
    _findings: { state: true },
  };

  constructor() {
    super();
    this._engagementId = new URLSearchParams(window.location.search).get("engagement") ?? "";
    this._status = "loading";
    this._errorMessage = "";
    /** @type {Array<{finding: import("../api.js").Finding, images: import("../api.js").Evidence[]}>} */
    this._findings = [];
  }

  async connectedCallback() {
    await super.connectedCallback();
    if (!this._engagementId) return;
    await this._load();
  }

  async _load() {
    this._status = "loading";
    try {
      const summaries = await api.collectAllPages(api.listFindings(this._engagementId, { sort: "severity" }));
      this._findings = await Promise.all(
        summaries.map(async (f) => {
          const [finding, evidence] = await Promise.all([api.getFinding(f.id), api.listEvidence(f.id)]);
          return { finding, images: evidence.filter((e) => e.kind === "image") };
        }),
      );
      this._status = this._findings.length === 0 ? "empty" : "ready";
    } catch (err) {
      this._status = "error";
      this._errorMessage = api.apiErrorMessage(err, this.t("kitView.loadError"));
    }
  }

  render() {
    if (!this._engagementId) {
      return html`<p>${this.t("kitView.noEngagementSelected")}</p>`;
    }
    return html`
      <h2>${this.t("kitView.heading")}</h2>
      <p class="peart-kit-view-intro">${this.t("kitView.intro")}</p>
      ${this._status === "loading"
        ? html`<peart-list-state state="loading" message=${this.t("kitView.loading")}></peart-list-state>`
        : this._status === "error"
          ? html`<peart-list-state state="error" message=${this._errorMessage}></peart-list-state>`
          : this._status === "empty"
            ? html`<peart-list-state state="empty" message=${this.t("kitView.empty")}></peart-list-state>`
            : this._findings.map((entry) => this._renderFinding(entry))}
    `;
  }

  /** @param {{finding: import("../api.js").Finding, images: import("../api.js").Evidence[]}} entry */
  _renderFinding(entry) {
    const { finding, images } = entry;
    return html`
      <article class="peart-kit-finding">
        <h3>${finding.display_id} — ${finding.title}</h3>
        <div class="peart-finding-preview">
          ${renderFindingContentSections(finding)}
          ${renderFindingPentesterOnlySection(finding)}
        </div>
        ${images.length > 0
          ? html`
              <h4>${this.t("kitView.evidenceHeading")}</h4>
              <div class="peart-kit-evidence-gallery">
                ${images.map(
                  (item) => html`
                    <img
                      class="peart-evidence-thumb" src=${api.evidenceContentURL(item.id)}
                      alt=${item.caption || item.original_filename}
                      title=${item.caption || item.original_filename}
                    >
                  `,
                )}
              </div>
            `
          : ""}
      </article>
    `;
  }
}

customElements.define("peart-kit-view", PeartKitView);
