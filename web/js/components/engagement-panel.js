// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import { engagementStatusLabels, severityLabels } from "../labels.js";
import "./list-state.js";

// The five severities, matching findings-list.js's own SEVERITIES (module-local there too, no
// shared export exists yet for the plain ordered list -- see that file's own const of the same name).
const SEVERITIES = ["critical", "high", "medium", "low", "info"];

// Task UI-05b's own ordering, kept for the resume card alone (see _mostRecentActive): most recent
// last_activity_at first, id ascending as the stable tiebreak (an id is a ULID, so this also means
// "created first" for two engagements activity has never distinguished, e.g. two brand new
// engagements with no finding yet). last_activity_at is RFC3339 in UTC (internal/store's own
// formatTime), fixed-width and zero-padded, so plain string comparison already sorts chronologically
// with no Date parsing needed.
/** @param {import("../api.js").Engagement} a @param {import("../api.js").Engagement} b */
function compareByRecency(a, b) {
  const aActivity = a.last_activity_at ?? "";
  const bActivity = b.last_activity_at ?? "";
  if (aActivity !== bActivity) return aActivity > bActivity ? -1 : 1;
  return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
}

// effectiveDate is task DATA-ORDER's own answer to "which date orders this engagement": starts_on
// when the engagement has a scheduled start (already the plain "YYYY-MM-DD" an HTML date input
// produces, engagement-detail.js's own <input type="date">), otherwise created_at's own date
// portion. Both list ordering and the table's own Date column read this one value, so the column
// always shows exactly what it was sorted by.
/** @param {import("../api.js").Engagement} e */
function effectiveDate(e) {
  return e.starts_on ?? e.created_at.slice(0, 10);
}

// compareByEffectiveDate replaces compareByRecency as every list's own ordering (task DATA-ORDER):
// last_activity_at ties between engagements created in the same second -- two clones, most visibly
// -- and id, ULID-ordered, breaks that tie by *creation instant*, not by anything a reader can see
// on screen, which is what "014 antes de 015" looked like shuffling. code is visible, monotonic per
// client (domain.EngagementCode), and already the column every table shows first, so tying on it
// descending reads as the newest-numbered engagement winning, the same direction as the date sort
// it is breaking a tie for.
/** @param {import("../api.js").Engagement} a @param {import("../api.js").Engagement} b */
function compareByEffectiveDate(a, b) {
  const aDate = effectiveDate(a);
  const bDate = effectiveDate(b);
  if (aDate !== bDate) return aDate > bDate ? -1 : 1;
  return a.code < b.code ? 1 : a.code > b.code ? -1 : 0;
}

