// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { t } from "./i18n.js";

/**
 * PEART internal API client (api/openapi.yaml). Every page under web/ that needs server data goes
 * through this module and nothing else: the file's own doc comment there says the interface
 * consumes this API exclusively, which is the only practical guarantee that the contract is
 * complete. If a page needs data no function here can produce, the fix is a new endpoint in
 * api/openapi.yaml and a new function here, never a bespoke fetch() call from inside a page.
 *
 * Three cross-cutting concerns are handled once, in fetchRaw and buildApiError below, and nowhere
 * else in this file: every problem+json error response becomes the same ApiError shape, every
 * state-changing request carries the CSRF header, and every cursor-paginated list is an async
 * generator that fetches pages internally so a page component never reads or constructs a cursor.
 * The low-level request/fetchRaw/paginate helpers are deliberately not exported: exporting a
 * generic "call this arbitrary path" escape hatch would let a page reach an endpoint this module
 * has no named function for, exactly the private shortcut the module doc comment above rules out.
 */

const BASE_PATH = "/api/v1";

// Must match internal/httpapi/middleware.go's csrfCookieName and csrfHeaderName exactly: this is
// the browser-side half of the same double-submit check, not a second, independent mechanism.
const CSRF_COOKIE_NAME = "peart_csrf";
const CSRF_HEADER_NAME = "X-CSRF-Token";

// ---------------------------------------------------------------------------------------------
// Errors
// ---------------------------------------------------------------------------------------------

/**
 * @typedef {Object} FieldError
 * @property {string} [field]
 * @property {string} [code]
 * @property {string} [message]
 */

/**
 * @typedef {Object} Problem RFC 9457 problem detail: this API's single error shape.
 * @property {string} [type]
 * @property {string} [title]
 * @property {number} status
 * @property {string} [detail] Never leaks a file path, version or other internal detail.
 * @property {string} [instance]
 * @property {FieldError[]} [errors] Field level detail for a validation failure.
 */

/**
 * ApiError is the one shape every rejected call from this module throws, whether the server sent a
 * well-formed application/problem+json body or the response could not be parsed as one at all (a
 * proxy error page, a dropped connection mid-response). A page only ever needs to handle this one
 * type, never a per-endpoint error shape.
 */
export class ApiError extends Error {
  /** @param {Problem} problem */
  constructor(problem) {
    super(problem.detail || problem.title || `Request failed with status ${problem.status}`);
    this.name = "ApiError";
    this.status = problem.status;
    this.type = problem.type ?? "";
    this.title = problem.title ?? "";
    this.detail = problem.detail ?? "";
    this.instance = problem.instance ?? "";
    this.errors = problem.errors ?? [];
    // Some routes extend Problem with fields of their own (api/openapi.yaml's FindingLockConflict,
    // an allOf over Problem, is the first: holder_display_name and holder_since). Copying every
    // property the server actually sent, not just the five named above, means a caller that knows a
    // specific route's extended shape can read it straight off the thrown error without this class
    // having to name every extension in advance.
    for (const [key, value] of Object.entries(problem)) {
      if (!(key in this)) {
        this[key] = value;
      }
    }
  }
}

/**
 * apiErrorMessage picks the most specific text a failed call carries, for a component that just
 * wants one string to show the caller. err.errors[0].message, when present, is that specific text
 * -- internal/httpapi/problem.go's own ValidationFailed(detail, errors) always passes the same
 * literal "validation failed" as detail across every one of its ~56 call sites in this codebase,
 * with the actual reason ("cannot remove the last active administrator", "framework is adopted by
 * an engagement and is immutable", and so on) only in errors[]. Reading err.detail || err.title
 * instead, the way most callers here did before this existed, showed that same generic phrase
 * verbatim to a pentester no matter which of those 56 sites actually failed. Falls back to
 * err.detail || err.title for a non-validation ApiError (409 conflicts, 404s, ...), where detail
 * already carries the real reason, and to the caller's own fallback for anything that is not even
 * an ApiError -- a network failure, a thrown non-Error value.
 * @param {unknown} err @param {string} fallback @returns {string}
 */
export function apiErrorMessage(err, fallback) {
  if (err instanceof ApiError) {
    if (err.errors.length > 0 && err.errors[0].message) {
      return err.errors[0].message;
    }
    const key = PROBLEM_TYPE_KEYS[err.type];
    const translated = key ? t(key) : "";
    if (translated) {
      return translated;
    }
    return err.detail || err.title || fallback;
  }
  return fallback;
}

/**
 * PROBLEM_TYPE_KEYS translates a refusal the interface meets into the interface's own language,
 * chosen by the Problem's stable type rather than by matching its English prose (task
 * THE-ADMIN-PAGE-REFUSES-BEFORE-IT-OFFERS).
 *
 * The server keeps answering in English, deliberately: the API is a contract, read by clients this
 * product does not write, and a localised `detail` would make one refusal arrive differently
 * depending on who asked. `type` is the identifier that does not move, so it is what this reads.
 * Before it, a pentester who reached an administrator-only action read "this role cannot access
 * this route" in the middle of a Portuguese screen.
 *
 * Mapping a new type costs one entry here and one line in each catalogue, which i18n-check keeps in
 * step between en and pt-BR. A type absent from this map, or present with a key no catalogue
 * defines (t returns "" and logs it), falls through to the server's own detail: the English
 * sentence is a worse message than a translated one and a much better one than none.
 *
 * Field errors still win over all of this, above: a message naming which field to fix says more
 * than any sentence about the class of refusal.
 *
 * @type {Record<string, string>}
 */
const PROBLEM_TYPE_KEYS = {
  "urn:peart:problem:forbidden": "problem.forbidden",
};

/**
 * buildApiError is the one place a failed response becomes an ApiError, called from fetchRaw alone.
 * @param {Response} res
 * @returns {Promise<ApiError>}
 */
async function buildApiError(res) {
  const contentType = res.headers.get("Content-Type") ?? "";
  if (contentType.includes("json")) {
    try {
      const problem = await res.json();
      return new ApiError({ ...problem, status: problem.status ?? res.status });
    } catch {
      // Body claimed to be JSON but was not: fall through to the generic error below.
    }
  }
  return new ApiError({ status: res.status, title: res.statusText });
}

// ---------------------------------------------------------------------------------------------
// Request core
// ---------------------------------------------------------------------------------------------

/** seg encodes one path segment, so an id containing a slash or other reserved byte cannot bend
 * the route it is placed into -- ids are server generated, but this stays correct regardless. */
function seg(value) {
  return encodeURIComponent(String(value));
}

/** isSafeMethod mirrors internal/httpapi/middleware.go's own isSafeMethod: only these three never
 * change state, so only these three skip the CSRF header. */
function isSafeMethod(method) {
  return method === "GET" || method === "HEAD" || method === "OPTIONS";
}

/** readCookie reads name's value out of document.cookie, or null if absent. */
function readCookie(name) {
  const prefix = name + "=";
  for (const part of document.cookie.split("; ")) {
    if (part.startsWith(prefix)) {
      return decodeURIComponent(part.slice(prefix.length));
    }
  }
  return null;
}

/** buildQuery turns a filters object into a URLSearchParams, skipping undefined/null/"" values and
 * repeating the key for an array value (severity=critical&severity=high), the same encoding
 * api/openapi.yaml's array query parameters use. */
function buildQuery(params) {
  const q = new URLSearchParams();
  for (const [key, value] of Object.entries(params ?? {})) {
    if (value === undefined || value === null || value === "") continue;
    if (Array.isArray(value)) {
      for (const v of value) q.append(key, String(v));
    } else {
      q.append(key, String(value));
    }
  }
  return q;
}

function buildURL(path, query) {
  const url = new URL(BASE_PATH + path, window.location.origin);
  for (const [key, value] of buildQuery(query)) {
    url.searchParams.append(key, value);
  }
  return url;
}

/**
 * fetchRaw is the single choke point every call in this module passes through: it attaches the CSRF
 * header to every state-changing request (isSafeMethod decides which) and turns a non-2xx response
 * into an ApiError (via buildApiError) before any caller sees it. request, requestBlob and
 * requestText each wrap this with their own way of reading a successful body.
 * @param {string} method
 * @param {string} path
 * @param {{query?: Record<string, unknown>, headers?: Record<string, string>, body?: BodyInit}} [init]
 * @returns {Promise<Response>}
 */
async function fetchRaw(method, path, init = {}) {
  const headers = { ...(init.headers ?? {}) };
  if (!isSafeMethod(method)) {
    const token = readCookie(CSRF_COOKIE_NAME);
    if (token) {
      headers[CSRF_HEADER_NAME] = token;
    }
  }
  const res = await fetch(buildURL(path, init.query), {
    method,
    credentials: "same-origin",
    headers,
    body: init.body,
  });
  if (!res.ok) {
    throw await buildApiError(res);
  }
  return res;
}

/**
 * request is the JSON path nearly every function below uses: a JSON body in (unless formData or raw
 * is given), a JSON body out, 204 or a non-JSON content type both decoding to undefined.
 * @param {string} method
 * @param {string} path
 * @param {{query?: Record<string, unknown>, body?: unknown, formData?: FormData,
 *   raw?: {contentType: string, data: string}}} [options]
 * @returns {Promise<any>}
 */
async function request(method, path, options = {}) {
  const headers = {};
  /** @type {BodyInit | undefined} */
  let payload;
  if (options.formData) {
    payload = options.formData;
  } else if (options.raw) {
    headers["Content-Type"] = options.raw.contentType;
    payload = options.raw.data;
  } else if (options.body !== undefined) {
    headers["Content-Type"] = "application/json";
    payload = JSON.stringify(options.body);
  }

  const res = await fetchRaw(method, path, { query: options.query, headers, body: payload });
  if (res.status === 204) return undefined;
  const contentType = res.headers.get("Content-Type") ?? "";
  return contentType.includes("application/json") ? res.json() : undefined;
}

/** parseContentDispositionFilename extracts a quoted filename from a Content-Disposition header,
 * or "" if the header is absent or carries none. */
function parseContentDispositionFilename(header) {
  if (!header) return "";
  const match = /filename="([^"]+)"/.exec(header);
  return match ? match[1] : "";
}

/**
 * requestBlob is for the endpoints that answer with a file (evidence, renditions, logos, reports):
 * application/octet-stream or an image, never JSON, so it reads the body as a Blob and surfaces
 * whatever filename the server chose via Content-Disposition.
 * @param {string} method
 * @param {string} path
 * @returns {Promise<{blob: Blob, contentType: string, filename: string}>}
 */
async function requestBlob(method, path) {
  const res = await fetchRaw(method, path);
  return {
    blob: await res.blob(),
    contentType: res.headers.get("Content-Type") ?? "",
    filename: parseContentDispositionFilename(res.headers.get("Content-Disposition")),
  };
}

/**
 * requestText is for the one endpoint that answers with a plain text file body (a framework
 * catalogue), not JSON and not a binary download.
 * @param {string} method
 * @param {string} path
 * @returns {Promise<string>}
 */
async function requestText(method, path) {
  const res = await fetchRaw(method, path);
  return res.text();
}

/**
 * paginate is the one place this module ever follows next_cursor. It fetches path with cursor
 * appended after every caller supplied filter, so a filter object that happened to contain its own
 * "cursor" key can never override the generator's own -- and yields one page at a time, each
 * carrying its own items alongside hasMore (true exactly when the server's own next_cursor for that
 * page was non-null), so a caller never has to wait for a following, possibly-empty call just to
 * learn a page it already has in hand was the last one. Callers never see the cursor string itself.
 * Not exported: every list* function below is the only sanctioned way to reach it.
 * @param {string} path
 * @param {Record<string, unknown>} [params]
 * @returns {AsyncGenerator<{items: any[], hasMore: boolean}, void, void>}
 */
async function* paginate(path, params = {}) {
  /** @type {string | undefined} */
  let cursor;
  while (true) {
    const page = await request("GET", path, { query: { ...params, cursor } });
    yield { items: page.items, hasMore: Boolean(page.next_cursor) };
    if (!page.next_cursor) return;
    cursor = page.next_cursor;
  }
}

/**
 * collectAllPages exhausts a list* function's async generator into one flat array, fetching every
 * page there is. It is exported, unlike paginate itself: a page that needs the complete set to
 * group or count client-side (the coverage matrix, docs/adr/0014-frontend-lit-sem-build.md's own
 * "única tela onde desempenho de atualização importa" -- hundreds to over a thousand rows) has a
 * real reason to give up incremental "carregar mais" loading, and this is the one sanctioned way to
 * do it: through a real pager, not a raw request a page would otherwise have no way to make.
 * @template T
 * @param {AsyncGenerator<{items: T[], hasMore: boolean}, void, void>} pager
 * @returns {Promise<T[]>}
 */
export async function collectAllPages(pager) {
  const all = [];
  for await (const page of pager) {
    all.push(...page.items);
  }
  return all;
}

// ---------------------------------------------------------------------------------------------
// Shared enums (api/openapi.yaml components/schemas)
// ---------------------------------------------------------------------------------------------

