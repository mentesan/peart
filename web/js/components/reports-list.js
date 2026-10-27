// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { REPORT_LOCALE_LABELS, reportFormatLabels, reportStatusLabels, reportDocumentKindLabels} from "../labels.js";
import { renderCrumbs } from "../crumbs.js";
import "./list-state.js";

// POLL_INTERVAL_MS: docs/ux-flows.md section 8's own "a geração é assíncrona e a tela acompanha o
// progresso" -- api.generateReport's own JSDoc says plainly "poll getGeneratedReport until status is
// ready." No existing component in this codebase polls a job to a terminal state (finding-editor.js's
// own setInterval renews a lock forever, a different shape); this is the first.
const POLL_INTERVAL_MS = 3000;

/**
 * PeartReportsList is docs/implementation-plan.md's own named gap, Fase 12: "uma ferramenta de
 * relatório de pentest sem botão nenhum para gerar um relatório pela interface." The backend
 * (internal/httpapi/reports.go, internal/report's async Queue) has existed since long before this
 * component; nothing anywhere ever called it.
 *
 * Follows docs/ux-flows.md section 8 end to end: choose a profile and format (with a summary of
 * what the profile includes), a warning when findings have unpublished changes (they would enter the
 * report through their last published revision, not the working copy, with a shortcut to
 * findings.html to fix that first), submit (async, polled here until the row leaves "pending"), and
 * a table of every report ever generated for the engagement -- unlike the portal's own reports tab
 * (web/portal/js/components/engagement-detail.js), which only ever shows released, ready reports,
 * this one shows pending and failed rows too: the pentester who just generated one needs to see it.
 *
 * Release and withdraw have no ux-flows.md section of their own, but api.js's own releaseReport
 * JSDoc draws the parallel directly: "the same principle as finding publication, ADR 0006." Release
 * reuses finding-publish.js's own CSS classes for its confirm dialog (nothing about them is
 * finding-specific); withdraw is a plain window.confirm(), the same weight
 * engagement-detail.js's own _deleteAsset already gives a destructive-but-recoverable action.
 *
 * Reads `?engagement=` off its own location, the same convention findings-list.js and
 * coverage-matrix.js already use for an engagement-scoped page with no client-side router (ADR
 * 0014) to pass an id any other way.
 *
 * Task TOAST-3 closes the feedback axis TOAST-1/2 left open: generateReport, release and withdraw
 * all reload this same page's own list on success today, with nothing but that silent reload to
 * say it worked. Each now also calls this.notify(...) -- generateReport's own success toast fires
 * from _poll, the moment a row's status actually reaches "ready," not from _submitGenerate itself
 * (which only ever confirms the job was accepted, still "pending"). Coverage, the finding editor's
 * own clean/dirty indicator, publish's own dialog result and finding delete (which navigates) are
 * deliberately untouched -- each already has feedback of its own, or none the task calls for.
 * _submitError and _releaseError keep their forms' inline error unchanged; _withdraw's own failure
 * moves to the toast, since it is a bare button, not a submit, but _actionError itself survives for
 * _loadProfiles/_loadReports's own load failures, which _withdraw no longer touches.
 */
export class PeartReportsList extends BaseElement {
  static properties = {
    _profiles: { state: true },
    _profilesStatus: { state: true },
    _selectedProfileId: { state: true },
    _selectedFormat: { state: true },
    _selectedDocumentKind: { state: true },
    _selectedLocale: { state: true },
    _hasUnpublishedChanges: { state: true },
    _submitting: { state: true },
    _submitError: { state: true },
    _reports: { state: true },
    _engagement: { state: true },
    _client: { state: true },
    _reportsStatus: { state: true },
    _releaseReportId: { state: true },
    _releaseNotes: { state: true },
    _releaseBusy: { state: true },
    _releaseError: { state: true },
    _releaseReviewStatus: { state: true },
    _releaseReview: { state: true },
    _actionError: { state: true },
    _isAdmin: { state: true },
    _signReportId: { state: true },
    _signProvider: { state: true },
    _signSignedAt: { state: true },
    _signReference: { state: true },
    _signBusy: { state: true },
    _signError: { state: true },
  };