/**
 * PeartEngagementPanel is task 9.21's own "painel lista as páginas que já existem": findings.html
 * and coverage.html both need an `?engagement=` id (findings-list.js's own doc comment -- this
 * surface has no client-side router, ADR 0014, to pass one any other way), and nothing anywhere
 * lists engagements to link to one from. This is that list, the internal surface's own counterpart
 * to web/portal/js/components/engagement-list.js, reusing that file's own loading/empty catalogue
 * keys (engagementList.loading, engagementList.empty): the same words describe the same situation
 * on either surface.
 *
 * It renders its own heading, unlike findings-list.js: that page has a fixed, single purpose its
 * static HTML already names in a hardcoded <h2>, but index.html now serves two entirely different
 * screens (the first-boot setup form, task 9.20, or this panel), so neither one can hardcode a
 * heading the static shell would show unconditionally.
 *
 * Task 10.1 adds the other half of "criar um engajamento pela interface": POST /engagements is
 * AdminOnly(), same as POST /clients, so this element fetches its own session (the same
 * self-gating pattern PeartClientList uses) to decide whether to render the create form at all,
 * and loads the client list POST /engagements' own client_id needs a picker for. A pentester
 * session still sees the same list this always rendered, unchanged.
 *
 * Task 11.2 adds the "responsável" (lead) field EngagementInput.lead_user_id already accepted with
 * no picker anywhere to set it from, on creation and afterwards: GET /users is AdminOnly() too, so
 * the lead picker loads alongside the client picker, behind the same _isAdmin gate, and a pentester
 * session sees the lead already assigned (or "—") as plain text, never an editable control.
 *
 * Task 11.3 adds linking a framework to an engagement (PUT /engagements/{id}/frameworks, task 9.15:
 * adopted through a real route stays immutable). Unlike the client and lead pickers, GET /frameworks
 * is Authenticated(), not AdminOnly() -- any role may see the installation's own catalogue -- so
 * _allFrameworks loads unconditionally, outside the _isAdmin block; only the PUT itself, and
 * therefore the checkbox form this expands into per row, is admin-only. Importing a new framework
 * into the catalogue is task 11.3's other half, web/frameworks.html (PeartFrameworkList, renamed
 * from web/methodologies.html by task FRAMEWORKS-RENAME); this element only ever picks from what
 * that page already lists.
 *
 * Task 12.1 adds a third outbound link, next to findings.html and coverage.html: engagement.html
 * (PeartEngagementDetail), the only place title, status, dates, scope and methodology text, and an
 * engagement's own assets, are ever editable. This table's own status column also switched from
 * showing the raw enum value to engagementStatusLabels(), the same map that page's own status
 * picker uses, so the same value is never worded two different ways depending which screen shows it.
 *
 * Task UI-05b restructures the ready state around picking work back up rather than just listing
 * rows: a read-only resume card surfaces the active engagement with the most recent finding
 * activity (last_activity_at, UI-05a) above the active table, and closed engagements move into a
 * collapsed <details> instead of sitting in the same table as work still in progress. Every existing
 * capability -- create form, lead picker, framework expansion, the three outbound links, loading/
 * empty/error states -- stays exactly where it was; only the table this element renders from, and
 * which of two tables a given engagement renders into, changed.
 *
 * Task DATA-ORDER replaces last_activity_at as every table's own sort key with effectiveDate
 * (starts_on, or created_at when unset) plus code as its tiebreak: last_activity_at ties between
 * engagements created in the same second, which read on screen as the list shuffling between loads
 * -- reported directly against two clones made moments apart. The resume card is deliberately
 * unchanged, still picking by last_activity_at (_mostRecentActive) -- "what did I touch most
 * recently" is still the right question for that one highlight, only the tables' own ordering was
 * ever the problem. A new Date column, right after Status, shows the same effectiveDate the table
 * is now sorted by, so the order is never a mystery to whoever is reading it.
 *
 * Task TOAST-2: the create form keeps its own inline formError on failure and adds a success toast.
 * _changeLead and _saveFrameworks are both a <select>/button, not a <form> submit, so both move
 * entirely to the toast -- success, previously silent, and failure, previously _leadUpdateError and
 * _frameworksError. _frameworksError itself stays: _toggleFrameworks's own load failure (not one of
 * this task's named actions) still writes to it; only _saveFrameworks stops.
 *
 * Task UI-5 promotes the cockpit (cockpit.html, PeartCockpit) to the primary entry for coverage and
 * execution, in both outbound link rows: what used to point at coverage.html (the framework matrix)
 * under panel.coverageLink now points at cockpit.html under panel.cockpitLink ("Execução"/
 * "Execution"), in the same position. The matrix itself is not deleted or unreachable, only demoted
 * out of these rows -- framework coverage now reaches a pentester as the report's own coverage annex,
 * a derived summary, rather than a page linked from here. An engagement with no methodology bound
 * yet still works: the cockpit's own bind picker (task UI-1) is what a click now lands on, not an
 * error.
 *
 * Task PAINEL retires this element as what "/" mounts: web/js/pages/index.js now creates
 * <peart-portfolio-dashboard> instead. This file is deliberately left in place, not deleted --
 * nothing currently imports it -- because its own create-engagement form is superseded (the new
 * dashboard has its own), but its lead-assignment (_changeLead) and framework-adoption
 * (_toggleFrameworks/_saveFrameworks) UI moved to engagement.html (PeartEngagementDetail) rather
 * than being ported here unchanged, and a later task may still want this file's own list-table
 * shape (closed-engagement collapse, per-column sort) for something else. Deleting it is a
 * separate decision this task did not make.
 */