/** @typedef {("critical"|"high"|"medium"|"low"|"info")} Severity */
/** @typedef {("vulnerability"|"observation"|"defect")} FindingClass */
/** @typedef {("open"|"partially_fixed"|"fixed"|"reopened")} VerificationStatus Derived, never writable. */
/** @typedef {("none"|"risk_accepted"|"false_positive"|"out_of_scope")} Disposition */
/** @typedef {("draft"|"published"|"published_with_pending_changes")} PublicationState */
/** @typedef {("tested_no_finding"|"tested_with_finding"|"not_tested"|"not_applicable")} CoverageStatus */
/** @typedef {("web_app"|"api"|"mobile_app"|"network"|"cloud"|"desktop_app"|"iot"|"other")} AssetKind */
/** @typedef {("black_box"|"gray_box"|"white_box")} TestType */
/** @typedef {("planning"|"in_progress"|"reporting"|"closed")} EngagementStatus */
/** @typedef {"full"|"retest_summary"} ReportDocumentKind
 * @typedef {("pdf"|"markdown"|"xlsx"|"kit")} ReportFormat */
/** @typedef {("effective"|"partially_effective"|"ineffective")} RetestResult */
/** @typedef {{critical: number, high: number, medium: number, low: number, info: number}} SeverityCounts */

// ---------------------------------------------------------------------------------------------
// Shared object schemas
// ---------------------------------------------------------------------------------------------

/**
 * @typedef {Object} Session
 * @property {string} user_id
 * @property {string} display_name
 * @property {("admin"|"pentester")} role
 * @property {string} locale
 * @property {string} expires_at
 */

/**
 * @typedef {Object} User
 * @property {string} id
 * @property {("internal"|"client")} kind
 * @property {?("admin"|"pentester")} role Present on internal accounts only.
 * @property {?string} client_id Present on portal accounts only.
 * @property {string} email
 * @property {string} display_name
 * @property {string} locale
 * @property {boolean} totp_enabled Always true on an active internal account.
 * @property {boolean} has_avatar Internal accounts only; see uploadUserAvatar/getUserAvatar.
 * @property {boolean} is_active Whether the account can sign in now; false also for an invited
 *   account and for one mid-recovery from a lost device.
 * @property {?string} deactivated_at When an administrator withdrew access, null when none has.
 *   The one of the two that means the person is gone. See ADR 0025.
 * @property {?string} last_login_at
 * @property {string} created_at
 */

/**
 * @typedef {Object} UserInput
 * @property {("internal"|"client")} kind
 * @property {("admin"|"pentester")} [role] Required when kind is internal, refused otherwise.
 * @property {string} [client_id] Required when kind is client, refused otherwise.
 * @property {string} email
 * @property {string} display_name
 * @property {string} [locale]
 */

/**
 * @typedef {Object} Client
 * @property {string} id
 * @property {string} legal_name
 * @property {string} display_name
 * @property {string} [notes]
 * @property {boolean} has_logo
 * @property {boolean} is_active
 * @property {string} created_at
 * @property {number} [engagement_count] listClients() items only (task CLIENTS-REDESIGN): total
 *   engagement count for the client.
 */

/**
 * @typedef {Object} ClientInput
 * @property {string} legal_name
 * @property {string} display_name
 * @property {string} [notes]
 * @property {boolean} [is_active]
 */

/**
 * @typedef {Object} ClientContact
 * @property {string} [id]
 * @property {string} name
 * @property {?string} [email]
 * @property {?string} [phone]
 * @property {string} [role]
 * @property {boolean} [is_authorizer] Authorisers appear on the report cover.
 */

/**
 * @typedef {Object} EngagementMember
 * @property {string} user_id
 * @property {string} display_name
 * @property {?string} deactivated_at When an administrator withdrew this account's access, null
 *   when none has. Not is_active, which is also false for an invited account and for one
 *   mid-recovery (ADR 0025). Carried on the member row so a list never has to wait on GET /users.
 * @property {string} added_at
 */

/**
 * @typedef {Object} Engagement
 * @property {string} id
 * @property {string} client_id
 * @property {string} code Assigned by the server, format YEAR-SEQ. Immutable.
 * @property {string} title
 * @property {EngagementStatus} status
 * @property {?string} lead_user_id
 * @property {?string} starts_on
 * @property {?string} ends_on
 * @property {?string} test_window_start
 * @property {?string} test_window_end
 * @property {string[]} source_ips
 * @property {string} timezone
 * @property {string} report_locale
 * @property {?string} portal_profile_id Report profile that governs what the client portal shows.
 * @property {string} scope_text Restricted Markdown, docs/security.md section 4.3.
 * @property {string} methodology_text Restricted Markdown.
 * @property {?string} retention_until
 * @property {string} retention_owner
 * @property {string} report_opening_title Report cover/opening heading. Empty omits the section.
 * @property {string} report_opening_text Restricted Markdown.
 * @property {string} confidentiality_text Restricted Markdown. Distinct from ReportProfile's own confidentiality_label.
 * @property {string} scope_limitations_text Restricted Markdown.
 * @property {string} test_type_notes Restricted Markdown.
 * @property {string} objective_text Restricted Markdown.
 * @property {string} legal_notes_text Restricted Markdown.
 * @property {string} contact_info_text Restricted Markdown.
 * @property {string} conclusion_text Restricted Markdown.
 * @property {boolean} has_cover_image
 * @property {boolean} has_header_image
 * @property {?("left"|"right")} header_image_position Null means inherit the installation's own side.
 * @property {string} created_at
 * @property {number} [finding_count] listEngagements() items only (task UI-05a): total finding count.
 * @property {{critical: number, high: number, medium: number, low: number, info: number}} [severity_counts]
 *   listEngagements() items only. All five keys always present, zero where there is none.
 * @property {string} [last_activity_at] listEngagements() items only: most recent finding activity, or
 *   the engagement's own updated_at when it has no finding yet.
 */

/**
 * @typedef {Object} EngagementInput
 * @property {string} client_id
 * @property {string} title
 * @property {EngagementStatus} [status]
 * @property {string} [lead_user_id]
 * @property {string} [starts_on]
 * @property {string} [ends_on]
 * @property {string} [test_window_start]
 * @property {string} [test_window_end]
 * @property {string[]} [source_ips]
 * @property {string} [timezone]
 * @property {string} [report_locale]
 * @property {string} [portal_profile_id]
 * @property {string} [scope_text]
 * @property {string} [methodology_text]
 * @property {string} [retention_until]
 * @property {string} [retention_owner]
 * @property {string} [report_opening_title]
 * @property {string} [report_opening_text]
 * @property {string} [confidentiality_text]
 * @property {string} [scope_limitations_text]
 * @property {string} [test_type_notes]
 * @property {string} [objective_text]
 * @property {string} [legal_notes_text]
 * @property {string} [contact_info_text]
 * @property {string} [conclusion_text]
 */

/**
 * @typedef {Object} Asset
 * @property {string} id
 * @property {string} engagement_id
 * @property {string} name
 * @property {AssetKind} kind
 * @property {string} [kind_other]
 * @property {TestType} [test_type]
 * @property {string} [scope_text]
 * @property {number} [position]
 */

/**
 * @typedef {Object} AssetInput
 * @property {string} name
 * @property {AssetKind} kind
 * @property {string} [kind_other] Required when kind is `other`.
 * @property {TestType} [test_type]
 * @property {string} [scope_text]
 * @property {number} [position]
 */

/**
 * @typedef {Object} Framework
 * @property {string} id
 * @property {string} slug
 * @property {string} name
 * @property {string} version
 * @property {string} [description]
 * @property {string} family
 * @property {string} locale
 * @property {boolean} is_seed
 * @property {boolean} is_active
 * @property {number} test_case_count
 * @property {string | null} derived_from_id
 * @property {string | null} source_url
 * @property {boolean} is_adopted
 */

/**
 * @typedef {Object} BundledCatalogue
 * @property {string} family
 * @property {string} version
 * @property {string} locale
 * @property {string} name
 * @property {string} [description]
 * @property {string} [license]
 * @property {string} [attribution]
 */

/**
 * @typedef {Object} TestCase
 * @property {string} id
 * @property {string} framework_id
 * @property {string} category_id
 * @property {string} category_name
 * @property {string} code Stable identifier from the catalogue file.
 * @property {string} title
 * @property {string} [description]
 * @property {boolean} is_active
 */

/**
 * @typedef {Object} Category
 * @property {string} id
 * @property {string} framework_id
 * @property {string} code Stable identifier, unique within the framework.
 * @property {string} name
 */

/**
 * @typedef {Object} TechniqueSummary
 * @property {string} id
 * @property {string} external_id Stable identifier from the technique catalogue file.
 * @property {string} title
 * @property {string[]} applies_to
 * @property {string[]} keywords Acronyms and synonyms this technique is also known by (task
 *   TECHNIQUE-KEYWORDS), absent from both id and title -- e.g. "XSS", "IDOR", "SQLi".
 */

/**
 * @typedef {Object} TechniqueReference
 * @property {string} id
 * @property {string} title
 * @property {string} publisher
 * @property {string} type
 * @property {string} url
 */

/**
 * @typedef {Object} TechniqueMappingView
 * @property {string} id
 * @property {string} framework
 * @property {string} code
 * @property {string} version
 * @property {string} title
 * @property {string} display_title The human title already resolved against the WSTG/ASVS catalogue
 *   by code, or the stored title for a CWE, falling back to code itself.
 */

/**
 * @typedef {Object} TechniqueDetail The frozen spine (id/external_id/title/applies_to/origin) is
 *   identical in every locale; served_locale names which locale the seven translatable fields below
 *   actually came from, which may differ from the locale requested when it has no translation and
 *   the server fell back to the installation's default.
 * @property {string} id
 * @property {string} external_id
 * @property {string} title
 * @property {string[]} applies_to
 * @property {("system"|"user")} origin
 * @property {string} served_locale
 * @property {string} objective
 * @property {string[]} requirements
 * @property {string[]} procedure Ordered steps.
 * @property {string} secure_behavior
 * @property {string[]} evidence
 * @property {string} safety
 * @property {string} remediation
 * @property {TechniqueReference[]} references
 * @property {TechniqueMappingView[]} mappings
 */

/**
 * @typedef {Object} Methodology
 * @property {string} id
 * @property {string} slug
 * @property {string} title
 * @property {string} version
 * @property {("system"|"user")} origin system (shipped with the installation) or user (authored or customised locally).
 * @property {boolean} edited Set when an installation has modified a system-origin methodology in place.
 * @property {number} step_count Number of steps this methodology has, counted live.
 * @property {number} technique_count Number of technique links across every step, counted live.
 */

/**
 * @typedef {Object} StepTechnique
 * @property {string} technique_id
 * @property {string} external_id The linked technique's own stable identifier. Resolve full content via listTechniques.
 * @property {number} position
 */

/**
 * @typedef {Object} MethodologyStep
 * @property {string} id
 * @property {number} position
 * @property {string} title
 * @property {string} [objective]
 * @property {("system"|"user")} origin
 * @property {boolean} edited
 * @property {StepTechnique[]} techniques Position order.
 */

/**
 * @typedef {Object} MethodologyDetail
 * @property {string} id
 * @property {string} slug
 * @property {string} title
 * @property {string} version
 * @property {("system"|"user")} origin
 * @property {boolean} edited
 * @property {MethodologyStep[]} steps Position order, each with its own technique links in position
 *   order -- the execution order the cockpit renders, never reordered client-side.
 */

/**
 * @typedef {Object} ExecutionCoverage
 * @property {string} id
 * @property {string} asset_id
 * @property {string} methodology_step_id
 * @property {string} technique_id
 * @property {CoverageStatus} status
 * @property {string} [reason]
 * @property {"manual"} origin The execution plane has no bulk write path.
 * @property {string | null} updated_by
 * @property {string} updated_at
 */

/**
 * @typedef {Object} ExecutionRollupEntry
 * @property {number} total
 * @property {Record<string, number>} by_severity Keyed by severity; a severity absent means zero findings of that severity.
 */

/**
 * @typedef {Object} ExecutionRollup
 * @property {Record<string, ExecutionRollupEntry>} by_step Keyed by methodology step id.
 * @property {Record<string, ExecutionRollupEntry>} by_technique Keyed by technique id.
 */

/**
 * @typedef {Object} Coverage
 * @property {string} id
 * @property {string} asset_id
 * @property {string} test_case_id
 * @property {string} test_case_code
 * @property {string} category_id
 * @property {CoverageStatus} status
 * @property {string} [reason]
 * @property {("default"|"bulk"|"manual")} origin Rows with origin `manual` survive later bulk actions.
 * @property {string} updated_at
 */

/**
 * @typedef {Object} FindingSummary Shape returned by list endpoints. Excludes the long content fields.
 * @property {string} id
 * @property {string} display_id
 * @property {string} asset_id
 * @property {string} title
 * @property {FindingClass} class
 * @property {Severity} severity
 * @property {?string} severity_adjusted
 * @property {?number} cvss_score
 * @property {VerificationStatus} verification_status
 * @property {Disposition} disposition
 * @property {PublicationState} publication_state
 * @property {?number} remediation_due_days Pentester-editable; auto-defaulted by severity.
 * @property {?string} remediation_due_on Derived, read-only: set once, at first report release.
 * @property {boolean} is_overdue
 * @property {number} retest_count
 * @property {?string} locked_by
 * @property {string} updated_at
 * @property {number} [technique_count] listFindings() items only (task FINDINGS-REDESIGN): total
 *   number of techniques linked to the finding.
 */

