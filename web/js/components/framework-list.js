// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html, nothing } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";
import "./list-state.js";

/** Returns url when it is an http(s) URL, "" otherwise -- a catalogue's own source_url is read from
 * a YAML file an admin imported, not typed by a logged-in user, but still untrusted content: any
 * other scheme renders as plain text, never as a clickable href, so it can never smuggle a
 * javascript: or data: URL into the DOM. Same helper, same reasoning, as cockpit.js's own safeHref
 * for a technique reference's url -- not shared, since the two call sites do not otherwise touch.
 * @param {string} url @returns {string} */
function safeHref(url) {
  try {
    const u = new URL(url, location.origin);
    return u.protocol === "https:" || u.protocol === "http:" ? url : "";
  } catch {
    return "";
  }
}

/**
 * PeartFrameworkList is task 11.3's own catalogue half: GET /frameworks and POST /frameworks/import
 * (framework adopted through a real route stays immutable, task 9.15) have existed, tested, since
 * Fase 9, but nothing anywhere called either from the interface. This lists the installation's own
 * catalogue and, for an admin session, imports a new one from a file. Linking a framework to a
 * specific engagement is PeartEngagementPanel's own job (task 11.3's other half); this element only
 * ever shows the installation-wide list a caller picks from there.
 *
 * Task 12.2 adds the bundled-catalogue section: catalogs/ ships a hand-written baseline plus
 * derived OWASP WSTG and ASVS catalogues (docs/framework-format.md sections 7-8), embedded into the
 * binary itself, but the file upload form above is the only way this page ever reached
 * POST /frameworks/import -- a real installation, running from the distroless image the Dockerfile
 * builds, has no shell and no copy of catalogs/ to read one of those files back out of before it
 * could upload it. GET/POST /frameworks/bundled read the same embedded files server-side, so
 * importing one is a single click, no file to find first.
 *
 * Task 14.5 adds consulting a framework's own test cases: GET /frameworks/{id}/test-cases existed,
 * tested, since the same task that built listFrameworksHandler, with nothing anywhere calling it.
 *
 * Task 14.6 removes this element's own `<h2>` heading: `web/frameworks.html` now shows the same
 * text condensed into the page's own header, alongside "PEART".
 *
 * Task FRAMEWORKS-RENAME moves this element's own i18n namespace from the misnamed
 * `methodologies.*` to `frameworks.*` -- this screen has always managed frameworks
 * (WSTG/ASVS-style taxonomy), never store.Methodology's own execution plan (`/methodologies`,
 * the cockpit's own adopted plan), and the page it lives on moves from web/methodologies.html to
 * web/frameworks.html alongside it. Purely a rename: no behaviour, route, or displayed English/
 * Portuguese wording changes.
 *
 * Task 14.7 adds editing and deriving: `PATCH /frameworks/{id}` and `POST /frameworks/{id}/derive`
 * both existed at the store layer, tested, with no route reaching either before this task.
 * docs/framework-format.md section 4 governs both: a framework "pode ser corrigido... à vontade"
 * (the inline Edit form, `_editingId`) only while `is_adopted` is false -- the button itself is
 * hidden once adopted, the server's own refusal is what actually matters. "Customização é
 * derivação": Derive is offered on every row regardless of `is_adopted` (deriving reads the source,
 * never writes to it) and always asks for a brand new family, version and locale, since
 * `idx_framework_identity` requires all three to be unique.
 *
 * Task 15.7 finishes what "customização é derivação" only half delivered: deriving produced an
 * editable copy, but nothing let anyone actually add or correct its content -- category and test
 * case, the two things a derived copy exists to diverge on. POST /frameworks/{id}/categories,
 * POST /frameworks/{id}/test-cases and PATCH /test-cases/{id} (new content editing/deactivation,
 * is_active reachable from the interface for the first time) all refuse once is_adopted is true,
 * so both the "New category"/"New test case" forms and each row's own Edit/Deactivate buttons are
 * hidden the same way task 14.7's own Edit button already is -- offered only where the server would
 * actually accept them.
 *
 * Category options for "New test case" come from `_categoriesByFramework`, derived from whichever
 * test cases GET /frameworks/{id}/test-cases has already returned for that framework (deduplicated
 * by category_id) rather than a dedicated list-categories endpoint this codebase does not have. A
 * category created through "New category" is appended to that same cache directly from its own
 * response, so it is selectable immediately -- without this, a category with no test cases yet
 * would never appear in the dropdown at all, since it would never appear in a TestCase row either.
 *
 * Task TOAST-2 covers the four actions its own instructions name: new category, delete category,
 * (de)activate test case, import (file upload and bundled, both reach the same "a framework now
 * exists that did not before" outcome). Every <form> submit among them (_submitNewCategory,
 * _submitImport) keeps its own inline formError and adds a success toast. The three that are not a
 * submit -- _deleteCategory, _deactivateTestCase/_reactivateTestCase, _importBundled -- move both
 * directions to the toast. Edit and derive (_submitEdit, _submitDerive) are untouched.
 *
 * Task FRAMEWORKS-RESTYLE-1 is phase 1 of the house restyle: the list moves from a plain
 * `<table class="peart-table">` with inline row-expansion to `<table class="peart-table--card">`
 * plus a single read-only `.peart-drawer` (client-list.js/library-list.js/methodology-list.js's own
 * shape), opened per row via `_openDetail`, which resolves that framework's own test cases fresh
 * every time -- never cached across rows, the same rule methodology-list.js's own `_openDetail`
 * follows. `_expandedIds`/`_toggleTestCases` are gone; `_detailId` (single string, "" closed) and
 * `_drawer()`/`_openDetail()`/`_closeDetail()` replace them.
 *
 * The admin action forms (edit metadata, derive, add category, add test case) lose their table-row
 * host along with the expandable row itself; this phase relocates all four into the drawer body/
 * footer verbatim -- same handlers, same fields, same validation, no repolish -- because removing
 * the row that hosted them without giving them a new home would silently drop functionality a
 * future FRAMEWORKS-RESTYLE-2 ticket, not this one, is scoped to repolish. `_renderEditRow` and
 * `_renderDeriveRow` become `_renderEditForm`/`_renderDeriveForm`, plain `<div>`s now that they sit
 * directly in the drawer body rather than a `<tbody>` -- confirmed CSS-safe: neither
 * `peart-framework-edit-row` nor `peart-framework-derive-row` carries any rule of its own.
 * `_renderEditTestCaseRow` stays a `<tr><td colspan>`: it still renders inside
 * `_renderTestCasesTable`'s own `<table>`, which this phase keeps as a real table, so a `<div>`
 * sibling there would be invalid HTML the browser would hoist out of the table body. `_renderTestCasesRow`
 * is dissolved outright -- its content (the show-inactive checkbox, the test cases table, the
 * categories list, both "new" forms) is inlined straight into the drawer body, no wrapper of its
 * own needed once it is no longer a `<tr>`.
 *
 * Provenance badges (derived/adopted/built-in/inactive) read straight off the list DTO --
 * `derived_from_id`, `is_adopted`, `is_seed` already did, and `is_active`/`source_url` are this
 * task's own addition to `store.Framework`/`frameworkResponse` (both columns existed since
 * `migrations/0001_init.sql`, written at create, never selected back by any query before now).
 * Adopted is the one badge that is not muted: it is also the one that actually gates the Edit
 * button and every content-mutating form, so it is worth a second's more attention than a purely
 * informational one.
 *
 * Task FRAMEWORKS-RESTYLE-2 is phase 2, closing what phase 1 left explicitly unfinished: the five
 * admin forms (edit metadata, derive, new category, new test case, edit test case) now each read as
 * a house section -- a `.peart-drawer-section-head` heading, `.peart-finding-form`/`.peart-field`
 * layout (derive's own four short fields is `.peart-form-2col`), and their own inline action row
 * (`.peart-field--wide`), never the drawer's footer, which stays Edit/Derive/Excluir/Close only --
 * the drawer can have more than one form open in the body at once, and the footer only ever has room
 * for one set of actions. `_renderEditTestCaseRow` stops being the one admin form still rendered as
 * `<tr><td colspan>` (phase 1's own explicit structural compromise, forced by living inside
 * `_renderTestCasesTable`'s real `<table>`): editing a test case now opens `_renderEditTestCaseForm`
 * in the drawer body, the same place every other form already opens, and the test cases table goes
 * back to being purely read-only. `_editingTestCaseId` is the same state that used to pick which row
 * rendered its own form; it now picks whether the form renders in the body instead, mutually
 * exclusive with `_editingId`/`_derivingId` the same way those two already excluded each other, and
 * reset on drawer open so a stale edit from a previous framework never survives to a new one.
 */