export class PeartEngagementPanel extends BaseElement {
  static properties = {
    _status: { state: true },
    _items: { state: true },
    _isAdmin: { state: true },
    _clients: { state: true },
    _users: { state: true },
    _clientId: { state: true },
    _title: { state: true },
    _leadUserId: { state: true },
    _creating: { state: true },
    _createError: { state: true },
    _allFrameworks: { state: true },
    _expandedEngagementId: { state: true },
    _expandedFrameworkIds: { state: true },
    _frameworksLoading: { state: true },
    _frameworksSaving: { state: true },
    _frameworksError: { state: true },
  };

  constructor() {
    super();
    this._status = "loading";
    /** @type {Array<import("../api.js").Engagement>} */
    this._items = [];
    this._isAdmin = false;
    /** @type {Array<import("../api.js").Client>} */
    this._clients = [];
    /** @type {Array<import("../api.js").User>} */
    this._users = [];
    this._clientId = "";
    this._title = "";
    this._leadUserId = "";
    this._creating = false;
    this._createError = "";
    /** @type {Array<import("../api.js").Framework>} */
    this._allFrameworks = [];
    this._expandedEngagementId = "";
    /** @type {Set<string>} */
    this._expandedFrameworkIds = new Set();
    this._frameworksLoading = false;
    this._frameworksSaving = false;
    this._frameworksError = "";
  }

  async connectedCallback() {
    await super.connectedCallback();
    try {
      const session = await api.getSession();
      this._isAdmin = session.role === "admin";
      if (this._isAdmin) {
        this._clients = await api.collectAllPages(api.listClients());
        this._clientId = this._clients[0]?.id ?? "";
        this._users = await api.collectAllPages(api.listUsers());
      }
      this._allFrameworks = await api.collectAllPages(api.listFrameworks());
    } catch {
      // No session at all: PeartHeaderIdentity's own guard is what redirects to /login.html: this
      // element just leaves the create form hidden, the same as a pentester session would.
    }
    this._load();
  }

  async _load() {
    this._status = "loading";
    try {
      this._items = await api.collectAllPages(api.listEngagements());
      this._status = this._items.length === 0 ? "empty" : "ready";
    } catch {
      this._status = "error";
    }
  }

  /** @param {SubmitEvent} event */
  async _submitCreate(event) {
    event.preventDefault();
    this._createError = "";
    this._creating = true;
    try {
      await api.createEngagement({
        client_id: this._clientId, title: this._title, lead_user_id: this._leadUserId || undefined,
      });
      this._title = "";
      this._leadUserId = "";
      await this._load();
      this.notify(this.t("common.createdToast"));
    } catch (err) {
      this._createError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._creating = false;
    }
  }