/**
 * @typedef {Object} Finding
 * @property {string} id
 * @property {string} display_id
 * @property {string} engagement_id
 * @property {string} asset_id
 * @property {string} title
 * @property {FindingClass} class
 * @property {Severity} severity
 * @property {?string} severity_adjusted
 * @property {string} [severity_adjust_reason]
 * @property {?number} cvss_score
 * @property {?string} cvss_vector Only accepted when class is `vulnerability`.
 * @property {VerificationStatus} verification_status
 * @property {Disposition} disposition
 * @property {string} [disposition_reason]
 * @property {PublicationState} publication_state
 * @property {?number} remediation_due_days Pentester-editable; auto-defaulted by severity.
 * @property {?string} remediation_due_on Derived, read-only: set once, at first report release.
 * @property {boolean} is_overdue
 * @property {number} retest_count
 * @property {?string} locked_by
 * @property {string} [executive_summary] Restricted Markdown.
 * @property {string} [technical_description] Restricted Markdown.
 * @property {string} [recommendation] Restricted Markdown.
 * @property {string} [risk] Restricted Markdown. Client-facing, optional: the business exposure this
 *   finding creates, distinct from technical_description. Rendered only when non-empty.
 * @property {string} [references_note] Restricted Markdown.
 * @property {string} [defense_note] Restricted Markdown.
 * @property {string} [deepening_impact] Restricted Markdown.
 * @property {string} [chain_note] Restricted Markdown.
 * @property {string} [exploitation_steps] internal_only: never present on the portal surface.
 * @property {string} [reproduction_checklist] internal_only.
 * @property {string} [objection_draft] internal_only.
 * @property {string} [presentation_notes] internal_only.
 * @property {?string} origin_test_case_id
 * @property {?string} library_item_id
 * @property {?number} library_item_version
 * @property {Mapping[]} mappings
 * @property {?FindingRevision} published_revision
 * @property {string} updated_at
 */

/**
 * @typedef {Object} FindingInput
 * @property {string} asset_id
 * @property {string} title
 * @property {FindingClass} [class]
 * @property {Severity} severity
 * @property {string} [cvss_vector] Only accepted when class is `vulnerability`.
 * @property {number} [cvss_score]
 * @property {number} [remediation_due_days] Omit to use severity's own default. No remediation_due_on
 *   here: it is derived, set only by releasing a report.
 * @property {string} [origin_test_case_id]
 * @property {string} [executive_summary]
 * @property {string} [technical_description]
 * @property {string} [recommendation]
 * @property {string} [risk]
 * @property {string} [references_note]
 * @property {string} [defense_note]
 * @property {string} [deepening_impact]
 * @property {string} [chain_note]
 * @property {string} [exploitation_steps]
 * @property {string} [reproduction_checklist]
 * @property {string} [objection_draft]
 * @property {string} [presentation_notes]
 */

/**
 * @typedef {Object} FindingFromTechniqueDefaults
 * @property {string} title
 * @property {string} technical_description
 * @property {string} recommendation
 * @property {string} references_note
 */

/**
 * @typedef {Object} FindingRevision Immutable snapshot of the client facing fields at publication time.
 * @property {string} id
 * @property {number} number
 * @property {string} content_hash
 * @property {string} [note]
 * @property {string} created_by
 * @property {string} created_at
 */

/**
 * @typedef {Object} FindingLock
 * @property {string} finding_id
 * @property {string} user_id
 * @property {string} display_name
 * @property {string} acquired_at
 * @property {string} expires_at
 */

/**
 * @typedef {Object} Mapping
 * @property {("cwe"|"owasp"|"capec"|"other")} taxonomy
 * @property {string} code
 * @property {string} [label]
 */
/**
 * @typedef {Object} FindingMappingEntry
 * @property {string} taxonomy
 * @property {string} code Already normalized: a bare ASVS/WSTG code carries its framework prefix.
 * @property {string} [label]
 * @property {("curated"|"technique")} origin Who this entry came from -- the pentester, or a linked
 *   technique. Decides the chip's badge, and whether it can be removed here.
 */

/**
 * @typedef {Object} MappingKey
 * @property {string} taxonomy
 * @property {string} code Normalized, the same spelling the union speaks in.
 */

/**
 * @typedef {Object} FindingMappings
 * @property {FindingMappingEntry[]} entries What the finding is classified as.
 * @property {MappingKey[]} excluded Inherited codes the pentester recorded as not applying here.
 */

/**
 * @typedef {Object} ComposedControl One compliance control in a finding's own final, curation-aware
 *   view for one framework: derived plus whatever a specialist has curated on top (task
 *   COMPLIANCE-OVERRIDE-CHECKPOINT). `curated` distinguishes a control the crosswalk derived on its
 *   own from one a specialist added, removed or refined.
 * @property {string} framework
 * @property {string} control_id
 * @property {("mitigates"|"supports")} relation
 * @property {("high"|"conditional")} confidence
 * @property {string} condition
 * @property {boolean} curated
 */

/**
 * @typedef {Object} ComplianceControlOverride One curated row exactly as stored. `relation`/
 *   `confidence` are null for a remove row.
 * @property {string} id
 * @property {string} framework
 * @property {string} control
 * @property {("add"|"remove"|"refine")} op
 * @property {("mitigates"|"supports")|null} relation
 * @property {("high"|"conditional")|null} confidence
 * @property {string} condition
 * @property {string|null} created_by
 * @property {string} created_at
 */

/**
 * @typedef {Object} FindingComplianceControls
 * @property {ComposedControl[]} controls
 * @property {ComplianceControlOverride[]} overrides
 */

/**
 * @typedef {Object} ComplianceOverrideInput
 * @property {string} framework
 * @property {string} control
 * @property {("add"|"remove"|"refine")} op
 * @property {("mitigates"|"supports")} [relation]
 * @property {("high"|"conditional")} [confidence]
 * @property {string} [condition]
 */

/**
 * @typedef {Object} ComplianceReviewFinding One finding's own live, composed compliance-controls
 *   view, as the release checkpoint presents it before releasing.
 * @property {string} finding_id
 * @property {string} display_id
 * @property {string} title
 * @property {ComposedControl[]} controls
 */

/**
 * @typedef {Object} Retest
 * @property {string} id
 * @property {string} finding_id
 * @property {string} performed_on
 * @property {RetestResult} result
 * @property {string} [notes] Restricted Markdown.
 * @property {string} performed_by
 * @property {Evidence[]} evidence
 */

/**
 * @typedef {Object} RetestInput
 * @property {string} performed_on
 * @property {RetestResult} result
 * @property {string} [notes]
 */

/**
 * @typedef {Object} Evidence
 * @property {string} id
 * @property {?string} finding_id
 * @property {?string} retest_id
 * @property {("image"|"video"|"text"|"document")} kind
 * @property {string} mime Detected from magic bytes at ingest, never taken from the client.
 * @property {string} [original_filename] Metadata only. Never used to build a path.
 * @property {number} size_bytes
 * @property {string} sha256
 * @property {string} [caption]
 * @property {number} [position]
 * @property {boolean} has_annotation
 * @property {boolean} rendition_stale True when annotations changed after the last publication.
 * @property {AnnotationShape[]} shapes The current annotation. Empty until setEvidenceAnnotation is
 *   ever called. Changes only through that call, which returns this same Evidence, updated.
 * @property {string} created_at
 */

/**
 * @typedef {Object} AnnotationShape
 * @property {("rect"|"arrow"|"text"|"redaction")} type
 * @property {number} [x]
 * @property {number} [y]
 * @property {number} [width]
 * @property {number} [height]
 * @property {number} [x2]
 * @property {number} [y2]
 * @property {string} [text]
 * @property {string} [color]
 */

/**
 * @typedef {Object} AttackChainStep
 * @property {string} finding_id
 * @property {string} [display_id]
 * @property {number} position
 * @property {string} [note]
 */

/**
 * @typedef {Object} AttackChain
 * @property {string} id
 * @property {string} engagement_id
 * @property {string} title
 * @property {string} [summary] Restricted Markdown. Short form used by lean report profiles.
 * @property {string} [narrative] Restricted Markdown. Full technical flow.
 * @property {Severity} resulting_severity Authored, not derived.
 * @property {AttackChainStep[]} steps
 */

/**
 * @typedef {Object} AttackChainInputStep
 * @property {string} finding_id
 * @property {number} position
 * @property {string} [note]
 */

/**
 * @typedef {Object} AttackChainInput
 * @property {string} title
 * @property {string} [summary]
 * @property {string} [narrative]
 * @property {Severity} resulting_severity
 * @property {AttackChainInputStep[]} steps At least two steps.
 */

/**
 * @typedef {Object} LibraryItem
 * @property {string} id
 * @property {string} title
 * @property {FindingClass} [class]
 * @property {Severity} severity
 * @property {string} [executive_summary]
 * @property {string} [technical_description]
 * @property {string} [recommendation]
 * @property {string} [references_note]
 * @property {string} [defense_note]
 * @property {string} [exploitation_steps]
 * @property {string[]} [tags]
 * @property {Mapping[]} [mappings]
 * @property {number} version
 * @property {number} usage_count
 */

/**
 * @typedef {Object} LibraryItemInput
 * @property {boolean} [is_active] False retires the item without deleting it (usage_count link).
 * @property {string} title
 * @property {FindingClass} [class]
 * @property {Severity} severity
 * @property {string} [executive_summary]
 * @property {string} [technical_description]
 * @property {string} [recommendation]
 * @property {string} [references_note]
 * @property {string} [defense_note]
 * @property {string} [exploitation_steps]
 * @property {string[]} [tags]
 * @property {Mapping[]} [mappings]
 */

/**
 * @typedef {Object} ReportProfileSection
 * @property {string} [key]
 * @property {boolean} [enabled]
 * @property {number} [position]
 */

/**
 * @typedef {Object} ReportProfile
 * @property {string} id
 * @property {string} [slug]
 * @property {string} name
 * @property {boolean} is_builtin
 * @property {("none"|"summary"|"full")} [chain_mode]
 * @property {("none"|"category"|"item")} [coverage_detail]
 * @property {?string} [locale]
 * @property {string} [watermark_text]
 * @property {string} [confidentiality_label]
 * @property {ReportProfileSection[]} [sections]
 * @property {Object<string, boolean>} [fields]
 */

/**
 * @typedef {Object} ReportProfileInput
 * @property {string} name
 * @property {("none"|"summary"|"full")} [chain_mode]
 * @property {("none"|"category"|"item")} [coverage_detail]
 * @property {string} [locale]
 * @property {string} [watermark_text]
 * @property {string} [confidentiality_label]
 * @property {ReportProfileSection[]} [sections]
 * @property {Object<string, boolean>} [fields]
 */

/**
 * @typedef {Object} GeneratedReport
 * @property {string} id
 * @property {string} engagement_id
 * @property {?string} profile_id
 * @property {string} profile_name Kept even if the profile is later deleted.
 * @property {ReportFormat} format
 * @property {ReportDocumentKind} document_kind
 * @property {?string} summary_of_report_id
 * @property {string} locale
 * @property {("pending"|"ready"|"failed")} status
 * @property {?number} size_bytes
 * @property {?string} sha256 Delivery hash. Answers what exactly was handed over.
 * @property {string[]} revision_ids Delivery manifest, the exact revisions included.
 * @property {?string} generated_by Null on a system-generated report with no attributed operator.
 * @property {string} generated_at
 * @property {?string} released_at Null means the client cannot see this artefact. Set by releaseReport.
 * @property {?string} released_by
 * @property {string} release_notes What the pentester typed at release time. Empty unless set, never null.
 * @property {string} error Empty unless status is failed, never null.
 * @property {?GeneratedReportSignature} signature task REPORT-SIGNED-IMPORT item 3's own imported
 *   artefact. Null for a report that has none.
 */

/**
 * @typedef {Object} GeneratedReportSignature
 * @property {string} id
 * @property {string} generated_report_id
 * @property {string} sha256 This artefact's own hash -- distinct from GeneratedReport.sha256, never
 *   expected to match it.
 * @property {number} size_bytes
 * @property {string} provider External signing provider's own name.
 * @property {string} signed_at Operator-supplied, not verified by PEART.
 * @property {string} reference
 * @property {?string} imported_by
 * @property {string} imported_at
 */

/**
 * @typedef {Object} AuditEvent Insert only trail. Identifiers and counters, never content field values.
 * @property {string} id
 * @property {string} occurred_at
 * @property {("internal"|"portal"|"cli"|"system")} surface
 * @property {?string} actor_user_id
 * @property {("internal"|"client"|"system")} actor_kind
 * @property {string} [actor_label]
 * @property {string} action
 * @property {string} subject_type
 * @property {string} subject_id
 * @property {?string} engagement_id
 * @property {?string} engagement_code
 * @property {("success"|"failure"|"denied")} result
 * @property {Object} [detail]
 */

// ---------------------------------------------------------------------------------------------
// auth
// ---------------------------------------------------------------------------------------------

/**
 * Returns totp_required, which is always true for internal accounts; the session only becomes
 * usable after completeTotp succeeds.
 * @param {{email: string, password: string}} credentials
 * @returns {Promise<{totp_required: boolean, challenge_id?: string}>}
 */
export function login(credentials) {
  return request("POST", "/auth/login", { body: credentials });
}

/**
 * @param {{challenge_id: string, code?: string, recovery_code?: string}} input
 * @returns {Promise<Session>}
 */
export function completeTotp(input) {
  return request("POST", "/auth/totp", { body: input });
}