export class PeartFrameworkList extends BaseElement {
  static properties = {
    _status: { state: true },
    _items: { state: true },
    _isAdmin: { state: true },
    _importing: { state: true },
    _importError: { state: true },
    _bundled: { state: true },
    _importingBundledKey: { state: true },
    _detailId: { state: true },
    _testCasesByFramework: { state: true },
    // Keyed by "<frameworkId>|<includeInactive>", the same key _loadTestCases' own guard compares,
    // never by framework id alone. The members are questions in flight, not frameworks.
    _testCasesLoadingKeys: { state: true },
    _testCasesErrors: { state: true },
    _showInactiveIds: { state: true },
    _editingId: { state: true },
    _editName: { state: true },
    _editDescription: { state: true },
    _editSaving: { state: true },
    _editError: { state: true },
    _derivingId: { state: true },
    _deriveName: { state: true },
    _deriveFamily: { state: true },
    _deriveVersion: { state: true },
    _deriveLocale: { state: true },
    _deriveSaving: { state: true },
    _deriveError: { state: true },
    _categoriesByFramework: { state: true },
    _newCategoryCode: { state: true },
    _newCategoryName: { state: true },
    _newCategorySaving: { state: true },
    _newCategoryError: { state: true },
    _newTestCaseCategoryId: { state: true },
    _newTestCaseCode: { state: true },
    _newTestCaseTitle: { state: true },
    _newTestCaseDescription: { state: true },
    _newTestCaseSaving: { state: true },
    _newTestCaseError: { state: true },
    _editingTestCaseId: { state: true },
    _editTestCaseTitle: { state: true },
    _editTestCaseDescription: { state: true },
    _editTestCaseSaving: { state: true },
    _editTestCaseError: { state: true },
    _editingCategoryId: { state: true },
    _editCategoryName: { state: true },
    _editCategorySaving: { state: true },
    _editCategoryError: { state: true },
  };

  constructor() {
    super();
    this._status = "loading";
    /** @type {Array<import("../api.js").Framework>} */
    this._items = [];
    this._isAdmin = false;
    this._importing = false;
    this._importError = "";
    /** @type {Array<import("../api.js").BundledCatalogue>} */
    this._bundled = [];
    this._importingBundledKey = "";
    this._detailId = "";
    /** @type {Map<string, import("../api.js").TestCase[]>} */
    this._testCasesByFramework = new Map();
    /** @type {Set<string>} */
    this._testCasesLoadingKeys = new Set();
    /** @type {Map<string, string>} */
    this._testCasesErrors = new Map();
    /** @type {Set<string>} */
    this._showInactiveIds = new Set();
    this._editingId = "";
    this._editName = "";
    this._editDescription = "";
    this._editSaving = false;
    this._editError = "";
    this._derivingId = "";
    this._deriveName = "";
    this._deriveFamily = "";
    this._deriveVersion = "";
    this._deriveLocale = "en";
    this._deriveSaving = false;
    this._deriveError = "";
    /** @type {Map<string, Array<{id: string, name: string}>>} */
    this._categoriesByFramework = new Map();
    this._newCategoryCode = "";
    this._newCategoryName = "";
    this._newCategorySaving = false;
    this._newCategoryError = "";
    this._newTestCaseCategoryId = "";
    this._newTestCaseCode = "";
    this._newTestCaseTitle = "";
    this._newTestCaseDescription = "";
    this._newTestCaseSaving = false;
    this._newTestCaseError = "";
    this._editingTestCaseId = "";
    this._editTestCaseTitle = "";
    this._editTestCaseDescription = "";
    this._editTestCaseSaving = false;
    this._editTestCaseError = "";
    this._editingCategoryId = "";
    this._editCategoryName = "";
    this._editCategorySaving = false;
    this._editCategoryError = "";
  }

  async connectedCallback() {
    await super.connectedCallback();
    try {
      const session = await api.getSession();
      this._isAdmin = session.role === "admin";
      if (this._isAdmin) {
        this._bundled = await api.listBundledCatalogues();
      }
    } catch {
      // No session at all: PeartHeaderIdentity's own guard is what redirects to /login.html. A
      // failed GET /frameworks/bundled just leaves the bundled section empty; the file upload form
      // below still works on its own.
    }
    // The list read stays behind both reads above, and that order is load-bearing rather than
    // incidental: _isAdmin gates the import form and every admin-only action in this element, so a
    // table rendered before the session answered is a table an administrator can click before their
    // own buttons exist. Measured, by holding the second GET /auth/session while letting i18n's
    // own through: moved ahead of the session read, this element renders two rows with
    // _isAdmin false, and TestDeleteFrameworkButtonVisibilityOverBrowser loses its Delete button
    // under contention. The read that does not belong on this path is the bundled catalogue one;
    // taking it off is its own task (task THE-LIST-KEEPS-WHAT-IT-HAS-WHILE-IT-REVALIDATES, which
    // measured the inversion this ordering can still produce and left it named rather than traded
    // for a worse one).
    this._load();
  }