  // engagementPatch's own JSON decoding cannot tell "lead_user_id": null apart from the field being
  // absent (the same ambiguity source_ips works around with an explicit SourceIPsSet flag, not
  // applied to this field) -- a request only ever reassigns to a real user, never clears one.
  /** @param {string} engagementId @param {string} leadUserId */
  async _changeLead(engagementId, leadUserId) {
    if (!leadUserId) return;
    try {
      await api.updateEngagement(engagementId, { lead_user_id: leadUserId });
      await this._load();
      this.notify(this.t("common.updatedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  /** @param {?string} userId */
  _userDisplayName(userId) {
    if (!userId) return "—";
    return this._users.find((u) => u.id === userId)?.display_name ?? "—";
  }

  // Setting _expandedEngagementId alone would already make _renderFrameworksRow's own checklist
  // visible -- it only depends on _allFrameworks, loaded once up front -- before this async fetch
  // has told it which ones are actually adopted. A click landing in that window would check a box
  // the fetch's own completion then silently overwrites wholesale (a fresh Set, discarding
  // whatever the user just did), the instant it resolves. _frameworksLoading keeps the checklist
  // itself out of the DOM until there is real data for it to reflect.
  /** @param {string} engagementId */
  async _toggleFrameworks(engagementId) {
    if (this._expandedEngagementId === engagementId) {
      this._expandedEngagementId = "";
      return;
    }
    this._frameworksError = "";
    this._expandedEngagementId = engagementId;
    this._frameworksLoading = true;
    try {
      const adopted = await api.listEngagementFrameworks(engagementId);
      this._expandedFrameworkIds = new Set(adopted.map((f) => f.id));
    } catch (err) {
      this._frameworksError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._frameworksLoading = false;
    }
  }

  /** @param {string} frameworkId @param {boolean} checked */
  _toggleFrameworkChecked(frameworkId, checked) {
    const next = new Set(this._expandedFrameworkIds);
    if (checked) next.add(frameworkId);
    else next.delete(frameworkId);
    this._expandedFrameworkIds = next;
  }

  /** @param {string} engagementId */
  async _saveFrameworks(engagementId) {
    this._frameworksSaving = true;
    try {
      await api.replaceEngagementFrameworks(engagementId, Array.from(this._expandedFrameworkIds));
      this._expandedEngagementId = "";
      this.notify(this.t("common.savedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    } finally {
      this._frameworksSaving = false;
    }
  }

  render() {
    return html`
      ${this._isAdmin ? this._renderCreateForm() : ""}
      <h4>${this.t("panel.heading")}</h4>
      ${this._status === "loading"
        ? html`<peart-list-state state="loading" message=${this.t("engagementList.loading")}></peart-list-state>`
        : ""}
      ${this._status === "error"
        ? html`<peart-list-state
            state="error"
            message=${this.t("engagementList.loadError")}
            @peart-retry=${this._load}
          ></peart-list-state>`
        : ""}
      ${this._status === "empty"
        ? html`<peart-list-state state="empty" message=${this.t("engagementList.empty")}></peart-list-state>`
        : ""}
      ${this._status === "ready" ? this._renderReady() : ""}
    `;
  }

  // "Ativo" is every status but closed (task UI-05b's own definition): planning, in_progress and
  // reporting are all still work in progress, even though only the last of those has findings ready
  // to publish -- there is no earlier point in an engagement's life where "pick this back up" stops
  // being the right framing.
  /** @returns {Array<import("../api.js").Engagement>} */
  _activeItems() {
    return this._items.filter((e) => e.status !== "closed").sort(compareByEffectiveDate);
  }

  // Task DATA-ORDER: closed engagements order by effective date too, the same as the active table --
  // before this task, the collapsed block was never sorted at all, left in whatever order the API
  // happened to return.
  /** @returns {Array<import("../api.js").Engagement>} */
  _closedItems() {
    return this._items.filter((e) => e.status === "closed").sort(compareByEffectiveDate);
  }

  // Task DATA-ORDER keeps the resume card's own pick exactly as UI-05b defined it -- most recent
  // last_activity_at -- independent of _activeItems' own ordering, now by effective date instead.
  // Filters this._items directly rather than reusing _activeItems(), which would sort by the wrong
  // key just to be sorted again here.
  /** @returns {import("../api.js").Engagement | undefined} */
  _mostRecentActive() {
    return this._items.filter((e) => e.status !== "closed").sort(compareByRecency)[0];
  }

  _renderReady() {
    const active = this._activeItems();
    const closed = this._closedItems();
    const highlight = this._mostRecentActive();
    return html`
      ${highlight ? this._renderResumeCard(highlight) : ""}
      ${this._renderTable(active)}
      ${closed.length > 0
        ? html`
            <details class="peart-closed-engagements">
              <summary>${this.t("panel.closedHeading")}</summary>
              ${this._renderTable(closed)}
            </details>
          `
        : ""}
    `;
  }

  // Read-only + navigation only, per task UI-05b: no lead picker and no framework toggle here, both
  // of which stay exactly where they always were, in the active table's own row for this same
  // engagement just below.
  /** @param {import("../api.js").Engagement} e */
  _renderResumeCard(e) {
    return html`
      <section class="peart-resume-card">
        <h3>${this.t("panel.resumeHeading")}</h3>
        <p class="peart-resume-card-title">
          ${e.title} <span class="peart-resume-card-code">${e.code}</span>
        </p>
        <p>${engagementStatusLabels()[e.status] ?? e.status}</p>
        ${this._renderSeverityCounts(e)}
        <p class="peart-resume-card-links">
          <a href="/engagement.html?id=${encodeURIComponent(e.id)}">${this.t("panel.detailLink")}</a>
          ·
          <a href="/findings.html?engagement=${encodeURIComponent(e.id)}">${this.t("common.findings")}</a>
          ·
          <a href="/cockpit.html?engagement=${encodeURIComponent(e.id)}">${this.t("panel.cockpitLink")}</a>
        </p>
      </section>
    `;
  }

  // Badge text is the count alone; the severity name is the badge's accessible name (aria-label),
  // not visible text -- WCAG 2.5.3 is still satisfied, since the visible "3" is a substring of the
  // accessible "3 High". severityLabels() is the same map findings-list.js's own severity filter
  // chips already read from the interface catalogue, so a severity is never worded two different
  // ways depending which component shows it.
  /** @param {import("../api.js").Engagement} e */
  _renderSeverityCounts(e) {
    if (!e.finding_count) {
      return html`<span class="peart-severity-counts-empty">${this.t("panel.noFindingsYet")}</span>`;
    }
    const labels = severityLabels();
    const counts = e.severity_counts ?? {};
    return html`
      <span class="peart-severity-counts">
        ${SEVERITIES.filter((sev) => (counts[sev] ?? 0) > 0).map(
          (sev) => html`
            <span
              class="peart-severity-badge peart-severity-badge--${sev}"
              aria-label="${counts[sev]} ${labels[sev]}"
            >${counts[sev]}</span>
          `,
        )}
      </span>
    `;
  }

  _renderCreateForm() {
    if (this._clients.length === 0) {
      return html`<p>${this.t("panel.createEngagementNoClients")}</p>`;
    }
    return html`
      <form @submit=${this._submitCreate}>
        <h3>${this.t("panel.createEngagementHeading")}</h3>
        ${this.formError(this._createError)}
        <div class="peart-field">
          <label for="engagement-client">${this.t("panel.clientLabel")}</label>
          <select
            id="engagement-client" name="client_id" required
            @change=${(/** @type {Event} */ e) => { this._clientId = /** @type {HTMLSelectElement} */ (e.target).value; }}
          >
            ${this._clients.map(
              (c) => html`<option value=${c.id} ?selected=${c.id === this._clientId}>${c.display_name}</option>`,
            )}
          </select>
        </div>
        <div class="peart-field">
          <label for="engagement-title">${this.t("field.title")}</label>
          <input
            id="engagement-title" name="title" type="text" required
            .value=${this._title}
            @input=${(/** @type {InputEvent} */ e) => { this._title = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <div class="peart-field">
          <label for="engagement-lead">${this.t("panel.leadLabel")}</label>
          <select
            id="engagement-lead" name="lead_user_id"
            @change=${(/** @type {Event} */ e) => { this._leadUserId = /** @type {HTMLSelectElement} */ (e.target).value; }}
          >
            <option value="" ?selected=${this._leadUserId === ""}>${this.t("panel.leadUnassigned")}</option>
            ${this._users.map(
              (u) => html`<option value=${u.id} ?selected=${u.id === this._leadUserId}>${u.display_name}</option>`,
            )}
          </select>
        </div>
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._creating}>
          ${this.t("panel.createEngagementButton")}
        </button>
      </form>
    `;
  }

  /** @param {import("../api.js").User} u @param {?string} selectedId */
  _renderLeadOption(u, selectedId) {
    return html`<option value=${u.id} ?selected=${u.id === selectedId}>${u.display_name}</option>`;
  }

  /** @param {Array<import("../api.js").Engagement>} items */
  _renderTable(items) {
    return html`
      <table class="peart-table">
        <thead>
          <tr>
            <th>${this.t("common.id")}</th>
            <th>${this.t("field.title")}</th>
            <th>${this.t("common.status")}</th>
            <th class="peart-panel-date-cell">${this.t("panel.dateColumn")}</th>
            <th>${this.t("panel.leadLabel")}</th>
            <th>${this.t("panel.frameworksLabel")}</th>
            <th>${this.t("panel.findingsColumn")}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          ${items.map((e) => this._renderEngagementRows(e))}
        </tbody>
      </table>
    `;
  }

  /** @param {import("../api.js").Engagement} e */
  _renderEngagementRows(e) {
    return html`
      <tr>
        <td>${e.code}</td>
        <td>${e.title}</td>
        <td>${engagementStatusLabels()[e.status] ?? e.status}</td>
        <td class="peart-panel-date-cell">${effectiveDate(e)}</td>
        <td>
          ${this._isAdmin
            ? html`
                <select
                  aria-label=${this.t("panel.leadLabel")}
                  @change=${(/** @type {Event} */ ev) =>
                    this._changeLead(e.id, /** @type {HTMLSelectElement} */ (ev.target).value)}
                >
                  ${!e.lead_user_id ? html`<option value="" selected>${this.t("panel.leadUnassigned")}</option>` : ""}
                  ${this._users.map((u) => this._renderLeadOption(u, e.lead_user_id))}
                </select>
              `
            : this._userDisplayName(e.lead_user_id)}
        </td>
        <td>
          <button
            class="peart-button peart-button--secondary" type="button"
            @click=${() => this._toggleFrameworks(e.id)}
          >
            ${this.t("panel.frameworksToggle")}
          </button>
        </td>
        <td>${this._renderSeverityCounts(e)}</td>
        <td>
          <a href="/engagement.html?id=${encodeURIComponent(e.id)}">${this.t("panel.detailLink")}</a>
          ·
          <a href="/findings.html?engagement=${encodeURIComponent(e.id)}">${this.t("common.findings")}</a>
          ·
          <a href="/cockpit.html?engagement=${encodeURIComponent(e.id)}">${this.t("panel.cockpitLink")}</a>
        </td>
      </tr>
      ${this._expandedEngagementId === e.id ? this._renderFrameworksRow(e.id) : ""}
    `;
  }

  /** @param {string} engagementId */
  _renderFrameworksRow(engagementId) {
    return html`
      <tr>
        <td colspan="8">
          ${this.formError(this._frameworksError)}
          ${this._frameworksLoading
            ? html`<p>${this.t("panel.frameworksLoading")}</p>`
            : this._allFrameworks.length === 0
            ? html`<p>${this.t("panel.frameworksEmpty")}</p>`
            : html`
                <ul class="peart-framework-checklist">
                  ${this._allFrameworks.map((f) => this._renderFrameworkOption(f))}
                </ul>
                ${this._isAdmin
                  ? html`
                      <button
                        class="peart-button peart-button--primary" type="button"
                        ?disabled=${this._frameworksSaving}
                        @click=${() => this._saveFrameworks(engagementId)}
                      >
                        ${this.t("common.save")}
                      </button>
                    `
                  : ""}
              `}
        </td>
      </tr>
    `;
  }

  /** @param {import("../api.js").Framework} f */
  _renderFrameworkOption(f) {
    const checked = this._expandedFrameworkIds.has(f.id);
    if (!this._isAdmin) {
      return checked ? html`<li>${f.name} (${f.version})</li>` : "";
    }
    return html`
      <li>
        <label>
          <input
            type="checkbox" .checked=${checked}
            @change=${(/** @type {Event} */ ev) =>
              this._toggleFrameworkChecked(f.id, /** @type {HTMLInputElement} */ (ev.target).checked)}
          >
          ${f.name} (${f.version})
        </label>
      </li>
    `;
  }
}
customElements.define("peart-engagement-panel", PeartEngagementPanel);