/**
 * Requires the current password. Revokes every other session of the account on success.
 * @param {{current_password: string, new_password: string}} input
 * @returns {Promise<void>}
 */
export function changePassword(input) {
  return request("POST", "/auth/password", { body: input });
}

/**
 * Changes the caller's own interface language. The catalogue for `locale` must already exist on
 * the server (locales/*.json); an unknown locale is rejected with a 422 ApiError.
 * @param {string} locale
 * @returns {Promise<void>}
 */
export function updateLocale(locale) {
  return request("PATCH", "/auth/locale", { body: { locale } });
}

/**
 * Uploads the caller's own avatar, self-service. Same ingest pipeline as uploadUserAvatar; the
 * admin route is AdminOnly() and refuses a pentester even for their own id, which is why this
 * separate self route exists.
 * @param {File|Blob} file @returns {Promise<User>}
 */
export function uploadOwnAvatar(file) {
  const form = new FormData();
  form.append("file", file);
  return request("PUT", "/auth/avatar", { formData: form });
}

/** @returns {Promise<void>} */
export function deleteOwnAvatar() {
  return request("DELETE", "/auth/avatar");
}

/** @returns {Promise<Session>} */
export function getSession() {
  return request("GET", "/auth/session");
}

/** @returns {Promise<void>} */
export function logout() {
  return request("DELETE", "/auth/session");
}

/**
 * Whether this installation still needs its first administrator (docs/ux-flows.md section 3).
 * @returns {Promise<{admin_exists: boolean}>}
 */
export function bootstrapStatus() {
  return request("GET", "/auth/bootstrap");
}

/**
 * Starts enrolling the installation's first administrator. Refused with a 409 ApiError once any
 * administrator already exists. provisioning_uri is an otpauth:// URI to render as a QR code;
 * pending_token carries everything confirmBootstrap needs and is never persisted server side.
 * @param {{email: string, display_name: string, password: string}} input
 * @returns {Promise<{pending_token: string, provisioning_uri: string}>}
 */
export function startBootstrap(input) {
  return request("POST", "/auth/bootstrap", { body: input });
}

/**
 * Confirms the first administrator's TOTP code and activates the account. A wrong code leaves the
 * account exactly as inactive as startBootstrap left it. On success the response already carries an
 * established session (a Set-Cookie header this call's caller never has to handle directly) and
 * recovery_codes, this installation's one and only chance to see them.
 * @param {{pending_token: string, code: string}} input
 * @returns {Promise<{session: Session, recovery_codes: string[]}>}
 */
export function confirmBootstrap(input) {
  return request("POST", "/auth/bootstrap/confirm", { body: input });
}

/**
 * Looks up an account_enrollment_token link: a new invite, a lost-TOTP reset, or a password reset,
 * indistinguishable except by requires_totp in the response. A 401 ApiError means the token is
 * unknown, expired, or already redeemed.
 * @param {{token: string}} input
 * @returns {Promise<{requires_totp: boolean, pending_token: string, provisioning_uri?: string}>}
 */
export function beginEnrollment(input) {
  return request("POST", "/auth/enroll", { body: input });
}

/**
 * Redeems an account_enrollment_token link. code is required only when the beginEnrollment
 * response it followed had requires_totp true. On success the response already carries an
 * established session (a Set-Cookie header this call's caller never has to handle directly), and
 * recovery_codes only for the invite/lost-TOTP path, never for a plain password reset.
 * @param {{token: string, pending_token: string, code?: string, password: string}} input
 * @returns {Promise<{session: Session, recovery_codes?: string[]}>}
 */
export function confirmEnrollment(input) {
  return request("POST", "/auth/enroll/confirm", { body: input });
}

// ---------------------------------------------------------------------------------------------
// meta
// ---------------------------------------------------------------------------------------------

/** @returns {Promise<{status?: string, version?: string, schema_version?: string}>} */
export function healthz() {
  return request("GET", "/healthz");
}

// ---------------------------------------------------------------------------------------------
// users (admin)
// ---------------------------------------------------------------------------------------------

/**
 * @param {{kind?: ("internal"|"client"), client_id?: string, limit?: number}} [filters]
 * @returns {AsyncGenerator<{items: User[], hasMore: boolean}, void, void>}
 */
export function listUsers(filters) {
  return paginate("/users", filters);
}

/**
 * The response carries a single use enrolment token, shown once and never retrievable again; the
 * server never stores nor returns a password chosen by the administrator. enrolment_url (task
 * PUBLIC-URL) is the absolute link built server-side from the right surface's own public_url --
 * internal.public_url for an internal invite, portal.public_url for a client one -- and is absent
 * when that surface has none configured: the caller must never build one itself from
 * window.location.origin, which cannot know the portal's own address at all and would be wrong for
 * an internal invite too whenever this admin UI and the internal surface's own public address
 * differ (a reverse proxy, a different port). Show the raw token with an instruction when the URL
 * is absent, never a guessed link.
 * @param {UserInput} input
 * @returns {Promise<{user: User, enrolment_token: string, enrolment_url?: string}>}
 */
export function createUser(input) {
  return request("POST", "/users", { body: input });
}

/** @param {string} userId @returns {Promise<User>} */
export function getUser(userId) {
  return request("GET", `/users/${seg(userId)}`);
}

/**
 * Deactivate through is_active for the ordinary case, which keeps authorship on findings,
 * revisions and the audit trail intact and revokes every session of the account. deleteUser
 * (below) is the real, hard delete, only for an account with none of that to keep.
 * @param {string} userId
 * @param {{display_name?: string, role?: ("admin"|"pentester"), locale?: string, is_active?: boolean}} patch
 * @returns {Promise<User>}
 */
export function updateUser(userId, patch) {
  return request("PATCH", `/users/${seg(userId)}`, { body: patch });
}

/**
 * Refused unless the account is never referenced by a RESTRICT foreign key elsewhere (lead of an
 * engagement, author of a finding, and the rest) -- in practice, an account that never did any
 * real work. Any other account must be deactivated through updateUser instead.
 * @param {string} userId
 * @returns {Promise<void>}
 */
export function deleteUser(userId) {
  return request("DELETE", `/users/${seg(userId)}`);
}

/**
 * Issues a single use, short lived reset token, plus reset_url when internal.public_url is
 * configured (see createUser's own doc comment); there is no self-service "forgot my password"
 * flow.
 * @param {string} userId
 * @returns {Promise<{reset_token: string, reset_url?: string}>}
 */
export function issuePasswordReset(userId) {
  return request("POST", `/users/${seg(userId)}/password-reset`);
}

/**
 * Deactivates the account and issues a new enrolment token, plus enrolment_url when
 * internal.public_url is configured (see createUser's own doc comment), recorded in the audit
 * trail.
 * @param {string} userId
 * @returns {Promise<{enrolment_token: string, enrolment_url?: string}>}
 */
export function resetUserTotp(userId) {
  return request("DELETE", `/users/${seg(userId)}/totp`);
}

/**
 * Goes through the same ingest pipeline as a client logo (uploadClientLogo): magic byte detection,
 * dimension check, re-encode and metadata stripping. Internal accounts only.
 * @param {string} userId @param {File|Blob} file @returns {Promise<User>}
 */
export function uploadUserAvatar(userId, file) {
  const form = new FormData();
  form.append("file", file);
  return request("PUT", `/users/${seg(userId)}/avatar`, { formData: form });
}

/** @param {string} userId @returns {Promise<{blob: Blob, contentType: string, filename: string}>} */
export function getUserAvatar(userId) {
  return requestBlob("GET", `/users/${seg(userId)}/avatar`);
}

/** @param {string} userId @returns {Promise<void>} */
export function deleteUserAvatar(userId) {
  return request("DELETE", `/users/${seg(userId)}/avatar`);
}

/**
 * userAvatarURL returns the same URL getUserAvatar fetches, as a plain string, for a page that
 * wants to hand a same-origin URL straight to an `<img src>` rather than fetch the bytes into a
 * Blob itself -- the same reasoning evidenceContentURL's own doc comment gives: CSP's
 * `img-src 'self'` (docs/security.md section 11) does not allow a `blob:` object URL, so pointing
 * the `<img>` at this same-origin URL directly is what CSP's own 'self' already allows, cookie
 * authentication included.
 * @param {string} userId @returns {string}
 */
export function userAvatarURL(userId) {
  return BASE_PATH + `/users/${seg(userId)}/avatar`;
}

// ---------------------------------------------------------------------------------------------
// installation settings
// ---------------------------------------------------------------------------------------------

/**
 * @typedef {Object} InstallationSettings
 * @property {boolean} has_cover_image
 * @property {boolean} has_header_image
 * @property {("left"|"right")} header_image_position
 * @property {string} default_report_opening_title Installation-wide fallback (task 2a/2b): used
 *   only when an engagement's own field is empty. Editable via setReportNarrativeDefaults, not PATCH.
 * @property {string} default_report_opening_text Restricted Markdown.
 * @property {string} default_confidentiality_text Restricted Markdown.
 * @property {string} default_scope_limitations_text Restricted Markdown.
 * @property {string} default_test_type_notes Restricted Markdown.
 * @property {string} default_objective_text Restricted Markdown.
 * @property {string} default_legal_notes_text Restricted Markdown.
 * @property {string} default_contact_info_text Restricted Markdown.
 * @property {string} default_conclusion_text Restricted Markdown.
 * @property {string} updated_at
 */

/** @returns {Promise<InstallationSettings>} */
export function getInstallationSettings() {
  return request("GET", "/installation-settings");
}

/** @param {("left"|"right")} position @returns {Promise<InstallationSettings>} */
export function setHeaderImagePosition(position) {
  return request("PATCH", "/installation-settings", { body: { header_image_position: position } });
}

/**
 * Full replace of all nine installation-wide report narrative defaults (task 2b): every call sends
 * all nine keys, and an empty string clears the matching default -- the same semantics
 * store.SetReportNarrativeDefaults itself has, never a per-field patch.
 * @param {{
 *   default_report_opening_title: string, default_report_opening_text: string,
 *   default_confidentiality_text: string, default_scope_limitations_text: string,
 *   default_test_type_notes: string, default_objective_text: string,
 *   default_legal_notes_text: string, default_contact_info_text: string,
 *   default_conclusion_text: string,
 * }} payload
 * @returns {Promise<InstallationSettings>}
 */
export function setReportNarrativeDefaults(payload) {
  return request("PUT", "/installation-settings/report-defaults", { body: payload });
}

/**
 * Goes through the same ingest pipeline as a client logo (uploadClientLogo).
 * @param {File|Blob} file @returns {Promise<InstallationSettings>}
 */
export function uploadCoverImage(file) {
  const form = new FormData();
  form.append("file", file);
  return request("PUT", "/installation-settings/cover-image", { formData: form });
}

/** @returns {Promise<void>} */
export function deleteCoverImage() {
  return request("DELETE", "/installation-settings/cover-image");
}

/** userAvatarURL's own reasoning: a same-origin URL an `<img src>` can point at directly, CSP's
 * `img-src 'self'` included. @returns {string} */
export function coverImageURL() {
  return BASE_PATH + "/installation-settings/cover-image";
}

/**
 * Same ingest pipeline as the cover image, tracked completely independently of it.
 * @param {File|Blob} file @returns {Promise<InstallationSettings>}
 */
export function uploadHeaderImage(file) {
  const form = new FormData();
  form.append("file", file);
  return request("PUT", "/installation-settings/header-image", { formData: form });
}

/** @returns {Promise<void>} */
export function deleteHeaderImage() {
  return request("DELETE", "/installation-settings/header-image");
}

/** @returns {string} */
export function headerImageURL() {
  return BASE_PATH + "/installation-settings/header-image";
}

// ---------------------------------------------------------------------------------------------
// clients
// ---------------------------------------------------------------------------------------------

/** @param {{q?: string, limit?: number}} [filters] @returns {AsyncGenerator<{items: Client[], hasMore: boolean}, void, void>} */
export function listClients(filters) {
  return paginate("/clients", filters);
}

/** @param {ClientInput} input @returns {Promise<Client>} */
export function createClient(input) {
  return request("POST", "/clients", { body: input });
}

/** @param {string} clientId @returns {Promise<Client>} */
export function getClient(clientId) {
  return request("GET", `/clients/${seg(clientId)}`);
}

/** @param {string} clientId @param {ClientInput} input @returns {Promise<Client>} */
export function updateClient(clientId, input) {
  return request("PATCH", `/clients/${seg(clientId)}`, { body: input });
}

/** Refused while anything still holds the client: an engagement that references it, or a portal
 * account that belongs to it. The two refusals are both 409 and are told apart by the body.
 * @param {string} clientId @returns {Promise<void>} */
export function deleteClient(clientId) {
  return request("DELETE", `/clients/${seg(clientId)}`);
}

/** @param {string} clientId @returns {Promise<ClientContact[]>} */
export function listClientContacts(clientId) {
  return request("GET", `/clients/${seg(clientId)}/contacts`);
}

/**
 * Contacts flagged is_authorizer are the people who signed off on the test window and appear on
 * the cover of every report.
 * @param {string} clientId @param {ClientContact[]} contacts @returns {Promise<ClientContact[]>}
 */
export function replaceClientContacts(clientId, contacts) {
  return request("PUT", `/clients/${seg(clientId)}/contacts`, { body: contacts });
}