  constructor() {
    super();
    this._engagementId = new URLSearchParams(window.location.search).get("engagement") ?? "";
    /** @type {import("../api.js").ReportProfile[]} */
    this._profiles = [];
    this._profilesStatus = "loading";
    this._selectedProfileId = "";
    /** @type {import("../api.js").ReportFormat} */
    this._selectedFormat = "pdf";
    // What the document is, as opposed to how it is encoded (ADR 0018). Full by default, which is
    // what this form asked for before the choice existed.
    /** @type {import("../api.js").ReportDocumentKind} */
    this._selectedDocumentKind = "full";
    this._selectedLocale = "";
    /** @type {boolean | null} null means the check has not resolved yet. */
    this._hasUnpublishedChanges = null;
    this._submitting = false;
    this._submitError = "";
    /** @type {import("../api.js").Engagement | null} */
    this._engagement = null;
    /** @type {import("../api.js").Client | null} */
    this._client = null;
    /** @type {import("../api.js").GeneratedReport[]} */
    this._reports = [];
    this._reportsStatus = "loading";
    this._releaseReportId = "";
    this._releaseNotes = "";
    this._releaseBusy = false;
    this._releaseError = "";
    // The release checkpoint's own review (task COMPLIANCE-OVERRIDE-CHECKPOINT section 4): every
    // finding in the report's own manifest, with its current, live composed compliance controls, for
    // the DPO to read before releasing -- a review point inside the normal release dialog, not a
    // second, release-only editor. A review that fails to load does not block release itself
    // (_releaseReviewStatus stays "error", shown as a quiet notice): the checkpoint is a read, never a
    // gate release depends on.
    this._releaseReviewStatus = "loading";
    /** @type {import("../api.js").ComplianceReviewFinding[]} */
    this._releaseReview = [];
    this._actionError = "";
    /** @type {ReturnType<typeof setInterval> | null} */
    this._pollTimer = null;
    /** @type {Set<string>} report ids currently pending, polled together on one shared timer. */
    this._pollingIds = new Set();
    // task REPORT-SIGNED-IMPORT item 3: importing a signed artefact is AdminOnly() server side
    // (internal/httpapi/report_signature.go), so the button is hidden for anyone else -- the same
    // "no session at all just means the button stays hidden" reasoning engagement-detail.js's own
    // _loadSession already uses; a pentester who somehow reaches the action still gets refused by
    // the route itself, this is purely so the button is not offered where it would only ever 403.
    this._isAdmin = false;
    this._signReportId = "";
    this._signProvider = "";
    this._signSignedAt = "";
    this._signReference = "";
    this._signBusy = false;
    this._signError = "";
  }

  async connectedCallback() {
    await super.connectedCallback();
    if (!this._engagementId) return;
    this._loadProfiles();
    this._loadReports();
    this._loadCrumbNames();
    this._checkUnpublishedChanges();
    this._loadSession();
  }

  async _loadSession() {
    try {
      const session = await api.getSession();
      this._isAdmin = session.role === "admin";
    } catch {
      this._isAdmin = false;
    }
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    this._stopPolling();
  }

  async _loadProfiles() {
    this._profilesStatus = "loading";
    try {
      this._profiles = await api.listReportProfiles();
      this._selectedProfileId = this._profiles[0]?.id ?? "";
      this._profilesStatus = "ready";
    } catch (err) {
      this._profilesStatus = "error";
      this._actionError = api.apiErrorMessage(err, this.t("reportGenerate.profilesLoadError"));
    }
  }

  /**
   * The names the breadcrumb reads: this screen is reached with an engagement id in the query string
   * and nothing else, so the client and the engagement have to be asked for. Two calls, in the
   * background, beside everything else this element already loads -- the crumb renders what it has
   * and fills in when they land, because a report list must not wait on decoration to appear.
   * Failures are swallowed on purpose for the same reason: a crumb that cannot be built is a crumb
   * that is not shown, not an error banner over a screen that otherwise works.
   */
  async _loadCrumbNames() {
    try {
      this._engagement = await api.getEngagement(this._engagementId);
      this._client = await api.getClient(this._engagement.client_id);
    } catch {
      // Left as whatever resolved: the crumb degrades to the segments it has.
    }
  }

  _reload() {
    this._loadReports();
  }

  async _loadReports() {
    this._reportsStatus = "loading";
    try {
      this._reports = await api.listGeneratedReports(this._engagementId);
      this._reportsStatus = this._reports.length === 0 ? "empty" : "ready";
    } catch (err) {
      this._reportsStatus = "error";
      this._actionError = api.apiErrorMessage(err, this.t("reportGenerate.reportsLoadError"));
    }
  }

  // Advisory only (docs/ux-flows.md section 8 step 3: a warning, not a gate) -- a failure here must
  // never block the generate form itself, so any error just leaves the warning unshown rather than
  // surfacing its own error state.
  async _checkUnpublishedChanges() {
    try {
      const drafts = await api.listFindings(this._engagementId, { publication_state: "draft" }).next();
      if (drafts.value && drafts.value.items.length > 0) {
        this._hasUnpublishedChanges = true;
        return;
      }
      const pending = await api
        .listFindings(this._engagementId, { publication_state: "published_with_pending_changes" })
        .next();
      this._hasUnpublishedChanges = Boolean(pending.value && pending.value.items.length > 0);
    } catch {
      this._hasUnpublishedChanges = false;
    }
  }

  /** @param {SubmitEvent} event */
  async _submitGenerate(event) {
    event.preventDefault();
    this._submitError = "";
    this._submitting = true;
    try {
      const report = await api.generateReport(this._engagementId, {
        profile_id: this._selectedProfileId,
        format: this._selectedFormat,
        document_kind: this._selectedDocumentKind,
        locale: this._selectedLocale || undefined,
      });
      this._reports = [report, ...this._reports];
      this._reportsStatus = "ready";
      this._closeGenerateDrawer();
      // A full queue backlog answers already failed (report.Queue's own doc comment): nothing to
      // poll in that case, the row is already in its terminal state.
      if (report.status === "pending") this._startPolling(report.id);
    } catch (err) {
      this._submitError = api.apiErrorMessage(err, this.t("reportGenerate.submitError"));
    } finally {
      this._submitting = false;
    }
  }

  /** @param {string} reportId */
  _startPolling(reportId) {
    this._pollingIds = new Set([...this._pollingIds, reportId]);
    if (this._pollTimer) return;
    this._pollTimer = setInterval(() => this._poll(), POLL_INTERVAL_MS);
  }

  _stopPolling() {
    if (this._pollTimer) {
      clearInterval(this._pollTimer);
      this._pollTimer = null;
    }
    this._pollingIds = new Set();
  }