  /** @param {import("../api.js").BundledCatalogue} c @returns {string} */
  _bundledKey(c) {
    return `${c.family}|${c.version}|${c.locale}`;
  }

  /** @param {import("../api.js").BundledCatalogue} c */
  async _importBundled(c) {
    this._importingBundledKey = this._bundledKey(c);
    try {
      await api.importBundledCatalogue({ family: c.family, version: c.version, locale: c.locale });
      await this._load();
      this.notify(this.t("common.createdToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    } finally {
      this._importingBundledKey = "";
    }
  }

  /** True while a list read is in flight with nothing on screen to keep, which is the one case a
   * full-width loading indicator is the right thing to show. A list's loading state is about the
   * absence of data, never about the existence of a request (CLAUDE.md, "Estado de carga de lista").
   * @returns {boolean} */
  get _loadingWithNothingToShow() {
    return this._status === "loading" && this._items.length === 0;
  }

  /** True while a list read is in flight over rows that are already rendered. Those rows stay, and
   * the table reports aria-busy rather than being swapped for an indicator: `_status = "loading"` is
   * set synchronously at the top of every `_load`, so a template that showed the indicator on that
   * alone took the table off screen for a whole round trip, every time anything reloaded. A reader
   * saw a flicker; an assertion taken in that window saw the content it had just waited for vanish
   * (task THE-LIST-KEEPS-WHAT-IT-HAS-WHILE-IT-REVALIDATES).
   * @returns {boolean} */
  get _revalidating() {
    return this._status === "loading" && this._items.length > 0;
  }

  /** True when a read failed with nothing on screen to keep, which is the one case the full-width
   * error state is the right thing to show: there is no content for a warning to qualify.
   * @returns {boolean} */
  get _errorWithNothingToShow() {
    return this._status === "error" && this._items.length === 0;
  }

  /** True when a read failed over rows that are already rendered. `_load`'s own catch never clears
   * `_items`, so the rows were always still in hand and only the template hid them: a refresh that
   * did not come back took the whole list off screen and left a sentence in its place.
   *
   * Those rows stay, with a warning above them, and the warning is the part that needs saying out
   * loud. When the failed read followed a write (an import, a delete, a derive), the rows on screen
   * contradict something that just happened: the imported catalogue is missing from them, or the
   * deleted one is still there. Of the three available answers, showing nothing is not usable,
   * showing the old rows silently is the only one that misleads, and showing them under a warning
   * that says the list may be out of date is usable and honest. What the warning cannot do is say
   * which rows are wrong, because a read that failed brought back nothing to compare against
   * (task THE-FAILED-REFRESH-KEEPS-THE-ROWS).
   * @returns {boolean} */
  get _staleAfterFailedRefresh() {
    return this._status === "error" && this._items.length > 0;
  }

  /** True whenever the list has rows, which is the whole of when the table renders. It replaces a
   * disjunction over `_status` that had to grow by one branch for every state able to hold content,
   * and that is the principle rather than a tidying: a full-width state (loading, empty, error) is
   * about the absence of data, so rows in hand always win over it.
   * @returns {boolean} */
  get _hasRows() {
    return this._items.length > 0;
  }

  async _load() {
    this._status = "loading";
    try {
      this._items = await api.collectAllPages(api.listFrameworks());
      this._status = this._items.length === 0 ? "empty" : "ready";
    } catch {
      this._status = "error";
    }
  }

  /** @param {SubmitEvent} event */
  async _submitImport(event) {
    event.preventDefault();
    this._importError = "";
    const form = /** @type {HTMLFormElement} */ (event.target);
    const fileInput = /** @type {HTMLInputElement} */ (form.elements.namedItem("catalogue"));
    const file = fileInput.files?.[0];
    if (!file) return;
    this._importing = true;
    try {
      const text = await file.text();
      await api.importFramework(text);
      form.reset();
      await this._load();
      this.notify(this.t("common.createdToast"));
    } catch (err) {
      this._importError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._importing = false;
    }
  }

  /** @returns {HTMLDialogElement | null} */
  _drawer() {
    return /** @type {HTMLDialogElement | null} */ (this.querySelector("dialog.peart-drawer"));
  }

  /** @returns {import("../api.js").Framework | undefined} */
  _currentFramework() {
    return this._items.find((i) => i.id === this._detailId);
  }

  /** Opens the detail drawer for f and resolves its test cases fresh, every time -- never reused
   * from a previous open, the same rule methodology-list.js's own `_openDetail` follows, so a stale
   * open never shows a different framework's own cases for a beat before the real fetch lands. Also
   * closes any in-flight edit/derive/edit-test-case form from a previous row, so switching rows never
   * leaves last row's form open under a new framework's own metadata -- _editingTestCaseId
   * particularly, since task FRAMEWORKS-RESTYLE-2 moved its own form out of the test case's own
   * table row (scoped to that row by construction) into the drawer body (not scoped to anything on
   * its own), so a stale id surviving to a different framework would render _editTestCaseTitle's own
   * leftover text as if it belonged here.
   * @param {import("../api.js").Framework} f */
  async _openDetail(f) {
    this._editingId = "";
    this._derivingId = "";
    this._editingTestCaseId = "";
    this._detailId = f.id;
    this._drawer()?.showModal();
    await this._loadTestCases(f.id);
  }

  _closeDetail() {
    this._drawer()?.close();
  }

  /** Toggles between the framework's own active-only test cases and every one, active or not
   * (include_inactive=true), so a deactivated test case has somewhere to reappear and be
   * reactivated at all -- otherwise permanent, since ListTestCases alone never surfaces it again.
   * @param {string} frameworkId */
  async _toggleShowInactive(frameworkId) {
    this._showInactiveIds = this._showInactiveIds.has(frameworkId)
      ? new Set([...this._showInactiveIds].filter((id) => id !== frameworkId))
      : new Set([...this._showInactiveIds, frameworkId]);
    await this._loadTestCases(frameworkId);
  }

  /** @param {import("../api.js").TestCase} tc @param {string} frameworkId */
  async _reactivateTestCase(tc, frameworkId) {
    try {
      await api.updateTestCase(tc.id, { title: tc.title, description: tc.description, is_active: true });
      await this._loadTestCases(frameworkId);
      this.notify(this.t("common.updatedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  /** @param {{id: string, name: string}} cat */
  _startEditCategory(cat) {
    this._editingCategoryId = cat.id;
    this._editCategoryName = cat.name;
    this._editCategoryError = "";
  }

  _cancelEditCategory() {
    this._editingCategoryId = "";
  }

  /** @param {SubmitEvent} event @param {string} frameworkId @param {string} categoryId */
  async _submitEditCategory(event, frameworkId, categoryId) {
    event.preventDefault();
    this._editCategoryError = "";
    this._editCategorySaving = true;
    try {
      const cat = await api.updateCategory(categoryId, { name: this._editCategoryName });
      const known = this._categoriesByFramework.get(frameworkId) ?? [];
      this._categoriesByFramework = new Map(this._categoriesByFramework).set(
        frameworkId,
        known.map((k) => (k.id === cat.id ? { id: cat.id, name: cat.name } : k)),
      );
      this._editingCategoryId = "";
      // Renaming a category changes category_name on every test case row that carries it too.
      await this._loadTestCases(frameworkId);
    } catch (err) {
      this._editCategoryError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._editCategorySaving = false;
    }
  }

  /** @param {{id: string, name: string}} cat @param {string} frameworkId */
  async _deleteCategory(cat, frameworkId) {
    if (!window.confirm(this.t("frameworks.deleteCategoryConfirm"))) return;
    try {
      await api.deleteCategory(cat.id);
      const known = this._categoriesByFramework.get(frameworkId) ?? [];
      this._categoriesByFramework = new Map(this._categoriesByFramework).set(
        frameworkId,
        known.filter((k) => k.id !== cat.id),
      );
      this.notify(this.t("common.removedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  /** Fetches (or re-fetches) frameworkId's own test cases -- every one, active or not, when
   * _showInactiveIds has it toggled on -- and derives its category options from them -- see this
   * file's own doc comment on why there is no dedicated list-categories call.
   * @param {string} frameworkId */
  async _loadTestCases(frameworkId) {
    // The framework and the question asked about it, read before the await and compared after it.
    // The framework alone is not the key: expanding already loads the active-only list, so ticking
    // "show inactive" right after puts two reads of the SAME framework in flight asking different
    // questions, and the active-only one landing last empties a table whose box says it is showing
    // inactive -- which reads as "there is no inactive test case here", the one conclusion that
    // leaves a deactivated case unreachable for good (_toggleShowInactive's own comment, task
    // THE-ANSWER-IS-DROPPED-WHEN-NOBODY-ASKED-ANY-MORE, step 2c).
    const includeInactive = this._showInactiveIds.has(frameworkId);
    const key = `${frameworkId}|${includeInactive}`;
    // The indicator is marked by that same key, not by the framework id, and the reason is the
    // guard below. Two reads of the same framework asking different questions are both in flight
    // after a quick second toggle; the first to land is discarded by the guard, correctly, and its
    // finally then released whatever the indicator was keyed on. Keyed on the id, that released
    // the mark for the question still in flight, and the spinner vanished over a table still
    // showing the previous answer -- a tell that something is loading, removed at exactly the
    // moment it was still true. Keyed on the question, a stale finally releases the stale key and
    // the current one keeps its mark until its own read lands.
    //
    // A nesting counter was the other way to stop the early release, and it is the wrong one: it
    // would count how many reads are open rather than ask whether this question is answered, so
    // it would also hold the spinner up while the only read left in flight is one whose answer
    // the guard is going to throw away.
    this._testCasesLoadingKeys = new Set([...this._testCasesLoadingKeys, key]);
    try {
      const filters = includeInactive ? { include_inactive: true } : undefined;
      const cases = await api.collectAllPages(api.listTestCases(frameworkId, filters));
      if (key !== `${frameworkId}|${this._showInactiveIds.has(frameworkId)}`) return;
      this._testCasesByFramework = new Map(this._testCasesByFramework).set(frameworkId, cases);
      /** @type {Map<string, string>} */
      const byId = new Map();
      for (const c of cases) byId.set(c.category_id, c.category_name);
      const derived = [...byId.entries()].map(([id, name]) => ({ id, name }));
      // A category this session already created (via _submitNewCategory) but that still has no
      // test case of its own would otherwise vanish from the dropdown on the next reload -- keep
      // it merged in rather than let a fresh fetch silently drop it.
      const known = this._categoriesByFramework.get(frameworkId) ?? [];
      for (const cat of known) {
        if (!derived.some((d) => d.id === cat.id)) derived.push(cat);
      }
      this._categoriesByFramework = new Map(this._categoriesByFramework).set(frameworkId, derived);
      this._testCasesErrors = new Map([...this._testCasesErrors].filter(([id]) => id !== frameworkId));
    } catch (err) {
      if (key !== `${frameworkId}|${this._showInactiveIds.has(frameworkId)}`) return;
      const message = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
      this._testCasesErrors = new Map(this._testCasesErrors).set(frameworkId, message);
    } finally {
      this._testCasesLoadingKeys = new Set([...this._testCasesLoadingKeys].filter((k) => k !== key));
    }
  }

  /** @param {SubmitEvent} event @param {string} frameworkId */
  async _submitNewCategory(event, frameworkId) {
    event.preventDefault();
    this._newCategoryError = "";
    this._newCategorySaving = true;
    try {
      const cat = await api.createCategory(frameworkId, { code: this._newCategoryCode, name: this._newCategoryName });
      const known = this._categoriesByFramework.get(frameworkId) ?? [];
      this._categoriesByFramework = new Map(this._categoriesByFramework).set(frameworkId, [
        ...known,
        { id: cat.id, name: cat.name },
      ]);
      this._newCategoryCode = "";
      this._newCategoryName = "";
      this.notify(this.t("common.createdToast"));
    } catch (err) {
      this._newCategoryError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._newCategorySaving = false;
    }
  }

  /** @param {SubmitEvent} event @param {string} frameworkId */
  async _submitNewTestCase(event, frameworkId) {
    event.preventDefault();
    this._newTestCaseError = "";
    this._newTestCaseSaving = true;
    try {
      await api.createTestCase(frameworkId, {
        category_id: this._newTestCaseCategoryId, code: this._newTestCaseCode,
        title: this._newTestCaseTitle, description: this._newTestCaseDescription,
      });
      this._newTestCaseCode = "";
      this._newTestCaseTitle = "";
      this._newTestCaseDescription = "";
      await this._loadTestCases(frameworkId);
    } catch (err) {
      this._newTestCaseError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._newTestCaseSaving = false;
    }
  }

  /** @param {import("../api.js").TestCase} tc */
  _startEditTestCase(tc) {
    this._editingId = "";
    this._derivingId = "";
    this._editingTestCaseId = tc.id;
    this._editTestCaseTitle = tc.title;
    this._editTestCaseDescription = tc.description ?? "";
    this._editTestCaseError = "";
  }

  _cancelEditTestCase() {
    this._editingTestCaseId = "";
  }

  /** @param {SubmitEvent} event @param {string} frameworkId @param {string} testCaseId */
  async _submitEditTestCase(event, frameworkId, testCaseId) {
    event.preventDefault();
    this._editTestCaseError = "";
    this._editTestCaseSaving = true;
    try {
      await api.updateTestCase(testCaseId, {
        title: this._editTestCaseTitle, description: this._editTestCaseDescription, is_active: true,
      });
      this._editingTestCaseId = "";
      await this._loadTestCases(frameworkId);
    } catch (err) {
      this._editTestCaseError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._editTestCaseSaving = false;
    }
  }

  /** @param {import("../api.js").TestCase} tc @param {string} frameworkId */
  async _deactivateTestCase(tc, frameworkId) {
    if (!window.confirm(this.t("frameworks.deactivateTestCaseConfirm"))) return;
    try {
      await api.updateTestCase(tc.id, { title: tc.title, description: tc.description, is_active: false });
      await this._loadTestCases(frameworkId);
      this.notify(this.t("common.updatedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  /** @param {import("../api.js").Framework} f */
  _startEdit(f) {
    this._derivingId = "";
    this._editingTestCaseId = "";
    this._editingId = f.id;
    this._editName = f.name;
    this._editDescription = f.description ?? "";
    this._editError = "";
  }

  _cancelEdit() {
    this._editingId = "";
  }

  /** @param {SubmitEvent} event @param {string} frameworkId */
  async _submitEdit(event, frameworkId) {
    event.preventDefault();
    this._editError = "";
    this._editSaving = true;
    try {
      await api.updateFramework(frameworkId, { name: this._editName, description: this._editDescription });
      this._editingId = "";
      await this._load();
    } catch (err) {
      this._editError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._editSaving = false;
    }
  }

  /** @param {import("../api.js").Framework} f */
  _startDerive(f) {
    this._editingId = "";
    this._editingTestCaseId = "";
    this._derivingId = f.id;
    this._deriveName = `${f.name} (${this.t("frameworks.deriveCopySuffix")})`;
    this._deriveFamily = "";
    this._deriveVersion = f.version;
    this._deriveLocale = f.locale;
    this._deriveError = "";
  }

  _cancelDerive() {
    this._derivingId = "";
  }

  /** @param {SubmitEvent} event @param {string} frameworkId */
  async _submitDerive(event, frameworkId) {
    event.preventDefault();
    this._deriveError = "";
    this._deriveSaving = true;
    try {
      await api.deriveFramework(frameworkId, {
        name: this._deriveName, family: this._deriveFamily,
        version: this._deriveVersion, locale: this._deriveLocale,
      });
      this._derivingId = "";
      await this._load();
    } catch (err) {
      this._deriveError = api.apiErrorMessage(err, this.t("common.unexpectedFailure"));
    } finally {
      this._deriveSaving = false;
    }
  }

  /** Deletes a derived framework from the detail drawer's own footer (task FRAMEWORK-DELETE). The
   * button that calls this is only ever shown for f.derived_from_id && this._isAdmin && !f.is_adopted
   * (_renderDetailDrawer, below), but the store's own guards -- not derived, adopted, or a test case
   * already covered by an engagement -- are the real defense; a covered derived framework has no flag
   * this list's own DTO carries, so the button can still appear for one, and store.ErrFrameworkCovered
   * arrives as a 409 whose own detail names the reason, surfaced here the same way
   * store.ErrMethodologyInUse already is for methodology-list.js's own _delete.
   * @param {import("../api.js").Framework} f */
  async _deleteFramework(f) {
    if (!window.confirm(this.t("frameworks.deleteConfirm"))) return;
    try {
      await api.deleteFramework(f.id);
      this._closeDetail();
      await this._load();
      this.notify(this.t("common.removedToast"));
    } catch (err) {
      this.notify(api.apiErrorMessage(err, this.t("common.unexpectedFailure")), "error");
    }
  }

  render() {
    return html`
      ${this._isAdmin && this._bundled.length > 0 ? this._renderBundled() : ""}
      ${this._isAdmin ? this._renderImportForm() : ""}
      ${this._renderDetailDrawer()}
      ${this._loadingWithNothingToShow
        ? html`<peart-list-state state="loading" message=${this.t("frameworks.loading")}></peart-list-state>`
        : ""}
      ${this._errorWithNothingToShow
        ? html`<peart-list-state
            state="error"
            message=${this.t("frameworks.loadError")}
            @peart-retry=${this._load}
          ></peart-list-state>`
        : ""}
      ${this._status === "empty"
        ? html`<peart-list-state state="empty" message=${this.t("frameworks.empty")}></peart-list-state>`
        : ""}
      ${this._staleAfterFailedRefresh ? this._renderStaleNotice() : ""}
      ${this._hasRows ? this._renderTable() : ""}
    `;
  }

  _renderBundled() {
    return html`
      <h3>${this.t("frameworks.bundledHeading")}</h3>
      <p>${this.t("frameworks.bundledIntro")}</p>
      <table class="peart-table">
        <thead>
          <tr>
            <th>${this.t("frameworks.nameLabel")}</th>
            <th>${this.t("frameworks.versionLabel")}</th>
            <th>${this.t("frameworks.licenseLabel")}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          ${this._bundled.map(
            (c) => html`
              <tr>
                <td>${c.name}</td>
                <td>${c.version}</td>
                <td>${c.license || "—"}</td>
                <td>
                  <button
                    class="peart-button peart-button--secondary" type="button"
                    ?disabled=${this._importingBundledKey === this._bundledKey(c)}
                    @click=${() => this._importBundled(c)}
                  >
                    ${this.t("frameworks.importBundledButton")}
                  </button>
                </td>
              </tr>
            `,
          )}
        </tbody>
      </table>
    `;
  }

  _renderImportForm() {
    return html`
      <form @submit=${this._submitImport}>
        <h3>${this.t("frameworks.importHeading")}</h3>
        ${this.formError(this._importError)}
        <div class="peart-field">
          <label for="framework-file">${this.t("frameworks.fileLabel")}</label>
          <input id="framework-file" name="catalogue" type="file" accept=".yaml,.yml" required>
        </div>
        <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._importing}>
          ${this.t("frameworks.importButton")}
        </button>
      </form>
    `;
  }

  /** The warning that rides above rows a failed refresh left on screen. role="alert" and not colour
   * alone, the same role list-state.js's own error state already carries, so the contradiction is
   * announced rather than merely visible; the table below points at this sentence with
   * aria-describedby, so a reader who reaches the rows later still finds out they may be stale,
   * after the alert has been announced and forgotten.
   *
   * The retry is bound to the same `_load` the full-width error state binds, not to a second
   * handler: two paths to one action are two places to diverge. */
  _renderStaleNotice() {
    return html`
      <div class="peart-stale-notice" role="alert">
        <p id="framework-stale-notice">${this.t("frameworks.refreshFailedStale")}</p>
        <button type="button" class="peart-button peart-button--secondary" @click=${this._load}>
          ${this.t("listState.retry")}
        </button>
      </div>
    `;
  }

  _renderTable() {
    return html`
      <table
        class="peart-table peart-table--card"
        aria-busy=${this._revalidating ? "true" : "false"}
        aria-describedby=${this._staleAfterFailedRefresh ? "framework-stale-notice" : nothing}
      >
        <thead>
          <tr>
            <th>${this.t("frameworks.nameLabel")}</th>
            <th>${this.t("frameworks.versionLabel")}</th>
            <th></th>
            <th>${this.t("frameworks.testCaseCountLabel")}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          ${this._items.map((f) => this._renderRow(f))}
        </tbody>
      </table>
    `;
  }

  /** @param {import("../api.js").Framework} f */
  _renderRow(f) {
    return html`
      <tr>
        <td>${f.name}</td>
        <td>${f.version}</td>
        <td>${this._renderBadges(f)}</td>
        <td>${f.test_case_count}</td>
        <td>
          <button class="peart-button peart-button--secondary" type="button" @click=${() => this._openDetail(f)}>
            ${this.t("common.view")}
          </button>
        </td>
      </tr>
    `;
  }

  /** Up to four provenance badges, computed from fields the list DTO already carries -- no extra
   * request. Adopted is the only one not muted: it is also the one that actually gates the Edit
   * button and every content-mutating form below, so it earns the visual weight the others do not.
   * @param {import("../api.js").Framework} f */
  _renderBadges(f) {
    const badges = [];
    if (f.derived_from_id) {
      badges.push({ label: this.t("frameworks.derivedBadge"), muted: true });
    } else if (f.is_seed) {
      badges.push({ label: this.t("frameworks.builtInBadge"), muted: true });
    }
    if (f.is_adopted) badges.push({ label: this.t("frameworks.adoptedBadge"), muted: false });
    if (!f.is_active) badges.push({ label: this.t("frameworks.inactiveLabel"), muted: true });
    if (badges.length === 0) return "";
    return html`
      <div class="peart-row-badges">
        ${badges.map(
          (b) => html`<span class="peart-role-badge ${b.muted ? "peart-role-badge--muted" : ""}">${b.label}</span>`,
        )}
      </div>
    `;
  }

  _renderDetailDrawer() {
    const f = this._currentFramework();
    const heading = f?.name ?? this.t("frameworks.detailHeading");
    return html`
      <dialog class="peart-drawer peart-drawer--wide" aria-labelledby="framework-detail-title">
        <header class="peart-drawer-head">
          <h2 id="framework-detail-title">${heading}</h2>
          <button
            class="peart-drawer-close" type="button" aria-label=${this.t("common.close")}
            @click=${this._closeDetail}
          >&times;</button>
        </header>
        <div class="peart-drawer-body">${f ? this._renderDetailBody(f) : ""}</div>
        <footer class="peart-drawer-foot">
          ${f && this._isAdmin && !f.is_adopted
            ? html`
                <button class="peart-button peart-button--secondary" type="button" @click=${() => this._startEdit(f)}>
                  ${this.t("common.edit")}
                </button>
              `
            : ""}
          ${f && this._isAdmin
            ? html`
                <button
                  class="peart-button peart-button--secondary" type="button" @click=${() => this._startDerive(f)}
                >
                  ${this.t("frameworks.deriveButton")}
                </button>
              `
            : ""}
          ${f && f.derived_from_id && this._isAdmin && !f.is_adopted
            ? html`
                <button
                  class="peart-button peart-button--danger" type="button" @click=${() => this._deleteFramework(f)}
                >
                  ${this.t("frameworks.deleteButton")}
                </button>
              `
            : ""}
          <button class="peart-button peart-button--secondary" type="button" @click=${this._closeDetail}>
            ${this.t("common.close")}
          </button>
        </footer>
      </dialog>
    `;
  }

  /** @param {import("../api.js").Framework} f */
  _renderDetailBody(f) {
    const canEditContent = this._isAdmin && !f.is_adopted;
    return html`
      ${this._renderMetadata(f)}
      ${this._editingId === f.id ? this._renderEditForm(f) : ""}
      ${this._derivingId === f.id ? this._renderDeriveForm(f) : ""}
      ${canEditContent
        ? html`
            <label class="peart-filter-check">
              <input
                type="checkbox"
                .checked=${this._showInactiveIds.has(f.id)}
                @change=${() => this._toggleShowInactive(f.id)}
              >
              ${this.t("frameworks.showInactiveTestCasesLabel")}
            </label>
          `
        : ""}
      ${this._testCasesLoadingKeys.has(`${f.id}|${this._showInactiveIds.has(f.id)}`)
        ? html`<p data-loading="test-cases">${this.t("frameworks.testCasesLoading")}</p>`
        : this._testCasesErrors.has(f.id)
        ? html`<p class="peart-field-error">${this._testCasesErrors.get(f.id)}</p>`
        : this._renderTestCasesTable(f, this._testCasesByFramework.get(f.id) ?? [])}
      ${this._editingTestCaseId ? this._renderEditTestCaseForm(f.id) : ""}
      ${canEditContent ? this._renderCategoriesList(f.id) : ""}
      ${canEditContent ? this._renderNewCategoryForm(f.id) : ""}
      ${canEditContent ? this._renderNewTestCaseForm(f.id) : ""}
    `;
  }

  /** @param {import("../api.js").Framework} f */
  _renderMetadata(f) {
    const href = f.source_url ? safeHref(f.source_url) : "";
    return html`
      <dl class="peart-finding-content">
        <dt>${this.t("frameworks.versionLabel")}</dt>
        <dd>${f.version}</dd>
        <dt>${this.t("frameworks.familyLabel")}</dt>
        <dd>${f.family}</dd>
        <dt>${this.t("frameworks.localeLabel")}</dt>
        <dd>${f.locale}</dd>
        ${f.description
          ? html`
              <dt>${this.t("field.description")}</dt>
              <dd>${f.description}</dd>
            `
          : ""}
        ${f.source_url
          ? html`
              <dt>${this.t("frameworks.sourceUrlLabel")}</dt>
              <dd>
                ${href
                  ? html`<a href=${href} target="_blank" rel="noopener noreferrer">${f.source_url}</a>`
                  : f.source_url}
              </dd>
            `
          : ""}
      </dl>
    `;
  }

  /** @param {import("../api.js").Framework} f */
  _renderEditForm(f) {
    return html`
      <form class="peart-finding-form" @submit=${(/** @type {SubmitEvent} */ e) => this._submitEdit(e, f.id)}>
        <h4 class="peart-drawer-section-head peart-field--wide">${this.t("frameworks.editHeading")}</h4>
        ${this.formError(this._editError, "peart-field--wide")}
        <div class="peart-field">
          <label for="framework-edit-name">${this.t("frameworks.nameLabel")}</label>
          <input
            id="framework-edit-name" name="name" type="text" required
            .value=${this._editName}
            @input=${(/** @type {InputEvent} */ e) => {
              this._editName = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <div class="peart-field">
          <label for="framework-edit-description">${this.t("field.description")}</label>
          <input
            id="framework-edit-description" name="description" type="text"
            .value=${this._editDescription}
            @input=${(/** @type {InputEvent} */ e) => {
              this._editDescription = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <div class="peart-field--wide">
          <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._editSaving}>
            ${this.t("common.save")}
          </button>
          <button class="peart-button peart-button--secondary" type="button" @click=${this._cancelEdit}>
            ${this.t("common.dismiss")}
          </button>
        </div>
      </form>
    `;
  }

  /** @param {import("../api.js").Framework} f */
  _renderDeriveForm(f) {
    return html`
      <form
        class="peart-finding-form peart-form-2col"
        @submit=${(/** @type {SubmitEvent} */ e) => this._submitDerive(e, f.id)}
      >
        <h4 class="peart-drawer-section-head peart-field--wide">${this.t("frameworks.deriveHeading")}</h4>
        <p class="peart-field--wide">${this.t("frameworks.deriveIntro")}</p>
        ${this.formError(this._deriveError, "peart-field--wide")}
        <div class="peart-field">
          <label for="framework-derive-name">${this.t("frameworks.nameLabel")}</label>
          <input
            id="framework-derive-name" name="name" type="text" required
            .value=${this._deriveName}
            @input=${(/** @type {InputEvent} */ e) => {
              this._deriveName = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <div class="peart-field">
          <label for="framework-derive-family">${this.t("frameworks.familyLabel")}</label>
          <input
            id="framework-derive-family" name="family" type="text" required
            .value=${this._deriveFamily}
            @input=${(/** @type {InputEvent} */ e) => {
              this._deriveFamily = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <div class="peart-field">
          <label for="framework-derive-version">${this.t("frameworks.versionLabel")}</label>
          <input
            id="framework-derive-version" name="version" type="text" required
            .value=${this._deriveVersion}
            @input=${(/** @type {InputEvent} */ e) => {
              this._deriveVersion = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <div class="peart-field">
          <label for="framework-derive-locale">${this.t("frameworks.localeLabel")}</label>
          <input
            id="framework-derive-locale" name="locale" type="text" required
            .value=${this._deriveLocale}
            @input=${(/** @type {InputEvent} */ e) => {
              this._deriveLocale = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <div class="peart-field--wide">
          <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._deriveSaving}>
            ${this.t("frameworks.deriveButton")}
          </button>
          <button class="peart-button peart-button--secondary" type="button" @click=${this._cancelDerive}>
            ${this.t("common.dismiss")}
          </button>
        </div>
      </form>
    `;
  }

  /** @param {string} frameworkId */
  _renderCategoriesList(frameworkId) {
    const categories = this._categoriesByFramework.get(frameworkId) ?? [];
    if (categories.length === 0) return "";
    return html`
      <h4>${this.t("frameworks.categoriesHeading")}</h4>
      <ul class="peart-framework-categories-list">
        ${categories.map(
          (cat) =>
            this._editingCategoryId === cat.id
              ? html`
                  <li>
                    <form @submit=${(/** @type {SubmitEvent} */ e) => this._submitEditCategory(e, frameworkId, cat.id)}>
                      ${this.formError(this._editCategoryError)}
                      <input
                        type="text" required
                        .value=${this._editCategoryName}
                        @input=${(/** @type {InputEvent} */ e) => {
                          this._editCategoryName = /** @type {HTMLInputElement} */ (e.target).value;
                        }}
                      >
                      <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._editCategorySaving}>
                        ${this.t("common.save")}
                      </button>
                      <button class="peart-button peart-button--secondary" type="button" @click=${this._cancelEditCategory}>
                        ${this.t("common.dismiss")}
                      </button>
                    </form>
                  </li>
                `
              : html`
                  <li>
                    ${cat.name}
                    <button
                      class="peart-button peart-button--secondary" type="button"
                      @click=${() => this._startEditCategory(cat)}
                    >
                      ${this.t("common.edit")}
                    </button>
                    <button
                      class="peart-button peart-button--danger" type="button"
                      @click=${() => this._deleteCategory(cat, frameworkId)}
                    >
                      ${this.t("frameworks.deleteCategoryButton")}
                    </button>
                  </li>
                `,
        )}
      </ul>
    `;
  }

  /** @param {import("../api.js").Framework} f @param {import("../api.js").TestCase[]} cases */
  _renderTestCasesTable(f, cases) {
    const canEditContent = this._isAdmin && !f.is_adopted;
    return html`
      <table class="peart-table">
        <thead>
          <tr>
            <th>${this.t("frameworks.testCaseCodeLabel")}</th>
            <th>${this.t("frameworks.testCaseCategoryLabel")}</th>
            <th>${this.t("field.title")}</th>
            ${canEditContent ? html`<th></th>` : ""}
          </tr>
        </thead>
        <tbody>
          ${cases.map(
            (c) => html`
              <tr class=${c.is_active ? "" : "peart-row--inactive"}>
                <td>${c.code}</td>
                <td>${c.category_name}</td>
                <td>${c.title}${c.is_active ? "" : ` (${this.t("frameworks.inactiveLabel")})`}</td>
                ${canEditContent
                  ? html`
                      <td>
                        ${c.is_active
                          ? html`
                              <button
                                class="peart-button peart-button--secondary" type="button"
                                @click=${() => this._startEditTestCase(c)}
                              >
                                ${this.t("common.edit")}
                              </button>
                              <button
                                class="peart-button peart-button--secondary" type="button"
                                @click=${() => this._deactivateTestCase(c, f.id)}
                              >
                                ${this.t("frameworks.deactivateTestCaseButton")}
                              </button>
                            `
                          : html`
                              <button
                                class="peart-button peart-button--secondary" type="button"
                                @click=${() => this._reactivateTestCase(c, f.id)}
                              >
                                ${this.t("frameworks.reactivateTestCaseButton")}
                              </button>
                            `}
                      </td>
                    `
                  : ""}
              </tr>
            `,
          )}
        </tbody>
      </table>
    `;
  }

  /** Task FRAMEWORKS-RESTYLE-2: no longer a `<tr><td colspan>` inside _renderTestCasesTable's own
   * `<tbody>` (phase 1's own explicit structural compromise) -- a house form section in the drawer
   * body instead, the same place _renderEditForm/_renderDeriveForm already render theirs.
   * _editingTestCaseId alone (not a TestCase, unlike the row version this replaces) is enough: it is
   * the same id _startEditTestCase already copied every editable field off of into
   * _editTestCaseTitle/_editTestCaseDescription, which this form binds directly.
   * @param {string} frameworkId */
  _renderEditTestCaseForm(frameworkId) {
    return html`
      <form
        class="peart-finding-form"
        @submit=${(/** @type {SubmitEvent} */ e) => this._submitEditTestCase(e, frameworkId, this._editingTestCaseId)}
      >
        <h4 class="peart-drawer-section-head peart-field--wide">${this.t("frameworks.editTestCaseHeading")}</h4>
        ${this.formError(this._editTestCaseError, "peart-field--wide")}
        <div class="peart-field">
          <label for="test-case-edit-title">${this.t("field.title")}</label>
          <input
            id="test-case-edit-title" name="title" type="text" required
            .value=${this._editTestCaseTitle}
            @input=${(/** @type {InputEvent} */ e) => {
              this._editTestCaseTitle = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <div class="peart-field">
          <label for="test-case-edit-description">${this.t("field.description")}</label>
          <input
            id="test-case-edit-description" name="description" type="text"
            .value=${this._editTestCaseDescription}
            @input=${(/** @type {InputEvent} */ e) => {
              this._editTestCaseDescription = /** @type {HTMLInputElement} */ (e.target).value;
            }}
          >
        </div>
        <div class="peart-field--wide">
          <button class="peart-button peart-button--primary" type="submit" ?disabled=${this._editTestCaseSaving}>
            ${this.t("common.save")}
          </button>
          <button class="peart-button peart-button--secondary" type="button" @click=${this._cancelEditTestCase}>
            ${this.t("common.dismiss")}
          </button>
        </div>
      </form>
    `;
  }

  /** @param {string} frameworkId */
  _renderNewCategoryForm(frameworkId) {
    return html`
      <form class="peart-finding-form" @submit=${(/** @type {SubmitEvent} */ e) => this._submitNewCategory(e, frameworkId)}>
        <h4 class="peart-drawer-section-head peart-field--wide">${this.t("frameworks.newCategoryHeading")}</h4>
        ${this.formError(this._newCategoryError, "peart-field--wide")}
        <div class="peart-field">
          <label for="new-category-code">${this.t("frameworks.categoryCodeLabel")}</label>
          <input
            id="new-category-code" name="code" type="text" required
            .value=${this._newCategoryCode}
            @input=${(/** @type {InputEvent} */ e) => { this._newCategoryCode = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <div class="peart-field">
          <label for="new-category-name">${this.t("frameworks.testCaseCategoryLabel")}</label>
          <input
            id="new-category-name" name="name" type="text" required
            .value=${this._newCategoryName}
            @input=${(/** @type {InputEvent} */ e) => { this._newCategoryName = /** @type {HTMLInputElement} */ (e.target).value; }}
          >
        </div>
        <div class="peart-field--wide">
          <button class="peart-button peart-button--secondary" type="submit" ?disabled=${this._newCategorySaving}>
            ${this.t("frameworks.newCategoryButton")}
          </button>
        </div>
      </form>
    `;
  }

  /** @param {string} frameworkId */
  _renderNewTestCaseForm(frameworkId) {
    const categories = this._categoriesByFramework.get(frameworkId) ?? [];
    return html`
      <form class="peart-finding-form" @submit=${(/** @type {SubmitEvent} */ e) => this._submitNewTestCase(e, frameworkId)}>
        <h4 class="peart-drawer-section-head peart-field--wide">
          ${this.t("frameworks.newTestCaseHeading")}
          ${categories.length === 0
            ? html`<span class="peart-field-hint-icon peart-field-hint-icon--warning" title=${this.t("frameworks.newTestCaseNoCategoryHint")}>?</span>`
            : ""}
        </h4>
        ${this.formError(this._newTestCaseError, "peart-field--wide")}
        ${categories.length === 0
          ? ""
          : html`
              <div class="peart-field">
                <label for="new-test-case-category">${this.t("frameworks.testCaseCategoryLabel")}</label>
                <select
                  id="new-test-case-category" name="category_id" required
                  @change=${(/** @type {Event} */ e) => {
                    this._newTestCaseCategoryId = /** @type {HTMLSelectElement} */ (e.target).value;
                  }}
                >
                  <option value="" ?selected=${this._newTestCaseCategoryId === ""}></option>
                  ${categories.map(
                    (cat) => html`<option value=${cat.id} ?selected=${cat.id === this._newTestCaseCategoryId}>${cat.name}</option>`,
                  )}
                </select>
              </div>
              <div class="peart-field">
                <label for="new-test-case-code">${this.t("frameworks.testCaseCodeLabel")}</label>
                <input
                  id="new-test-case-code" name="code" type="text" required
                  .value=${this._newTestCaseCode}
                  @input=${(/** @type {InputEvent} */ e) => { this._newTestCaseCode = /** @type {HTMLInputElement} */ (e.target).value; }}
                >
              </div>
              <div class="peart-field">
                <label for="new-test-case-title">${this.t("field.title")}</label>
                <input
                  id="new-test-case-title" name="title" type="text" required
                  .value=${this._newTestCaseTitle}
                  @input=${(/** @type {InputEvent} */ e) => { this._newTestCaseTitle = /** @type {HTMLInputElement} */ (e.target).value; }}
                >
              </div>
              <div class="peart-field">
                <label for="new-test-case-description">${this.t("field.description")}</label>
                <input
                  id="new-test-case-description" name="description" type="text"
                  .value=${this._newTestCaseDescription}
                  @input=${(/** @type {InputEvent} */ e) => {
                    this._newTestCaseDescription = /** @type {HTMLInputElement} */ (e.target).value;
                  }}
                >
              </div>
              <div class="peart-field--wide">
                <button class="peart-button peart-button--secondary" type="submit" ?disabled=${this._newTestCaseSaving}>
                  ${this.t("frameworks.newTestCaseButton")}
                </button>
              </div>
            `}
      </form>
    `;
  }
}
customElements.define("peart-framework-list", PeartFrameworkList);