/**
 * One client's portal account, as the client screen sees it. Deliberately not User: this carries no
 * role, no avatar and no credential material, and the server builds it from a type that cannot hold
 * a password hash or a TOTP secret at all.
 * @typedef {object} PortalAccount
 * @property {string} id
 * @property {string} email
 * @property {string} display_name
 * @property {boolean} is_active false means access is revoked, on the next request rather than the next login
 * @property {boolean} totp_enabled optional for a client account, so false is a fact and not a defect
 * @property {?string} deactivated_at When an administrator withdrew access, null when none has.
 *   Not is_active, which is also false for an account invited and never redeemed. Null means no
 *   withdrawal is on record, which a revocation older than the audit retention window also produces.
 * @property {?string} last_login_at null while the invite has never been redeemed
 */

/**
 * Active and inactive alike, newest first. A revoked account stays in the list on purpose: it is
 * exactly what somebody auditing the end of an engagement came to see.
 * @param {string} clientId @returns {Promise<{items: PortalAccount[]}>}
 */
export function listPortalAccounts(clientId) {
  return request("GET", `/clients/${seg(clientId)}/portal-accounts`);
}

/**
 * The enrolment token comes back once and is never retrievable again. enrolment_url is the absolute
 * link the server built from portal.public_url, and it is absent when the portal has no public_url
 * configured -- show the raw token then, never a link guessed from window.location.origin, which
 * cannot know the portal's own address.
 * @param {string} clientId @param {{email: string, display_name: string}} input
 * @returns {Promise<{account: PortalAccount, enrolment_token: string, enrolment_url?: string}>}
 */
export function invitePortalAccount(clientId, input) {
  return request("POST", `/clients/${seg(clientId)}/portal-accounts`, { body: input });
}

/**
 * is_active false revokes access and takes effect on the client's next request, not their next
 * login: the portal checks is_active every time and the open sessions are cut in the same write.
 * true is the undo.
 * @param {string} clientId @param {string} userId @param {{is_active: boolean}} patch
 * @returns {Promise<PortalAccount>}
 */
export function setPortalAccountActive(clientId, userId, patch) {
  return request("PATCH", `/clients/${seg(clientId)}/portal-accounts/${seg(userId)}`, { body: patch });
}

/**
 * Issues a fresh activation link and revokes that account's open sessions, which is the point:
 * somebody re-issues when they are not sure who holds the old one. Same response shape as the
 * first invite.
 * @param {string} clientId @param {string} userId
 * @returns {Promise<{account: PortalAccount, enrolment_token: string, enrolment_url?: string}>}
 */
export function reissuePortalInvite(clientId, userId) {
  return request("POST", `/clients/${seg(clientId)}/portal-accounts/${seg(userId)}/invite`);
}

/**
 * Removes a client's portal account for good. Deactivating (setPortalAccountActive) is the everyday
 * operation and keeps the account listed; this is the rare, irreversible one, and it is what makes a
 * client that once had portal access deletable again.
 * @param {string} clientId @param {string} userId @returns {Promise<void>}
 */
export function deletePortalAccount(clientId, userId) {
  return request("DELETE", `/clients/${seg(clientId)}/portal-accounts/${seg(userId)}`);
}

/**
 * Goes through the same ingest pipeline as evidence: magic byte detection, dimension check,
 * re-encode and metadata stripping.
 * @param {string} clientId @param {File|Blob} file @returns {Promise<Client>}
 */
export function uploadClientLogo(clientId, file) {
  const form = new FormData();
  form.append("file", file);
  return request("PUT", `/clients/${seg(clientId)}/logo`, { formData: form });
}

/** @param {string} clientId @returns {Promise<{blob: Blob, contentType: string, filename: string}>} */
export function getClientLogo(clientId) {
  return requestBlob("GET", `/clients/${seg(clientId)}/logo`);
}

/** @param {string} clientId @returns {Promise<void>} */
export function deleteClientLogo(clientId) {
  return request("DELETE", `/clients/${seg(clientId)}/logo`);
}

/**
 * Same reasoning as userAvatarURL's own doc comment: an `<img src>` pointed at this same-origin
 * path, not a blob: URL built from getClientLogo's own Blob, is what CSP's `img-src 'self'` allows.
 * @param {string} clientId @returns {string}
 */
export function clientLogoURL(clientId) {
  return BASE_PATH + `/clients/${seg(clientId)}/logo`;
}

// ---------------------------------------------------------------------------------------------
// portfolio (task PAINEL)
// ---------------------------------------------------------------------------------------------

/**
 * @typedef {Object} PortfolioResume
 * @property {string} engagement_id
 * @property {string} engagement_title
 * @property {string} client_name
 * @property {string} last_activity_at
 * @property {number} coverage_tested
 * @property {number} coverage_total
 */

/**
 * @typedef {Object} PortfolioKPIs
 * @property {Object<string, number>} engagements_by_status planning/in_progress/reporting counts.
 * @property {number} ready_to_release_engagements Subset of the reporting count with a ready,
 *   unreleased report -- "a liberar" is a refinement of reporting, never its own status.
 * @property {number} open_findings_total
 * @property {SeverityCounts} open_findings_by_severity
 * @property {number} reports_ready_to_release Counts generated_report rows, not engagements.
 * @property {number} overdue_retest_count
 */

/**
 * @typedef {Object} PortfolioEngagement One row of the "Engajamentos ativos" list.
 * @property {string} id
 * @property {string} title
 * @property {string} client_id
 * @property {string} client_name
 * @property {EngagementStatus} status
 * @property {boolean} ready_to_release
 * @property {?string} test_window_start
 * @property {?string} test_window_end
 * @property {number} coverage_tested
 * @property {number} coverage_total
 * @property {number} findings_total
 * @property {SeverityCounts} severity_counts
 * @property {string} last_activity_at
 * @property {?string} methodology_title Title of the adopted methodology, null when the engagement
 *   has adopted none (adoption is optional, and at most one).
 */

/**
 * @typedef {Object} PortfolioAttentionItem
 * @property {("overdue_retest"|"no_disposition"|"report_to_release"|"window_ending")} kind
 * @property {string} engagement_id
 * @property {string} engagement_title
 * @property {string} client_name
 * @property {string} [subject_id]
 * @property {string} [title]
 * @property {string} detail
 */

/**
 * @typedef {Object} PortfolioActivityItem
 * @property {("finding_created"|"finding_published"|"report_frozen"|"retest_recorded")} kind
 * @property {string} engagement_id
 * @property {string} engagement_title
 * @property {string} client_name
 * @property {?string} actor_user_id
 * @property {string} actor_display_name
 * @property {string} subject
 * @property {string} occurred_at
 */

/**
 * @typedef {Object} PortfolioDashboard
 * @property {?PortfolioResume} resume
 * @property {PortfolioKPIs} kpis
 * @property {PortfolioEngagement[]} engagements
 * @property {PortfolioAttentionItem[]} attention
 * @property {PortfolioActivityItem[]} activity
 */

/**
 * The Painel's own one-shot aggregate (task PAINEL): scope "mine" narrows an admin's own view to
 * their own engagement membership (a pentester is always scoped to their own membership
 * server-side, regardless of this parameter); last_engagement is the client-resolved "last
 * engagement" id (nav-state.js's own lastEngagementId()), hydrated into the response's own resume.
 * @param {{scope?: "all"|"mine", last_engagement?: string}} [filters]
 * @returns {Promise<PortfolioDashboard>}
 */
export function getPortfolioDashboard(filters) {
  return request("GET", "/portfolio/dashboard", { query: filters });
}

// ---------------------------------------------------------------------------------------------
// engagements
// ---------------------------------------------------------------------------------------------

/**
 * @param {{client_id?: string, status?: EngagementStatus, limit?: number}} [filters]
 * @returns {AsyncGenerator<{items: Engagement[], hasMore: boolean}, void, void>}
 */
export function listEngagements(filters) {
  return paginate("/engagements", filters);
}

/** The engagement code is assigned by the server and is immutable.
 * @param {EngagementInput} input @returns {Promise<Engagement>} */
export function createEngagement(input) {
  return request("POST", "/engagements", { body: input });
}

/** @param {string} engagementId @returns {Promise<Engagement>} */
export function getEngagement(engagementId) {
  return request("GET", `/engagements/${seg(engagementId)}`);
}

/** @param {string} engagementId @param {EngagementInput} input @returns {Promise<Engagement>} */
export function updateEngagement(engagementId, input) {
  return request("PATCH", `/engagements/${seg(engagementId)}`, { body: input });
}

/**
 * Copies engagementId's own shell -- config, narrative, source IPs, frameworks, assets, coverage
 * plan and members -- into a brand new engagement (task CLONE-A1). No finding, evidence, report or
 * other history comes along. body.title, when given, overrides the source's own title; omitted or
 * absent keeps it unchanged.
 * @param {string} engagementId @param {{title?: string}} [body] @returns {Promise<Engagement>}
 */
export function cloneEngagement(engagementId, body) {
  return request("POST", `/engagements/${seg(engagementId)}/clone`, body ? { body } : {});
}

/**
 * Irreversible: removes the whole content tree, deletes files on disk and destroys the engagement
 * data key. Requires the admin role and confirmCode to match the engagement code exactly.
 * @param {string} engagementId @param {string} confirmCode @returns {Promise<void>}
 */
export function purgeEngagement(engagementId, confirmCode) {
  return request("POST", `/engagements/${seg(engagementId)}/purge`, { body: { confirm_code: confirmCode } });
}

/**
 * Overrides the installation's own cover image (uploadCoverImage) for this engagement's report
 * only. Same ingest pipeline.
 * @param {string} engagementId @param {File|Blob} file @returns {Promise<Engagement>}
 */
export function uploadEngagementCoverImage(engagementId, file) {
  const form = new FormData();
  form.append("file", file);
  return request("PUT", `/engagements/${seg(engagementId)}/cover-image`, { formData: form });
}

/** @param {string} engagementId @returns {Promise<void>} */
export function deleteEngagementCoverImage(engagementId) {
  return request("DELETE", `/engagements/${seg(engagementId)}/cover-image`);
}

/** coverImageURL's own reasoning, scoped to one engagement. @param {string} engagementId @returns {string} */
export function engagementCoverImageURL(engagementId) {
  return BASE_PATH + `/engagements/${seg(engagementId)}/cover-image`;
}

/**
 * Same ingest pipeline as the engagement's own cover image, tracked completely independently of it.
 * @param {string} engagementId @param {File|Blob} file @returns {Promise<Engagement>}
 */
export function uploadEngagementHeaderImage(engagementId, file) {
  const form = new FormData();
  form.append("file", file);
  return request("PUT", `/engagements/${seg(engagementId)}/header-image`, { formData: form });
}

/** @param {string} engagementId @returns {Promise<void>} */
export function deleteEngagementHeaderImage(engagementId) {
  return request("DELETE", `/engagements/${seg(engagementId)}/header-image`);
}

/** @param {string} engagementId @returns {string} */
export function engagementHeaderImageURL(engagementId) {
  return BASE_PATH + `/engagements/${seg(engagementId)}/header-image`;
}

/**
 * Sets or clears this engagement's own header-image side override; null reverts to the
 * installation's own side.
 * @param {string} engagementId @param {("left"|"right")|null} position @returns {Promise<Engagement>}
 */
export function setEngagementHeaderImagePosition(engagementId, position) {
  return request("PATCH", `/engagements/${seg(engagementId)}/header-image-position`, { body: { header_image_position: position } });
}

/** @param {string} engagementId @returns {Promise<Asset[]>} */
export function listAssets(engagementId) {
  return request("GET", `/engagements/${seg(engagementId)}/assets`);
}

/** @param {string} engagementId @param {AssetInput} input @returns {Promise<Asset>} */
export function createAsset(engagementId, input) {
  return request("POST", `/engagements/${seg(engagementId)}/assets`, { body: input });
}

/**
 * @param {string} engagementId @param {string} assetId @param {AssetInput} input
 * @returns {Promise<Asset>}
 */
export function updateAsset(engagementId, assetId, input) {
  return request("PATCH", `/engagements/${seg(engagementId)}/assets/${seg(assetId)}`, { body: input });
}

/**
 * With no draft or published finding on the asset, deletes it immediately. With only draft
 * findings, refused (422, field "confirm") unless confirmCascade is true, in which case the asset
 * and every draft finding on it are deleted together. With any published finding, refused
 * unconditionally (422, field "assetId") -- confirmCascade cannot override that one.
 * @param {string} engagementId @param {string} assetId @param {boolean} [confirmCascade]
 * @returns {Promise<void>}
 */
export function deleteAsset(engagementId, assetId, confirmCascade) {
  return request("DELETE", `/engagements/${seg(engagementId)}/assets/${seg(assetId)}`, {
    query: { confirm: confirmCascade ? "true" : undefined },
  });
}

/** @param {string} engagementId @returns {Promise<Framework[]>} */
export function listEngagementFrameworks(engagementId) {
  return request("GET", `/engagements/${seg(engagementId)}/frameworks`);
}

/** @param {string} engagementId @param {string[]} frameworkIds @returns {Promise<Framework[]>} */
export function replaceEngagementFrameworks(engagementId, frameworkIds) {
  return request("PUT", `/engagements/${seg(engagementId)}/frameworks`, { body: { framework_ids: frameworkIds } });
}