  async _poll() {
    const stillPending = new Set();
    for (const id of this._pollingIds) {
      try {
        const report = await api.getGeneratedReport(id);
        this._reports = this._reports.map((r) => (r.id === id ? report : r));
        if (report.status === "pending") {
          stillPending.add(id);
        } else if (report.status === "ready") {
          // "failed" gets no toast: r.status === "failed" already shows report.error inline, in the
          // row itself (_renderReportRow), a more useful place to read a real failure reason than a
          // toast that vanishes in five seconds.
          this.notify(this.t("reportGenerate.generatedToast"));
        }
      } catch {
        // Transient failure (network blip): keep polling this id, the next tick tries again.
        stillPending.add(id);
      }
    }
    this._pollingIds = stillPending;
    if (stillPending.size === 0) this._stopPolling();
  }

  /** @returns {HTMLDialogElement | null} */
  _generateDrawer() {
    return /** @type {HTMLDialogElement | null} */ (this.querySelector("dialog.peart-drawer"));
  }

  /**
   * Task REDESIGN-REPORTS: generating used to be a form standing open above the list, on a screen
   * whose usual visit is "is the version I released still the current one". It is a side drawer now
   * -- the same .peart-drawer task REDESIGN-USERS introduced, so focus trapping, Esc and focus
   * returning to this button are the browser's, not this element's. A stale submit error is cleared
   * on the way in: it belonged to the attempt that failed, not to the form being opened again.
   */
  _openGenerateDrawer() {
    this._submitError = "";
    this._generateDrawer()?.showModal();
  }

  _closeGenerateDrawer() {
    this._generateDrawer()?.close();
  }

  /** @param {string} reportId */
  async _openReleaseDialog(reportId) {
    this._releaseError = "";
    this._releaseNotes = "";
    this._releaseReportId = reportId;
    this._releaseReviewStatus = "loading";
    this._releaseReview = [];
    await this.updateComplete;
    /** @type {HTMLDialogElement | null} */
    const dialog = this.querySelector(".peart-report-release-dialog");
    dialog?.showModal();
    await this._loadReleaseReview(reportId);
  }

  /** The review of reportId, dropped if the dialog has moved on to another report while it was in
   * flight. _releaseReportId is the key because it is what the dialog is about: _openReleaseDialog
   * writes it, _onReleaseDialogClose clears it, and _confirmRelease releases exactly it. Without
   * the comparison the DPO reads one report's compliance review and releases another, and the
   * release itself goes to the right report, so the screen is the only thing that lied (task
   * THE-ANSWER-IS-DROPPED-WHEN-NOBODY-ASKED-ANY-MORE, step 2c).
   * @param {string} reportId */
  async _loadReleaseReview(reportId) {
    try {
      const review = await api.getComplianceReview(reportId);
      if (reportId !== this._releaseReportId) return;
      this._releaseReview = review;
      this._releaseReviewStatus = "ready";
    } catch {
      if (reportId !== this._releaseReportId) return;
      this._releaseReviewStatus = "error";
    }
  }

  _closeReleaseDialog() {
    /** @type {HTMLDialogElement | null} */
    const dialog = this.querySelector(".peart-report-release-dialog");
    dialog?.close();
  }

  // The native <dialog> close event fires however the dialog actually closed (Dismiss, Escape, or
  // _closeReleaseDialog's own explicit close()) -- this is the one place that actually clears
  // _releaseReportId, the same split finding-publish.js's own _close/_onDialogClose already use.
  _onReleaseDialogClose() {
    this._releaseReportId = "";
  }

  async _confirmRelease() {
    this._releaseBusy = true;
    this._releaseError = "";
    try {
      const released = await api.releaseReport(this._releaseReportId, this._releaseNotes);
      this._reports = this._reports.map((r) => (r.id === released.id ? released : r));
      this._closeReleaseDialog();
      this.notify(this.t("reportGenerate.releasedToast"));
    } catch (err) {
      this._releaseError = api.apiErrorMessage(err, this.t("reportGenerate.releaseError"));
    } finally {
      this._releaseBusy = false;
    }
  }

  /** @param {string} reportId */
  /** How many released retest summaries of this engagement a withdrawal would take with it.
   *
   * Read from the list already on screen rather than asked of the server: this component holds every
   * report of the engagement, the cascade's own rule is "released summaries of this engagement", and
   * a round trip would only re-fetch what is in hand. It reports what the store will do, not a second
   * rule -- if the two ever disagree, the store is right and this number is the bug.
   * @param {import("../api.js").GeneratedReport} report
   */
  _summariesWithdrawnWith(report) {
    if (report.document_kind !== "full") return 0;
    return this._reports.filter(
      (r) => r.document_kind === "retest_summary" && r.released_at && r.id !== report.id,
    ).length;
  }