/**
 * The engagement's own full enabled compliance-framework set, NIST-800-53 always included -- it is
 * the installation's own always-on baseline, never a per-engagement opt-in row (task SELECTION-1's
 * own store.GetEnabledComplianceFrameworks). This is foundation only: no screen calls this yet.
 * @param {string} engagementId @returns {Promise<{frameworks: string[]}>}
 */
export function getEngagementComplianceFrameworks(engagementId) {
  return request("GET", `/engagements/${seg(engagementId)}/compliance-frameworks`);
}

/**
 * Replaces the engagement's own opt-in compliance-framework set (LGPD/GDPR only -- NIST is not a
 * toggle here) and returns the resulting full enabled set, NIST included. An empty array is valid
 * and means "only NIST." This is foundation only: no screen calls this yet.
 * @param {string} engagementId @param {string[]} frameworks @returns {Promise<{frameworks: string[]}>}
 */
export function setEngagementComplianceFrameworks(engagementId, frameworks) {
  return request("PUT", `/engagements/${seg(engagementId)}/compliance-frameworks`, { body: { frameworks } });
}

/** @param {string} engagementId @returns {Promise<EngagementMember[]>} */
export function listEngagementMembers(engagementId) {
  return request("GET", `/engagements/${seg(engagementId)}/members`);
}

/**
 * Assignment scopes visibility: a pentester who is not a member does not see the engagement, and
 * reaching it directly by id returns not found (docs/security.md section 3.4).
 *
 * leadUserId travels with the list because this is the only route that writes it (task
 * THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT): the lead has to be one of userIds, and the server refuses a
 * pairing that would leave an engagement led by someone who cannot see it. null means no lead.
 * @param {string} engagementId @param {string[]} userIds @param {string | null} [leadUserId]
 * @returns {Promise<EngagementMember[]>}
 */
export function replaceEngagementMembers(engagementId, userIds, leadUserId = null) {
  return request("PUT", `/engagements/${seg(engagementId)}/members`, {
    body: { user_ids: userIds, lead_user_id: leadUserId },
  });
}

// ---------------------------------------------------------------------------------------------
// frameworks
// ---------------------------------------------------------------------------------------------

/** Frameworks are global to the installation (ADR 0003).
 * @param {{limit?: number}} [filters] @returns {AsyncGenerator<{items: Framework[], hasMore: boolean}, void, void>} */
export function listFrameworks(filters) {
  return paginate("/frameworks", filters);
}

/**
 * Accepts the versionable catalogue format (docs/framework-format.md). Test case codes are stable
 * and never regenerated. Requires the admin role.
 * @param {string} catalogueYaml @returns {Promise<Framework>}
 */
export function importFramework(catalogueYaml) {
  return request("POST", "/frameworks/import", { raw: { contentType: "application/yaml", data: catalogueYaml } });
}

/**
 * Lists the catalogues catalogs/ ships, embedded in the binary itself (task 12.2): unlike
 * importFramework, there is no file to find and upload first. Requires the admin role.
 * @returns {Promise<BundledCatalogue[]>}
 */
export function listBundledCatalogues() {
  return request("GET", "/frameworks/bundled");
}

/**
 * Imports the bundled catalogue matching input's own family, version and locale. Requires the
 * admin role.
 * @param {{family: string, version: string, locale: string}} input @returns {Promise<Framework>}
 */
export function importBundledCatalogue(input) {
  return request("POST", "/frameworks/bundled", { body: input });
}

/**
 * Produces a file equivalent to the one importFramework would accept back (docs/framework-format.md's
 * round trip promise).
 * @param {string} frameworkId @returns {Promise<string>}
 */
export function exportFramework(frameworkId) {
  return requestText("GET", `/frameworks/${seg(frameworkId)}/export`);
}

/**
 * include_inactive, false by default, also returns a test case turned off through
 * updateTestCase's own is_active field -- a coverage picker or a finding's own origin test case
 * selector wants only what the framework currently offers, so callers reaching for that leave it
 * unset; the methodologies page's own reactivation UI is the one caller that sets it.
 * @param {string} frameworkId @param {{limit?: number, include_inactive?: boolean}} [filters]
 * @returns {AsyncGenerator<{items: TestCase[], hasMore: boolean}, void, void>}
 */
export function listTestCases(frameworkId, filters) {
  return paginate(`/frameworks/${seg(frameworkId)}/test-cases`, filters);
}

/**
 * Corrects name and description. Refused once the framework is adopted by an engagement
 * (docs/framework-format.md section 4) -- deriveFramework is the way to get an editable copy of
 * one that is. Requires the admin role.
 * @param {string} frameworkId @param {{name: string, description?: string}} input
 * @returns {Promise<Framework>}
 */
export function updateFramework(frameworkId, input) {
  return request("PATCH", `/frameworks/${seg(frameworkId)}`, { body: input });
}

/**
 * Derives an independent, editable copy of frameworkId under a new family/version/locale identity
 * -- the only way this system ever lets an administrator customise an imported catalogue without
 * mutating the original (docs/framework-format.md section 4, "customização é derivação"). Works
 * regardless of whether the source is itself adopted. Requires the admin role.
 * @param {string} frameworkId
 * @param {{name: string, family: string, version: string, locale: string}} input
 * @returns {Promise<Framework>}
 */
export function deriveFramework(frameworkId, input) {
  return request("POST", `/frameworks/${seg(frameworkId)}/derive`, { body: input });
}

/**
 * Deletes a derived framework (derived_from_id set) -- the only shape this route accepts, refused
 * with 409 otherwise, the same status adoption and existing coverage are refused with. Its own
 * categories and test cases cascade away with it. Requires the admin role.
 * @param {string} frameworkId @returns {Promise<void>}
 */
export function deleteFramework(frameworkId) {
  return request("DELETE", `/frameworks/${seg(frameworkId)}`);
}

/**
 * Adds a category to frameworkId -- docs/framework-format.md section 4's "acrescentar checagens
 * próprias," the other half of createTestCase. Refused once the framework is adopted. Requires
 * the admin role.
 * @param {string} frameworkId @param {{code: string, name: string}} input
 * @returns {Promise<Category>}
 */
export function createCategory(frameworkId, input) {
  return request("POST", `/frameworks/${seg(frameworkId)}/categories`, { body: input });
}

/**
 * Adds a test case to an existing category of frameworkId. Refused once the framework is adopted,
 * or when category_id does not belong to it. Requires the admin role.
 * @param {string} frameworkId @param {{category_id: string, code: string, title: string, description?: string}} input
 * @returns {Promise<TestCase>}
 */
export function createTestCase(frameworkId, input) {
  return request("POST", `/frameworks/${seg(frameworkId)}/test-cases`, { body: input });
}

/**
 * Corrects a test case's title and description, and/or turns it off (is_active: false) without
 * deleting it -- the only way to remove one a derived copy inherited but does not want. Refused
 * once the test case's own framework is adopted. Requires the admin role.
 * @param {string} testCaseId @param {{title: string, description?: string, is_active: boolean}} input
 * @returns {Promise<TestCase>}
 */
export function updateTestCase(testCaseId, input) {
  return request("PATCH", `/test-cases/${seg(testCaseId)}`, { body: input });
}

/**
 * Corrects a category's own name. Its code is fixed at creation. Refused once the framework is
 * adopted. Requires the admin role.
 * @param {string} categoryId @param {{name: string}} input
 * @returns {Promise<Category>}
 */
export function updateCategory(categoryId, input) {
  return request("PATCH", `/categories/${seg(categoryId)}`, { body: input });
}

/**
 * Deletes a category. Refused once the framework is adopted, or while any test case, active or
 * not, still belongs to it -- move or deactivate every one first. Requires the admin role.
 * @param {string} categoryId @returns {Promise<void>}
 */
export function deleteCategory(categoryId) {
  return request("DELETE", `/categories/${seg(categoryId)}`);
}

// ---------------------------------------------------------------------------------------------
// techniques
// ---------------------------------------------------------------------------------------------

/**
 * Techniques are global to the installation (ADR 0003), the same catalogue shape frameworks have.
 * Not paginated: a few dozen to a few hundred entries. Unwraps the wire envelope ({items: [...]})
 * into a plain array, the same ergonomics every other list* function in this module already gives a
 * caller.
 * @param {string} [locale] @returns {Promise<TechniqueSummary[]>}
 */
export function listTechniques(locale) {
  return request("GET", "/techniques", { query: { locale } }).then((page) => page.items);
}

/**
 * One technique's full detail, ref being its own id or its external_id (the server resolves both
 * in one query). locale is the interface locale; the response's served_locale names which locale
 * the seven translatable fields actually came from, which may differ when locale has no
 * translation and the server fell back to the default. 404 means ref names no technique.
 * @param {string} ref @param {string} [locale] @returns {Promise<TechniqueDetail>}
 */
export function getTechnique(ref, locale) {
  return request("GET", `/techniques/${seg(ref)}`, { query: { locale } });
}

// ---------------------------------------------------------------------------------------------
// methodologies
// ---------------------------------------------------------------------------------------------

/**
 * Methodologies are global to the installation, header only -- no steps (getEngagementMethodology
 * resolves those, for whichever one an engagement actually adopts). Not paginated.
 * @returns {Promise<Methodology[]>}
 */
export function listMethodologies() {
  return request("GET", "/methodologies").then((page) => page.items);
}

/**
 * Resolves ref -- a methodology's own id or slug -- to its full detail: header plus every step, in
 * position order, each with its own technique links, also in position order. A slug matching more
 * than one version is a 409, naming the id as the way to disambiguate.
 * @param {string} ref @returns {Promise<MethodologyDetail>}
 */
export function getMethodology(ref) {
  return request("GET", `/methodologies/${seg(ref)}`);
}

/**
 * Deletes the "user"-origin methodology ref names, along with its own steps and technique links.
 * Refused with 409 when ref names a "system"-origin methodology (the embedded baseline; reimport
 * would only recreate it) or when an engagement has adopted it, or one of its steps is still
 * referenced by execution coverage or a finding's own technique links -- err.detail
 * (apiErrorMessage) names which.
 * @param {string} ref @returns {Promise<void>}
 */
export function deleteMethodology(ref) {
  return request("DELETE", `/methodologies/${seg(ref)}`);
}

/**
 * Resolves the methodology adopted by engagementId, steps and their own technique links in position
 * order -- the execution order the cockpit renders, never reordered client-side. 404 means no
 * methodology is bound yet, not a request error: a caller reaching this from the cockpit renders a
 * bind picker (listMethodologies, bindEngagementMethodology) instead of a generic error state.
 * @param {string} engagementId @returns {Promise<MethodologyDetail>}
 */
export function getEngagementMethodology(engagementId) {
  return request("GET", `/engagements/${seg(engagementId)}/methodology`);
}

/**
 * Adopts a methodology for engagementId, replacing whatever was previously bound -- one methodology
 * per engagement.
 * @param {string} engagementId @param {{methodology_id: string}} input @returns {Promise<MethodologyDetail>}
 */
export function bindEngagementMethodology(engagementId, input) {
  return request("PUT", `/engagements/${seg(engagementId)}/methodology`, { body: input });
}

// ---------------------------------------------------------------------------------------------
// execution
// ---------------------------------------------------------------------------------------------

/**
 * A thin read of what has already been written -- one row per (asset, methodology step, technique)
 * with a status, in execution order. A (step, technique) pair with no row yet is simply absent; the
 * caller merges this against the adopted methodology's own full grid to render "not tested" for the
 * rest (the cockpit's own approach). Unwraps the wire envelope into a plain array, the same
 * ergonomics every other list* function in this module already gives a caller.
 * @param {string} engagementId @param {{asset_id: string}} filters @returns {Promise<ExecutionCoverage[]>}
 */
export function listExecutionCoverage(engagementId, filters) {
  return request("GET", `/engagements/${seg(engagementId)}/execution-coverage`, { query: filters }).then(
    (page) => page.items,
  );
}

/**
 * Finding counts by methodology step and by technique -- by_technique is the cockpit navigator's own
 * source for a technique row's finding-count badge, since ExecutionCoverage itself carries no count.
 * asset_id is optional; omitted means every asset of the engagement.
 * @param {string} engagementId @param {{asset_id?: string}} [filters] @returns {Promise<ExecutionRollup>}
 */
export function getExecutionRollup(engagementId, filters) {
  return request("GET", `/engagements/${seg(engagementId)}/execution-rollup`, { query: filters });
}

/**
 * Upserts one execution-coverage row by its natural key (asset, methodology step, technique). Status
 * not_tested or not_applicable requires a non-empty reason; the server returns a 422 with a
 * field-level `reason` error otherwise. Returns the written ExecutionCoverage row.
 * @param {string} engagementId
 * @param {{asset_id: string, methodology_step_id: string, technique_id: string, status: CoverageStatus,
 *   reason: string}} input
 * @returns {Promise<ExecutionCoverage>}
 */
export function setExecutionCoverage(engagementId, input) {
  return request("PUT", `/engagements/${seg(engagementId)}/execution-coverage`, { body: input });
}

// ---------------------------------------------------------------------------------------------
// coverage
// ---------------------------------------------------------------------------------------------

/**
 * @param {string} engagementId
 * @param {{asset_id?: string, framework_id?: string, status?: CoverageStatus, limit?: number}} [filters]
 * @returns {AsyncGenerator<{items: Coverage[], hasMore: boolean}, void, void>}
 */
export function listCoverage(engagementId, filters) {
  return paginate(`/engagements/${seg(engagementId)}/coverage`, filters);
}

/**
 * Rows previously set individually keep origin `manual` and are never overwritten here.
 * @param {string} engagementId
 * @param {{asset_id: string, category_id: string, status: CoverageStatus, reason?: string}} input
 * @returns {Promise<{written: number, preserved_manual: number}>}
 */
export function applyCoverageBulk(engagementId, input) {
  return request("POST", `/engagements/${seg(engagementId)}/coverage/bulk`, { body: input });
}

/**
 * Sets origin to `manual`, which protects the row from later bulk actions.
 * @param {string} coverageId @param {{status?: CoverageStatus, reason?: string}} patch
 * @returns {Promise<Coverage>}
 */
export function updateCoverage(coverageId, patch) {
  return request("PATCH", `/coverage/${seg(coverageId)}`, { body: patch });
}

/**
 * Upserts a single test case's coverage row by its natural key (engagement, asset, test case): the
 * row is created if none exists yet, updated if one does. Sets origin to `manual`, the same as
 * updateCoverage, but reachable before the row -- and its own coverageId -- exists at all.
 * @param {string} engagementId
 * @param {{asset_id: string, test_case_id: string, status: CoverageStatus, reason?: string}} input
 * @returns {Promise<Coverage>}
 */
export function setCoverageRow(engagementId, input) {
  return request("PUT", `/engagements/${seg(engagementId)}/coverage`, { body: input });
}

// ---------------------------------------------------------------------------------------------
// findings
// ---------------------------------------------------------------------------------------------

/**
 * @param {string} engagementId
 * @param {{asset_id?: string, severity?: Severity[], class?: FindingClass,
 *   verification_status?: VerificationStatus, disposition?: Disposition,
 *   publication_state?: PublicationState, overdue?: boolean, q?: string,
 *   sort?: ("severity"|"display_id"|"updated_at"|"remediation_due_on"), limit?: number}} [filters]
 * @returns {AsyncGenerator<{items: FindingSummary[], hasMore: boolean}, void, void>}
 */
export function listFindings(engagementId, filters) {
  return paginate(`/engagements/${seg(engagementId)}/findings`, filters);
}

/**
 * When libraryItemId is given, the content fields are copied from the library item at creation
 * time only; editing the library item afterwards never changes this finding (ADR 0006).
 * @param {string} engagementId @param {FindingInput} input @param {string} [libraryItemId]
 * @returns {Promise<Finding>}
 */
export function createFinding(engagementId, input, libraryItemId) {
  const body = libraryItemId ? { ...input, library_item_id: libraryItemId } : input;
  return request("POST", `/engagements/${seg(engagementId)}/findings`, { body });
}

/**
 * Copies finding_ids -- which must all belong to source_engagement_id, on the same client as
 * engagementId -- into engagementId as fresh retest stubs (task CLONE-B1). Content copies verbatim;
 * verification_status, disposition, the severity adjustment and remediation_due_days all reset. A
 * source finding whose own asset has no unambiguous name match in the target is skipped, not
 * imported, and reported in the response's own skipped list; any other failure imports nothing.
 * @param {string} engagementId @param {{source_engagement_id: string, finding_ids: string[]}} input
 * @returns {Promise<{imported: Finding[], skipped: {finding_id: string, reason: string}[]}>}
 */
export function importFindingsForRetest(engagementId, input) {
  return request("POST", `/engagements/${seg(engagementId)}/import-findings`, { body: input });
}

/** @param {string} findingId @returns {Promise<Finding>} */
export function getFinding(findingId) {
  return request("GET", `/findings/${seg(findingId)}`);
}

/**
 * Pre-fill fields for a "new finding from technique" form, resolved in the engagement's own report
 * locale (server-side) so they match what CreateFindingFromTechnique would freeze. technique_ref is
 * a technique's id or external_id. 404 means the ref names no technique.
 * @param {string} engagementId @param {string} techniqueRef
 * @returns {Promise<FindingFromTechniqueDefaults>}
 */
export function getFindingFromTechniqueDefaults(engagementId, techniqueRef) {
  return request("GET", `/engagements/${seg(engagementId)}/findings/from-technique/defaults`, {
    query: { technique_ref: techniqueRef },
  });
}

/**
 * Creates a finding from a technique the engagement's adopted methodology names. The server freezes
 * the technique snapshot, sets the origin ids, and marks the (asset, step, technique) coverage row
 * tested_with_finding, all in one transaction. Returns the full created Finding.
 * @param {string} engagementId
 * @param {FindingInput & {methodology_step_id: string, technique_id: string}} input
 * @returns {Promise<Finding>}
 */
export function createFindingFromTechnique(engagementId, input) {
  return request("POST", `/engagements/${seg(engagementId)}/findings/from-technique`, { body: input });
}

/**
 * Requires holding the edit lock. Never changes what the portal shows until publishFinding succeeds.
 * @param {string} findingId @param {FindingInput} input @returns {Promise<Finding>}
 */
export function updateFinding(findingId, input) {
  return request("PATCH", `/findings/${seg(findingId)}`, { body: input });
}

/**
 * Refused once the finding has been published: finding_revision is never deleted, so a published
 * finding has to stay. A finding that was never published is removed together with its own
 * retests, evidence (files included, not only rows), mappings and chain steps.
 * @param {string} findingId @returns {Promise<void>}
 */
export function deleteFinding(findingId) {
  return request("DELETE", `/findings/${seg(findingId)}`);
}

/**
 * @typedef {Object} FindingTechnique
 * @property {string} id
 * @property {string} technique_id
 * @property {string} technique_external_id
 * @property {string} technique_title
 * @property {string} methodology_step_id
 * @property {string} step_title
 * @property {number} step_position
 * @property {number} position 0 is the primary link; the rest are references, in the finding's own
 *   order.
 */

/**
 * The techniques a finding satisfies, in the finding's own order (task FINAL-2). Every link carries
 * its technique's and step's own names, so a caller rendering the list needs nothing else.
 * @param {string} findingId @returns {Promise<FindingTechnique[]>}
 */
export function listFindingTechniques(findingId) {
  return request("GET", `/findings/${seg(findingId)}/techniques`);
}

/**
 * Links a technique to a finding, under the methodology step it was run from, and marks that
 * coverage cell tested_with_finding. Never touches the finding's own content.
 *
 * Rejects with a 409 ApiError when the finding already links that technique under that step, and
 * with a 422 when the step does not run that technique in this engagement's methodology -- a link
 * names a coverage cell, and the server refuses to create one the plan does not have.
 * @param {string} findingId
 * @param {{technique_id: string, methodology_step_id: string}} input
 * @returns {Promise<FindingTechnique>}
 */
export function linkFindingTechnique(findingId, input) {
  return request("POST", `/findings/${seg(findingId)}/techniques`, { body: input });
}

/**
 * Unlinks one technique, closing the gap in the order so whatever was next becomes primary. The
 * step is required because the same technique can be linked under two steps, so a technique alone
 * does not name a link.
 * @param {string} findingId @param {string} techniqueId @param {string} methodologyStepId
 * @returns {Promise<void>}
 */
export function unlinkFindingTechnique(findingId, techniqueId, methodologyStepId) {
  return request("DELETE", `/findings/${seg(findingId)}/techniques/${seg(techniqueId)}`, {
    query: { methodology_step_id: methodologyStepId },
  });
}

/**
 * Acquires the lock, or renews it if the caller already holds it. First editor wins; an expired
 * lock is treated as absent and taken over. When another user holds a live lock, the rejected
 * promise carries an ApiError whose status is 409 and whose holder_display_name/holder_since
 * fields (api/openapi.yaml's FindingLockConflict) name who and since when.
 * @param {string} findingId @returns {Promise<FindingLock>}
 */
export function acquireFindingLock(findingId) {
  return request("POST", `/findings/${seg(findingId)}/lock`);
}

/** Releases the lock only if this session holds it, whatever the role (task LOCK-RELEASED-ON-LEAVE).
 *
 * This is what a client uses whenever nobody decided anything: switching away from a finding,
 * unmounting an editor, leaving the page. The same DELETE without only_mine is the API's force
 * release, which lets an admin take away a lock a colleague holds; it stays in api/openapi.yaml for
 * whoever means to call it, but this client has no function for it (task HYGIENE-2). An unused
 * export that forces someone else's lock was an invitation for the next automatic caller to pick the
 * wrong one.
 * @param {string} findingId @returns {Promise<void>} */
export function releaseOwnFindingLock(findingId) {
  return request("DELETE", `/findings/${seg(findingId)}/lock`, { query: { only_mine: true } });
}

/** The same release, sent so it survives the page going away.
 *
 * keepalive rather than navigator.sendBeacon: this is a DELETE and every state-changing request in
 * this client carries X-CSRF-Token, which sendBeacon cannot set (it only POSTs, with no headers of
 * its own). Accepting a beacon would mean a route that takes something other than the CSRF header,
 * which is loosening security for convenience.
 *
 * Best effort by construction: nothing awaits it, a rejection is swallowed, and an unreleased lock
 * still expires on its own.
 * @param {string} findingId */
export function releaseOwnFindingLockOnUnload(findingId) {
  const headers = {};
  const token = readCookie(CSRF_COOKIE_NAME);
  if (token) {
    headers[CSRF_HEADER_NAME] = token;
  }
  try {
    void fetch(buildURL(`/findings/${seg(findingId)}/lock`, { only_mine: true }), {
      method: "DELETE",
      credentials: "same-origin",
      headers,
      keepalive: true,
    }).catch(() => {});
  } catch {
    // Leaving the page is not a moment to raise anything: the TTL is the fallback.
  }
}

/**
 * Validates the draft first: an incomplete draft is refused and the previous revision stays intact
 * and visible to the client. Publishing with no content change does not create a second revision.
 * @param {string} findingId @param {string} [note]
 * @returns {Promise<{revision: FindingRevision, changed_fields: string[], unchanged: boolean}>}
 */
export function publishFinding(findingId, note) {
  return request("POST", `/findings/${seg(findingId)}/publish`, { body: note ? { note } : {} });
}

/** Newest first. @param {string} findingId @returns {Promise<FindingRevision[]>} */
export function listFindingRevisions(findingId) {
  return request("GET", `/findings/${seg(findingId)}/revisions`);
}

/**
 * @param {string} findingId @param {number} number
 * @returns {Promise<{from_number: number, to_number: number, changed_fields: string[]}>}
 */
export function diffFindingRevision(findingId, number) {
  return request("GET", `/findings/${seg(findingId)}/revisions/${seg(number)}/diff`);
}

/**
 * Independent of verification_status, which is derived from retests and is never writable. Any
 * value other than `none` requires a reason.
 * @param {string} findingId @param {{disposition: Disposition, reason?: string}} input
 * @returns {Promise<Finding>}
 */
export function setFindingDisposition(findingId, input) {
  return request("PUT", `/findings/${seg(findingId)}/disposition`, { body: input });
}

/**
 * @param {string} findingId @param {{severity_adjusted: Severity, reason: string}} input
 * @returns {Promise<Finding>}
 */
export function setSeverityAdjustment(findingId, input) {
  return request("PUT", `/findings/${seg(findingId)}/severity-adjustment`, { body: input });
}

/** @param {string} findingId @returns {Promise<void>} */
export function removeSeverityAdjustment(findingId) {
  return request("DELETE", `/findings/${seg(findingId)}/severity-adjustment`);
}

/**
 * The finding's whole classification as the Mappings card shows it: the pentester's own plus every
 * linked technique's, already normalized into one vocabulary, deduplicated, each entry saying which
 * of the two it came from.
 *
 * Read from the server rather than assembled here on purpose. The union used to be computed twice --
 * once in Go for what publication freezes and once in JavaScript for this card -- agreeing only
 * because the same rule had been written twice, and already disagreeing on labels. See
 * internal/httpapi's own getFindingMappingsHandler.
 * `excluded` comes back on its own list rather than mixed in: an excluded code is by definition not
 * part of what the finding is classified as, and every consumer of `entries` would otherwise have to
 * filter. It is returned at all so the editor can show what was excluded and offer to restore it --
 * a state that changes the deliverable and appears nowhere is the defect to avoid.
 * @param {string} findingId @returns {Promise<FindingMappings>}
 */
export function listFindingMappings(findingId) {
  return request("GET", `/findings/${seg(findingId)}/mappings`);
}

/** @param {string} findingId @param {Mapping[]} mappings @returns {Promise<Mapping[]>} */
export function replaceFindingMappings(findingId, mappings) {
  return request("PUT", `/findings/${seg(findingId)}/mappings`, { body: mappings });
}

/**
 * Replaces the whole set of inherited codes this finding excludes -- the same wholesale shape
 * replaceFindingMappings has, so restoring one code is sending the set without it.
 * @param {string} findingId @param {MappingKey[]} keys @returns {Promise<MappingKey[]>}
 */
export function replaceFindingMappingExclusions(findingId, keys) {
  return request("PUT", `/findings/${seg(findingId)}/mappings/exclusions`, { body: keys });
}

/** @param {string} findingId @returns {Promise<FindingComplianceControls>} */
export function getFindingComplianceControls(findingId) {
  return request("GET", `/findings/${seg(findingId)}/compliance-controls`);
}

/**
 * @param {string} findingId @param {ComplianceOverrideInput} input
 * @returns {Promise<FindingComplianceControls>}
 */