  /** @param {string} reportId */
  async _withdraw(reportId) {
    const report = this._reports.find((r) => r.id === reportId);
    // The cascade turns one gesture into changes nobody clicked, so the count is said before the
    // confirmation, never after. It is information and not a choice: there is no withdrawing without
    // it (ADR 0018, decision 3).
    const alsoWithdrawn = report ? this._summariesWithdrawnWith(report) : 0;
    let message = this.t("reportGenerate.withdrawConfirm");
    if (alsoWithdrawn > 0) {
      const template = alsoWithdrawn === 1
        ? this.t("reportGenerate.withdrawCascadeOne")
        : this.t("reportGenerate.withdrawCascadeMany");
      message += "\n\n" + template.replace("{n}", String(alsoWithdrawn));
    }
    if (!window.confirm(message)) return;
    try {
      await api.withdrawReport(reportId);
      if (alsoWithdrawn > 0) {
        // The cascade changed documents this list holds its own copy of, and patching only the row
        // that was clicked would leave those summaries on screen still saying "released" until
        // something else happened to reload. Re-reading is the honest answer to a write whose extent
        // the server decided.
        await this._loadReports();
      } else {
        const updated = await api.getGeneratedReport(reportId);
        this._reports = this._reports.map((r) => (r.id === reportId ? updated : r));
      }
      this.notify(this.t("reportGenerate.withdrawnToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("reportGenerate.withdrawError")), "error");
    }
  }

  /**
   * task REPORT-SIGNED-IMPORT item 3: opens the dialog that imports the artefact an external
   * signing provider (ICP-Brasil, eIDAS, ...) returned for a released version. A stale error/field
   * from an earlier attempt is cleared on the way in, the same reasoning _openGenerateDrawer already
   * gives.
   * @param {string} reportId
   */
  async _openSignDialog(reportId) {
    this._signError = "";
    this._signProvider = "";
    this._signSignedAt = "";
    this._signReference = "";
    this._signReportId = reportId;
    await this.updateComplete;
    /** @type {HTMLDialogElement | null} */
    const dialog = this.querySelector(".peart-report-sign-dialog");
    dialog?.showModal();
  }

  _closeSignDialog() {
    /** @type {HTMLDialogElement | null} */
    const dialog = this.querySelector(".peart-report-sign-dialog");
    dialog?.close();
  }

  _onSignDialogClose() {
    this._signReportId = "";
  }

  async _confirmSign() {
    this._signError = "";
    /** @type {HTMLInputElement | null} */
    const fileInput = this.querySelector('.peart-report-sign-dialog input[type="file"]');
    const file = fileInput?.files?.[0];
    if (!file) {
      this._signError = this.t("reportGenerate.signFileRequired");
      return;
    }
    if (!this._signProvider || !this._signSignedAt) {
      this._signError = this.t("reportGenerate.signFieldsRequired");
      return;
    }
    this._signBusy = true;
    try {
      const signature = await api.importReportSignature(this._signReportId, file, {
        provider: this._signProvider, signed_at: this._signSignedAt, reference: this._signReference,
      });
      const reportId = this._signReportId;
      this._reports = this._reports.map((r) => (r.id === reportId ? { ...r, signature } : r));
      this._closeSignDialog();
      this.notify(this.t("reportGenerate.signedToast"));
    } catch (err) {
      this._signError = api.apiErrorMessage(err, this.t("reportGenerate.signError"));
    } finally {
      this._signBusy = false;
    }
  }

  render() {
    if (!this._engagementId) {
      return html`<p>${this.t("reportGenerate.noEngagementSelected")}</p>`;
    }
    return html`
      ${this._renderCrumbs()}
      <div class="peart-page-head">
        <div>
          <h2>${this.t("common.reports")}</h2>
          <p class="peart-page-head-sub">${this._renderVersionsSummary()}</p>
          <p>
            <a href="/kit.html?engagement=${encodeURIComponent(this._engagementId)}">
              ${this.t("kitView.entryLink")}
            </a>
          </p>
        </div>
        <button class="peart-button peart-button--primary" type="button" @click=${this._openGenerateDrawer}>
          ${this.t("reportGenerate.generateButton")}
        </button>
      </div>
      ${this.formError(this._actionError)}
      ${this._renderGenerateDrawer()}
      ${this._renderReportsList()}
      ${this._releaseReportId ? this._renderReleaseDialog() : ""}
      ${this._signReportId ? this._renderSignDialog() : ""}
    `;
  }

  /**
   * The trail above the heading. The rendering itself lives in web/js/crumbs.js, shared with every
   * other engagement-scoped screen; what belongs here is only which segments this page is.
   */
  _renderCrumbs() {
    const engagementHref = "/engagement.html?id=" + encodeURIComponent(this._engagementId);
    /** @type {import("../crumbs.js").CrumbSegment[]} */
    const segments = [];
    if (this._client) segments.push({ label: this._client.display_name, href: engagementHref });
    if (this._engagement) {
      segments.push({ label: this._engagement.title, href: engagementHref, sep: "—" });
    }
    segments.push({ label: this.t("common.reports"), sep: "/" });
    return renderCrumbs(segments, this.t("crumbs.label"));
  }

  /**
   * The version count and the last delivery, under the heading.
   *
   * "Delivery" is release, not generation: a version becomes something the client holds when it is
   * released (released_at), and the most recently released version is commonly not the most recently
   * generated one -- someone generates a draft after delivering. Saying "last delivery" over
   * generated_at would be wrong in a product where delivering a report has a formal meaning, so this
   * reads the newest released_at across every version, and says plainly that there has been no
   * delivery when there has been none rather than dating one that never happened.
   *
   * The relative time is Intl.RelativeTimeFormat's, in the interface's own locale, which also gets
   * plurals and "yesterday"/"today" right in both languages without a table here. The absolute
   * timestamp stays beside it: relative is how a person reads it, absolute is the precision a report
   * delivery date deserves.
   *
   * The count's own singular and plural are picked here, since this catalogue has no plural
   * machinery and "1 versions" is the kind of small wrongness that makes a whole screen look
   * unfinished.
   */
  _renderVersionsSummary() {
    const count = this._reports.length;
    if (count === 0) return this.t("reportGenerate.reportsEmpty");
    const word = count === 1 ? this.t("reportGenerate.versionWord") : this.t("reportGenerate.versionsWord");
    const versions = `${count} ${word}`;

    const delivered = this._reports
      .map((r) => r.released_at)
      .filter((/** @type {?string} */ at) => Boolean(at))
      .sort()
      .pop();
    if (!delivered) return `${versions} · ${this.t("reportGenerate.noDeliveryYet")}`;

    const relative = formatRelativeTime(delivered);
    const absolute = formatTimestamp(delivered);
    const on = this.t("reportGenerate.deliveredOn");
    return `${versions} · ${this.t("reportGenerate.lastDeliveryLabel")} ${relative} ${on} ${absolute}`;
  }

  _renderGenerateDrawer() {
    const formats = reportFormatLabels();
    const selectedProfile = this._profiles.find((p) => p.id === this._selectedProfileId);
    return html`
      <dialog class="peart-drawer" aria-labelledby="report-generate-drawer-title">
        <header class="peart-drawer-head">
          <h2 id="report-generate-drawer-title">${this.t("reportGenerate.generateButton")}</h2>
          <button
            class="peart-drawer-close" type="button" aria-label=${this.t("common.close")}
            @click=${this._closeGenerateDrawer}
          >&times;</button>
        </header>
        <form
          class="peart-drawer-form"
          @submit=${(/** @type {SubmitEvent} */ e) => this._submitGenerate(e)}
        >
          <div class="peart-drawer-body">
        ${this.formError(this._submitError)}
        ${this._hasUnpublishedChanges
          ? html`
              <p class="peart-finding-publish-warning">
                ${this.t("reportGenerate.unpublishedChangesWarning")}
                <a href="/findings.html?engagement=${encodeURIComponent(this._engagementId)}">
                  ${this.t("reportGenerate.goToFindingsLink")}
                </a>
              </p>
            `
          : ""}
        ${this._profilesStatus === "loading"
          ? html`<peart-list-state state="loading" message=${this.t("reportGenerate.loadingProfiles")}></peart-list-state>`
          : html`
              <div class="peart-field">
                <label for="report-profile">${this.t("reportGenerate.profileLabel")}</label>
                <select
                  id="report-profile" name="profile_id" required
                  @change=${(/** @type {Event} */ e) => {
                    this._selectedProfileId = /** @type {HTMLSelectElement} */ (e.target).value;
                  }}
                >
                  ${this._profiles.map(
                    (p) => html`<option value=${p.id} ?selected=${p.id === this._selectedProfileId}>${p.name}</option>`,
                  )}
                </select>
              </div>
              <div class="peart-field">
                <label for="report-format">${this.t("reportGenerate.formatLabel")}</label>
                <select
                  id="report-format" name="format"
                  @change=${(/** @type {Event} */ e) => {
                    this._selectedFormat = /** @type {import("../api.js").ReportFormat} */ (
                      /** @type {HTMLSelectElement} */ (e.target).value
                    );
                    // The summary exists only as PDF, so choosing another encoding puts the kind
                    // back rather than leaving a hidden choice the API would refuse.
                    if (this._selectedFormat !== "pdf") this._selectedDocumentKind = "full";
                  }}
                >
                  ${Object.entries(formats)
                    // "kit" is not generated as a report artefact any more: peart-kit-view (kit.html)
                    // replaced it with a live, always-current page, reported directly as a better fit
                    // for a drafting aid than a downloaded file that never included evidence images and
                    // came out named "report.kit" (nothing opens that extension). Pre-existing
                    // generated_report rows with format = kit, if any, still show and download fine in
                    // the table below -- only new generation through this form is what stops.
                    .filter(([value]) => value !== "kit")
                    .map(([value, label]) => html`<option value=${value} ?selected=${value === this._selectedFormat}>${label}</option>`)}
                </select>
              </div>
              ${this._selectedFormat === "pdf"
                ? html`
                    <div class="peart-field">
                      <label for="report-document-kind">${this.t("reportGenerate.documentKindLabel")}</label>
                      <select
                        id="report-document-kind" name="document_kind"
                        @change=${(/** @type {Event} */ e) => {
                          this._selectedDocumentKind =
                            /** @type {import("../api.js").ReportDocumentKind} */ (
                              /** @type {HTMLSelectElement} */ (e.target).value
                            );
                        }}
                      >
                        ${Object.entries(reportDocumentKindLabels()).map(
                          ([value, label]) => html`<option
                            value=${value} ?selected=${value === this._selectedDocumentKind}
                          >${label}</option>`,
                        )}
                      </select>
                      <p class="peart-field-hint">${this.t("reportGenerate.documentKindHint")}</p>
                    </div>
                  `
                : ""}
              <div class="peart-field">
                <label for="report-locale">${this.t("reportGenerate.localeLabel")}</label>
                <select
                  id="report-locale" name="locale"
                  .value=${this._selectedLocale}
                  @change=${(/** @type {Event} */ e) => {
                    this._selectedLocale = /** @type {HTMLSelectElement} */ (e.target).value;
                  }}
                >
                  <option value="">—</option>
                  ${Object.entries(REPORT_LOCALE_LABELS).map(
                    ([value, label]) => html`<option value=${value}>${label}</option>`,
                  )}
                </select>
              </div>
              ${selectedProfile ? this._renderProfileSummary(selectedProfile) : ""}
            `}
          </div>
          <footer class="peart-drawer-foot">
            <button class="peart-button peart-button--secondary" type="button" @click=${this._closeGenerateDrawer}>
              ${this.t("common.cancel")}
            </button>
            <button
              class="peart-button peart-button--primary" type="submit"
              ?disabled=${this._submitting || this._profilesStatus !== "ready"}
            >
              ${this._submitting ? this.t("reportGenerate.generating") : this.t("reportGenerate.generateButton")}
            </button>
          </footer>
        </form>
      </dialog>
    `;
  }

  /** docs/ux-flows.md section 8 step 2: "a tela mostra um resumo do que o perfil inclui."
   * @param {import("../api.js").ReportProfile} profile */
  _renderProfileSummary(profile) {
    const sections = (profile.sections ?? []).filter((s) => s.enabled).map((s) => s.key);
    return html`
      <dl class="peart-finding-content">
        <dt>${this.t("reportGenerate.profileSummaryChainMode")}</dt>
        <dd>${profile.chain_mode ?? "—"}</dd>
        <dt>${this.t("reportGenerate.profileSummaryCoverageDetail")}</dt>
        <dd>${profile.coverage_detail ?? "—"}</dd>
        <dt>${this.t("reportGenerate.profileSummaryLocale")}</dt>
        <dd>${profile.locale ?? "—"}</dd>
        <dt>${this.t("reportGenerate.profileSummarySections")}</dt>
        <dd>${sections.length > 0 ? sections.join(", ") : "—"}</dd>
      </dl>
    `;
  }

  _renderReportsList() {
    const statuses = reportStatusLabels();
    const formats = reportFormatLabels();
    return html`
      ${this._reportsStatus === "loading"
        ? html`<peart-list-state state="loading" message=${this.t("reportGenerate.loadingReports")}></peart-list-state>`
        : ""}
      ${this._reportsStatus === "error"
        ? html`<peart-list-state
            state="error"
            message=${this.t("reportGenerate.reportsLoadError")}
            @peart-retry=${() => this._reload()}
          ></peart-list-state>`
        : ""}
      ${this._reportsStatus === "empty"
        ? html`<peart-list-state state="empty" message=${this.t("reportGenerate.reportsEmpty")}></peart-list-state>`
        : ""}
      ${this._reportsStatus === "ready"
        ? html`
            <div class="peart-report-list">
              ${this._reports.map((r) => this._renderReportCard(r, statuses, formats))}
            </div>
          `
        : ""}
    `;
  }

  /**
   * One generated version, as a card. Every value the eight-column table carried is still here,
   * including the sha256: a report's hash is chain of custody, not a column that happened to exist,
   * and it stays truncated-with-the-whole-value-in-title and selectable, the way the table showed
   * it. The actions stay named buttons for the same reason the roster's did -- Download, Release and
   * Withdraw are three different, state-dependent things, and hiding them behind a menu glyph this
   * codebase has no menu component for would be less usable, not cleaner.
   *
   * @param {import("../api.js").GeneratedReport} r
   * @param {Record<string, string>} statuses
   * @param {Record<string, string>} formats
   */
  _renderReportCard(r, statuses, formats) {
    const pending = r.status === "pending";
    return html`
      <article class="peart-report-card" data-report-id=${r.id}>
        <div class="peart-report-cover ${pending ? "peart-report-cover--pending" : ""}" aria-hidden="true"></div>
        <div>
          <div class="peart-report-title">${r.profile_name}</div>
          <div class="peart-report-meta">
            <span class="peart-report-chip">${formats[r.format] ?? r.format}</span>
            <!-- Which document this is, beside how it is encoded: two of them are PDFs, and the
                 format chip alone stopped saying which is which (ADR 0018). -->
            <span class="peart-report-chip peart-report-chip--kind"
              >${reportDocumentKindLabels()[r.document_kind] ?? r.document_kind}</span
            >
            <span>${formatTimestamp(r.generated_at)}</span>
            <span>${r.size_bytes != null ? formatSize(r.size_bytes) : "—"}</span>
            ${r.sha256
              ? html`<span class="peart-report-hash" title=${r.sha256}>${r.sha256.slice(0, 12)}…</span>`
              : ""}
            ${r.released_at
              ? html`<span>${this.t("reportGenerate.columnReleased")} ${formatTimestamp(r.released_at)}</span>`
              : ""}
            ${r.signature
              ? html`<span class="peart-status-badge peart-status-badge--positive">
                  ${this.t("reportGenerate.signedBadge")} — ${r.signature.provider}, ${r.signature.signed_at}
                </span>`
              : ""}
          </div>
          ${r.status === "failed"
            ? html`<p class="peart-report-error">${this.t("reportGenerate.errorLabel")} ${r.error}</p>`
            : ""}
        </div>
        <div class="peart-report-actions">
          <span class="peart-status-badge ${this._statusBadgeModifier(r)}">${statuses[r.status] ?? r.status}</span>
          ${pending
            ? html`
                <div class="peart-report-progress">
                  <div class="peart-progress-indeterminate" role="progressbar" aria-busy="true"
                    aria-label=${this.t("reportGenerate.generating")}></div>
                  <small>${this.t("reportGenerate.generating")}</small>
                </div>
              `
            : ""}
          ${r.status === "ready"
            ? html`<a class="peart-button peart-button--secondary" href=${api.reportDownloadURL(r.id)}>
                ${this.t("common.download")}
              </a>`
            : ""}
          ${r.status === "ready" && !r.released_at && r.format !== "kit"
            ? html`
                <button
                  class="peart-button peart-button--secondary" type="button"
                  @click=${() => this._openReleaseDialog(r.id)}
                >
                  ${this.t("reportGenerate.releaseButton")}
                </button>
              `
            : ""}
          ${r.released_at
            ? html`
                <button
                  class="peart-button peart-button--secondary peart-report-withdraw" type="button"
                  @click=${() => this._withdraw(r.id)}
                >
                  ${this.t("reportGenerate.withdrawButton")}
                </button>
              `
            : ""}
          ${r.released_at && !r.signature && this._isAdmin
            ? html`
                <button
                  class="peart-button peart-button--secondary" type="button"
                  @click=${() => this._openSignDialog(r.id)}
                >
                  ${this.t("reportGenerate.signButton")}
                </button>
              `
            : ""}
        </div>
      </article>
    `;
  }

  /** Released outranks ready: a released version is the one a client is holding, which is a
   * different fact about it than the render having finished.
   * @param {import("../api.js").GeneratedReport} r */
  _statusBadgeModifier(r) {
    if (r.status === "failed") return "peart-status-badge--danger";
    if (r.released_at) return "peart-status-badge--brand";
    if (r.status === "ready") return "peart-status-badge--positive";
    return "";
  }

  /** The release checkpoint's own review list (task COMPLIANCE-OVERRIDE-CHECKPOINT section 4): every
   * finding in this report's manifest with its current, live composed compliance controls -- a
   * review the DPO reads before deciding to release, not a form: nothing here is editable, curation
   * itself still happens only in the normal finding editor (finding-rail.js's own compliance
   * section). A finding with no compliance controls at all is listed with none shown, not hidden --
   * "nothing derived or curated" is itself something to have reviewed. */
  _renderComplianceReview() {
    if (this._releaseReviewStatus === "loading") {
      return html`<p class="peart-card-empty">${this.t("compliance.reviewLoading")}</p>`;
    }
    if (this._releaseReviewStatus === "error") {
      return html`<p class="peart-card-empty">${this.t("compliance.reviewError")}</p>`;
    }
    return html`
      <div class="peart-compliance-review">
        <h4 class="peart-compliance-section-title">${this.t("compliance.reviewTitle")}</h4>
        ${this._releaseReview.length === 0
          ? html`<p class="peart-card-empty">${this.t("compliance.reviewEmpty")}</p>`
          : this._releaseReview.map(
              (f) => html`
                <div class="peart-compliance-review-finding">
                  <span class="peart-compliance-review-finding-title">${f.display_id} — ${f.title}</span>
                  ${f.controls.length === 0
                    ? html`<span class="peart-compliance-control-meta">${this.t("compliance.noControls")}</span>`
                    : html`
                        <div class="peart-finding-mapping-chips">
                          ${f.controls.map(
                            (c) => html`
                              <span class="peart-finding-mapping-chip">
                                <b>${c.control_id}</b>
                                ${c.curated
                                  ? html`<span class="peart-compliance-curated-badge" title=${this.t("compliance.curatedHint")}
                                      >${this.t("compliance.curatedBadge")}</span
                                    >`
                                  : ""}
                              </span>
                            `,
                          )}
                        </div>
                      `}
                </div>
              `,
            )}
      </div>
    `;
  }

  // Reuses finding-publish.js's own CSS classes verbatim (web/components.css): nothing about
  // .peart-finding-publish-dialog and its companions is finding-specific, and releaseReport's own
  // JSDoc already draws the parallel to finding publication (ADR 0006). peart-report-release-dialog
  // is the query hook _openReleaseDialog/_closeReleaseDialog use, not a styled class of its own.
  _renderReleaseDialog() {
    return html`
      <dialog
        class="peart-finding-publish-dialog peart-report-release-dialog"
        @close=${() => this._onReleaseDialogClose()}
      >
        <h3>${this.t("reportGenerate.releaseButton")}</h3>
        <p class="peart-finding-publish-warning">${this.t("reportGenerate.releaseWarning")}</p>
        ${this._renderComplianceReview()}
        <div class="peart-field peart-field--wide">
          <label for="release-notes">${this.t("reportGenerate.releaseNotesLabel")}</label>
          <textarea
            id="release-notes"
            .value=${this._releaseNotes}
            @input=${(/** @type {Event} */ e) => {
              this._releaseNotes = /** @type {HTMLTextAreaElement} */ (e.target).value;
            }}
          ></textarea>
        </div>
        ${this._releaseError ? html`<p class="peart-finding-lock-conflict">${this._releaseError}</p>` : ""}
        <div class="peart-finding-publish-dialog-actions">
          <button
            class="peart-button peart-button--primary" type="button"
            ?disabled=${this._releaseBusy}
            @click=${() => this._confirmRelease()}
          >
            ${this._releaseBusy ? this.t("reportGenerate.releasing") : this.t("reportGenerate.releaseConfirm")}
          </button>
          <button class="peart-button peart-button--secondary" type="button" @click=${() => this._closeReleaseDialog()}>
            ${this.t("common.dismiss")}
          </button>
        </div>
      </dialog>
    `;
  }

  // task REPORT-SIGNED-IMPORT item 3: the same dialog shape _renderReleaseDialog already reuses from
  // finding-publish.js, for the same reason -- nothing about .peart-finding-publish-dialog and its
  // companions is finding-specific. The file input reads directly off the DOM in _confirmSign rather
  // than through a bound property, the same way every other file upload in this codebase (evidence,
  // cover images) leaves File objects out of Lit's own reactive state.
  _renderSignDialog() {
    return html`
      <dialog
        class="peart-finding-publish-dialog peart-report-sign-dialog"
        @close=${() => this._onSignDialogClose()}
      >
        <h3>${this.t("reportGenerate.signButton")}</h3>
        <p class="peart-finding-publish-warning">${this.t("reportGenerate.signWarning")}</p>
        <div class="peart-field peart-field--wide">
          <label for="sign-file">${this.t("reportGenerate.signFileLabel")}</label>
          <input id="sign-file" type="file" required>
        </div>
        <div class="peart-field peart-field--wide">
          <label for="sign-provider">${this.t("reportGenerate.signProviderLabel")}</label>
          <input
            id="sign-provider" type="text" required
            .value=${this._signProvider}
            @input=${(/** @type {Event} */ e) => {
              this._signProvider = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <div class="peart-field peart-field--wide">
          <label for="sign-signed-at">${this.t("reportGenerate.signSignedAtLabel")}</label>
          <input
            id="sign-signed-at" type="text" required
            .value=${this._signSignedAt}
            @input=${(/** @type {Event} */ e) => {
              this._signSignedAt = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <div class="peart-field peart-field--wide">
          <label for="sign-reference">${this.t("reportGenerate.signReferenceLabel")}</label>
          <input
            id="sign-reference" type="text"
            .value=${this._signReference}
            @input=${(/** @type {Event} */ e) => {
              this._signReference = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        ${this._signError ? html`<p class="peart-finding-lock-conflict">${this._signError}</p>` : ""}
        <div class="peart-finding-publish-dialog-actions">
          <button
            class="peart-button peart-button--primary" type="button"
            ?disabled=${this._signBusy}
            @click=${() => this._confirmSign()}
          >
            ${this._signBusy ? this.t("reportGenerate.signing") : this.t("reportGenerate.signConfirm")}
          </button>
          <button class="peart-button peart-button--secondary" type="button" @click=${() => this._closeSignDialog()}>
            ${this.t("common.dismiss")}
          </button>
        </div>
      </dialog>
    `;
  }
}

// formatTimestamp mirrors findings-list.js's own formatUpdatedAt: an RFC3339 instant condensed to
// "YYYY-MM-DD HH:MM", by plain slicing. Not Intl.DateTimeFormat, but no longer for the reason that
// file gives: web/js/i18n.js does now settle a locale, and web/js/i18n.js's own detectLocale puts it
// on <html lang> (which is what formatRelativeTime below reads). It stays sliced because an absolute
// timestamp on a report is a precise value to be read and compared, and ISO order reads
// unambiguously in every locale, which is exactly what a localised order would give up.
/** @param {string} iso */
function formatTimestamp(iso) {
  return iso.slice(0, 16).replace("T", " ");
}

// formatRelativeTime says how long ago an instant was, in the interface's own language: "6 days
// ago", "há 6 dias", and "yesterday"/"ontem" or "today"/"hoje" where those read better, all from
// Intl.RelativeTimeFormat rather than a plural table maintained here. The locale comes from <html
// lang>, which web/js/i18n.js sets from the session on every page load.
//
// The unit is the largest one that still says something true: minutes within the hour, hours within
// the day, days within the month, then months and years. An instant in the future -- clock skew
// between a server and a browser is the only way to get one here -- formats as such rather than as a
// negative number of days ago.
//
// Exported (task PAINEL): portfolio-dashboard.js's own "Atividade recente" feed needs the identical
// "há Xh"/"Xh ago" wording this file already established for a report's own recency, and a second,
// independently-maintained copy of an Intl.RelativeTimeFormat wrapper is exactly the kind of drift
// this codebase's own SEVERITIES-style module-local duplication convention is fine with for a
// three-item array, not for logic this shaped.
/** @param {string} iso @returns {string} */
export function formatRelativeTime(iso) {
  const deltaMs = new Date(iso).getTime() - Date.now();
  if (Number.isNaN(deltaMs)) return "";

  const minutes = Math.round(deltaMs / 60000);
  const hours = Math.round(deltaMs / 3600000);
  const days = Math.round(deltaMs / 86400000);
  const [value, unit] = Math.abs(minutes) < 60
    ? [minutes, "minute"]
    : Math.abs(hours) < 24
      ? [hours, "hour"]
      : Math.abs(days) < 30
        ? [days, "day"]
        : Math.abs(days) < 365
          ? [Math.round(days / 30), "month"]
          : [Math.round(days / 365), "year"];

  const locale = document.documentElement.lang || "en";
  return new Intl.RelativeTimeFormat(locale, { numeric: "auto" })
    .format(value, /** @type {Intl.RelativeTimeFormatUnit} */ (unit));
}

/** @param {number} bytes */
function formatSize(bytes) {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

customElements.define("peart-reports-list", PeartReportsList);