export function upsertComplianceOverride(findingId, input) {
  return request("PUT", `/findings/${seg(findingId)}/compliance-overrides`, { body: input });
}

/** @param {string} findingId @param {string} overrideId @returns {Promise<void>} */
export function removeComplianceOverride(findingId, overrideId) {
  return request("DELETE", `/findings/${seg(findingId)}/compliance-overrides/${seg(overrideId)}`);
}

/** @param {string} reportId @returns {Promise<ComplianceReviewFinding[]>} */
export function getComplianceReview(reportId) {
  return request("GET", `/reports/${seg(reportId)}/compliance-review`);
}

// ---------------------------------------------------------------------------------------------
// retests
// ---------------------------------------------------------------------------------------------

/** Oldest first. @param {string} findingId @returns {Promise<Retest[]>} */
export function listRetests(findingId) {
  return request("GET", `/findings/${seg(findingId)}/retests`);
}

/**
 * Recomputes the finding's verification status in the same transaction.
 * @param {string} findingId @param {RetestInput} input
 * @returns {Promise<{retest: Retest, verification_status: VerificationStatus}>}
 */
export function createRetest(findingId, input) {
  return request("POST", `/findings/${seg(findingId)}/retests`, { body: input });
}

/**
 * A retest has no draft state, so this is how a typo is fixed without disturbing the audit
 * narrative. Changing the result recomputes the verification status in the same transaction.
 * @param {string} retestId @param {RetestInput} input
 * @returns {Promise<{retest: Retest, verification_status: VerificationStatus}>}
 */
export function updateRetest(retestId, input) {
  return request("PATCH", `/retests/${seg(retestId)}`, { body: input });
}

/** Recomputes the verification status from the remaining cycles.
 * @param {string} retestId @returns {Promise<void>} */
export function deleteRetest(retestId) {
  return request("DELETE", `/retests/${seg(retestId)}`);
}

// ---------------------------------------------------------------------------------------------
// evidence
// ---------------------------------------------------------------------------------------------

/** @param {string} findingId @returns {Promise<Evidence[]>} */
export function listEvidence(findingId) {
  return request("GET", `/findings/${seg(findingId)}/evidence`);
}

/**
 * The declared content type and file name are ignored for every decision: type is detected from
 * magic bytes, images are re-encoded and metadata is stripped (docs/security.md section 5).
 * @param {string} findingId @param {File|Blob} file @param {string} [caption]
 * @returns {Promise<Evidence>}
 */
export function uploadEvidence(findingId, file, caption) {
  const form = new FormData();
  form.append("file", file);
  if (caption) form.append("caption", caption);
  return request("POST", `/findings/${seg(findingId)}/evidence`, { formData: form });
}

/**
 * The file itself is immutable: changing it means deleting and uploading again. Only caption and
 * position are editable here.
 * @param {string} evidenceId @param {{caption?: string, position?: number}} patch
 * @returns {Promise<Evidence>}
 */
export function updateEvidence(evidenceId, patch) {
  return request("PATCH", `/evidence/${seg(evidenceId)}`, { body: patch });
}

/** @param {string} evidenceId @returns {Promise<void>} */
export function deleteEvidence(evidenceId) {
  return request("DELETE", `/evidence/${seg(evidenceId)}`);
}

/**
 * Lets the pentester see exactly what the client will receive before publishing. 404 while no
 * rendition exists yet.
 * @param {string} evidenceId @returns {Promise<{blob: Blob, contentType: string, filename: string}>}
 */
export function getEvidenceRendition(evidenceId) {
  return requestBlob("GET", `/evidence/${seg(evidenceId)}/rendition`);
}

/** Internal surface only; the portal never serves originals, only flattened renditions.
 * @param {string} evidenceId @returns {Promise<{blob: Blob, contentType: string, filename: string}>} */
export function getEvidenceContent(evidenceId) {
  return requestBlob("GET", `/evidence/${seg(evidenceId)}/content`);
}

/**
 * evidenceContentURL returns the same URL getEvidenceContent fetches, as a plain string, for a page
 * that wants to hand a same-origin URL straight to an `<img src>` rather than fetch the bytes into a
 * Blob itself. This matters beyond convenience: CSP's `img-src 'self'` (docs/security.md section 11)
 * does not allow a `blob:` object URL, so an `<img>` fed from a Blob or ArrayBuffer is a CSP
 * violation waiting to happen the moment the browser actually tries to paint it -- pointing the
 * `<img>` at this same-origin URL directly is what CSP's own 'self' already allows, cookie
 * authentication included, since a browser always attaches cookies to an image request the same way
 * it does to a fetch.
 * @param {string} evidenceId @returns {string}
 */
export function evidenceContentURL(evidenceId) {
  return BASE_PATH + `/evidence/${seg(evidenceId)}/content`;
}

/**
 * Annotations stay editable; redactions are flattened destructively into the rendition only at
 * publication time.
 * @param {string} evidenceId @param {AnnotationShape[]} shapes @returns {Promise<Evidence>}
 */
export function setEvidenceAnnotation(evidenceId, shapes) {
  return request("PUT", `/evidence/${seg(evidenceId)}/annotation`, { body: { shapes } });
}

// ---------------------------------------------------------------------------------------------
// chains
// ---------------------------------------------------------------------------------------------

/** @param {string} engagementId @returns {Promise<AttackChain[]>} */
export function listAttackChains(engagementId) {
  return request("GET", `/engagements/${seg(engagementId)}/attack-chains`);
}

/**
 * Steps are ordered. The resulting severity is authored, not derived: chaining often yields a
 * severity higher than any single component.
 * @param {string} engagementId @param {AttackChainInput} input @returns {Promise<AttackChain>}
 */
export function createAttackChain(engagementId, input) {
  return request("POST", `/engagements/${seg(engagementId)}/attack-chains`, { body: input });
}

/** @param {string} chainId @param {AttackChainInput} input @returns {Promise<AttackChain>} */
export function updateAttackChain(chainId, input) {
  return request("PATCH", `/attack-chains/${seg(chainId)}`, { body: input });
}

/** @param {string} chainId @returns {Promise<void>} */
export function deleteAttackChain(chainId) {
  return request("DELETE", `/attack-chains/${seg(chainId)}`);
}

// ---------------------------------------------------------------------------------------------
// library
// ---------------------------------------------------------------------------------------------

/**
 * @param {{q?: string, tag?: string, limit?: number}} [filters]
 * @returns {AsyncGenerator<{items: LibraryItem[], hasMore: boolean}, void, void>}
 */
export function searchLibraryItems(filters) {
  return paginate("/library/items", filters);
}

/** @param {LibraryItemInput} input @returns {Promise<LibraryItem>} */
export function createLibraryItem(input) {
  return request("POST", "/library/items", { body: input });
}

/**
 * Bumps the item version. Never affects an existing finding: library content is copied into a
 * finding at creation time and never referenced afterwards.
 * @param {string} itemId @param {LibraryItemInput} input @returns {Promise<LibraryItem>}
 */
export function updateLibraryItem(itemId, input) {
  return request("PATCH", `/library/items/${seg(itemId)}`, { body: input });
}

/**
 * No "in use" guard: library_item_tag and library_item_mapping cascade with the item, and any
 * finding already created from it keeps its own content, only losing the provenance link.
 * @param {string} itemId @returns {Promise<void>}
 */
export function deleteLibraryItem(itemId) {
  return request("DELETE", `/library/items/${seg(itemId)}`);
}

// ---------------------------------------------------------------------------------------------
// profiles
// ---------------------------------------------------------------------------------------------

/** @returns {Promise<ReportProfile[]>} */
export function listReportProfiles() {
  return request("GET", "/report-profiles");
}

/** @param {ReportProfileInput} input @returns {Promise<ReportProfile>} */
export function createReportProfile(input) {
  return request("POST", "/report-profiles", { body: input });
}

/** @param {string} profileId @param {ReportProfileInput} input @returns {Promise<ReportProfile>} */
export function updateReportProfile(profileId, input) {
  return request("PATCH", `/report-profiles/${seg(profileId)}`, { body: input });
}

/** Refused for a built-in profile and for one assigned as an engagement's portal profile.
 * @param {string} profileId @returns {Promise<void>} */
export function deleteReportProfile(profileId) {
  return request("DELETE", `/report-profiles/${seg(profileId)}`);
}

/**
 * Sparse by design: only fields that depart from the profile default are stored. Resolution is
 * profile default, overridden by the exception when present.
 * @param {string} profileId @param {string} findingId @param {Object<string, boolean>} overrides
 * @returns {Promise<void>}
 */
export function setReportProfileOverrides(profileId, findingId, overrides) {
  return request("PUT", `/report-profiles/${seg(profileId)}/overrides/${seg(findingId)}`, { body: overrides });
}

// ---------------------------------------------------------------------------------------------
// reports
// ---------------------------------------------------------------------------------------------

/** Newest first. @param {string} engagementId @returns {Promise<GeneratedReport[]>} */
export function listGeneratedReports(engagementId) {
  return request("GET", `/engagements/${seg(engagementId)}/reports`);
}

/**
 * Generation is asynchronous: poll getGeneratedReport until status is `ready`.
 * @param {string} engagementId
 * @param {{profile_id: string, format: ReportFormat, document_kind?: ReportDocumentKind, locale?: string}} input
 * @returns {Promise<GeneratedReport>}
 */
export function generateReport(engagementId, input) {
  return request("POST", `/engagements/${seg(engagementId)}/reports`, { body: input });
}

/** Also carries the delivery manifest. @param {string} reportId @returns {Promise<GeneratedReport>} */
export function getGeneratedReport(reportId) {
  return request("GET", `/reports/${seg(reportId)}`);
}

/**
 * Generating is cheap and repeatable; releasing is a decision. Until this succeeds the artefact
 * does not exist for the client (the same principle as finding publication, ADR 0006).
 * @param {string} reportId @param {string} [releaseNotes] What changed in this version, optional.
 * @returns {Promise<GeneratedReport>}
 */
export function releaseReport(reportId, releaseNotes) {
  return request("POST", `/reports/${seg(reportId)}/release`, { body: { release_notes: releaseNotes ?? "" } });
}

/**
 * Removes the artefact from the portal. What the client already downloaded stays outside PEART's
 * control either way (docs/security.md section 13).
 * @param {string} reportId @returns {Promise<void>}
 */
export function withdrawReport(reportId) {
  return request("DELETE", `/reports/${seg(reportId)}/release`);
}

/** @param {string} reportId @returns {Promise<{blob: Blob, contentType: string, filename: string}>} */
export function downloadReport(reportId) {
  return requestBlob("GET", `/reports/${seg(reportId)}/download`);
}

/**
 * reportDownloadURL returns the same URL downloadReport fetches, as a plain string, for a page that
 * wants a plain `<a href>` download link instead of fetching the bytes into a Blob itself -- the
 * same shape web/portal/js/api.js's own reportDownloadURL already uses for the portal's reports tab,
 * and, like it, the one sanctioned way a page reaches this path without hand-building it.
 * @param {string} reportId @returns {string}
 */
export function reportDownloadURL(reportId) {
  return BASE_PATH + `/reports/${seg(reportId)}/download`;
}

/**
 * Imports the artefact an external signing provider returned for reportId, task
 * REPORT-SIGNED-IMPORT item 3. Requires the admin role; the report must already be released
 * (releaseReport). At most one signed artefact per report -- a second call fails (409) rather than
 * replacing the first. The file's bytes are stored exactly as received: never parsed, recoded or
 * executed, since recoding a signed PDF would break its own signature.
 * @param {string} reportId @param {File|Blob} file
 * @param {{provider: string, signed_at: string, reference?: string}} metadata provider and
 *   signed_at are required; reference is optional.
 * @returns {Promise<GeneratedReportSignature>}
 */
export function importReportSignature(reportId, file, metadata) {
  const form = new FormData();
  form.append("file", file);
  form.append("provider", metadata.provider);
  form.append("signed_at", metadata.signed_at);
  if (metadata.reference) form.append("reference", metadata.reference);
  return request("POST", `/reports/${seg(reportId)}/signature`, { formData: form });
}

// ---------------------------------------------------------------------------------------------
// admin
// ---------------------------------------------------------------------------------------------

/**
 * Requires the admin role.
 * @param {{engagement_id?: string, actor_user_id?: string, action?: string, since?: string,
 *   limit?: number}} [filters]
 * @returns {AsyncGenerator<{items: AuditEvent[], hasMore: boolean}, void, void>}
 */
export function listAuditEvents(filters) {
  return paginate("/audit-events", filters);
}

/**
 * @typedef {{class: string, severity: string, count: number}} FindingAttributionCount
 * @typedef {{user_id: string, display_name: string, is_active: boolean,
 *   counts: FindingAttributionCount[]}} FindingAttribution
 */

/**
 * The calling account's own finding attribution record. The account comes from the session, so
 * this route takes no parameter and cannot be pointed at anyone else.
 * @returns {Promise<FindingAttribution>}
 */
export function ownFindingStats() {
  return request("GET", "/auth/finding-stats");
}

/**
 * Requires the admin role. One record per internal account that has one; an account with nothing
 * counted is absent rather than listed as zero.
 * @returns {Promise<{accounts: FindingAttribution[]}>}
 */
export function allFindingStats() {
  return request("GET", "/finding-stats");
}
