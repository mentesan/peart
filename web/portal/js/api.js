// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only

/**
 * PEART client portal API client (api/openapi-portal.yaml). Every portal page that needs server
 * data goes through this module and nothing else. It is a new, independent client written against
 * the portal's own contract, not derived from web/js/api.js: the two APIs are separate documents
 * (ADR 0007) and this module shares no code with the internal surface's own client, per task 8.14's
 * acceptance line.
 *
 * This surface is read only for engagement/finding/report data: every route past the account
 * section below is a GET. Login, TOTP completion, logout, enrollment and task TOTP-PORTAL's own
 * self-service TOTP activation/deactivation are the exceptions -- the account's own state, never
 * content this surface reports on.
 */

const BASE_PATH = "/portal/api/v1";

// Must match internal/portal/middleware.go's csrfCookieName and csrfHeaderName exactly: the
// browser-side half of the same double-submit check. Deliberately distinct from the internal
// surface's own peart_csrf -- see that file's own doc comment for why.
const CSRF_COOKIE_NAME = "peart_portal_csrf";
const CSRF_HEADER_NAME = "X-CSRF-Token";

// ---------------------------------------------------------------------------------------------
// Errors
// ---------------------------------------------------------------------------------------------

/**
 * @typedef {Object} Problem RFC 9457 problem detail: this API's single error shape.
 * @property {string} [type]
 * @property {string} [title]
 * @property {number} status
 * @property {string} [detail] Never leaks a file path, version or other internal detail.
 * @property {string} [instance]
 */

/**
 * ApiError is the one shape every rejected call from this module throws, whether the server sent a
 * well-formed application/problem+json body or the response could not be parsed as one at all. A
 * page only ever needs to handle this one type.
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
  }
}

/**
 * apiErrorMessage returns the best message a failed call carries for display: err.detail ||
 * err.title for an ApiError, or the caller's own fallback for anything else (a network failure, a
 * thrown non-Error value). Unlike the internal surface's own web/js/api.js copy of this function,
 * there is no errors[] to prefer here: this portal's own Problem never carries per-field detail
 * (internal/portal/problem.go's own doc comment -- "the portal has no route that accepts a
 * multi-field payload"), so err.detail already is the most specific text available.
 * @param {unknown} err @param {string} fallback @returns {string}
 */
export function apiErrorMessage(err, fallback) {
  if (err instanceof ApiError) {
    return err.detail || err.title || fallback;
  }
  return fallback;
}

/**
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

/** isSafeMethod mirrors internal/portal/middleware.go's own isSafeMethod: only these three never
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
 * api/openapi-portal.yaml's array query parameters use. */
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
 * header to every state-changing request and turns a non-2xx response into an ApiError before any
 * caller sees it.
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
 * request is the JSON path nearly every function below uses: a JSON body in, a JSON body out, 204
 * or a non-JSON content type both decoding to undefined.
 * @param {string} method
 * @param {string} path
 * @param {{query?: Record<string, unknown>, body?: unknown}} [options]
 * @returns {Promise<any>}
 */
async function request(method, path, options = {}) {
  const headers = {};
  /** @type {BodyInit | undefined} */
  let payload;
  if (options.body !== undefined) {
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
 * requestBlob is for the two endpoints that answer with a file: evidence renditions and report
 * downloads, never JSON.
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
 * paginate is the one place this module ever follows next_cursor. Not exported: listFindings is
 * the only sanctioned way to reach it.
 *
 * The loop below was written against a server that always answered next_cursor: null, so it ran
 * once and stopped, and every caller believed the first page was the whole list. The server now
 * sends a cursor exactly when there is more (task WHAT-THE-LIST-LEAVES-OUT-IT-ANNOUNCES), and this
 * generator needed no change to start telling the truth -- which is the argument for having written
 * it as a real generator in the first place.
 *
 * A cursor is opaque and is sent back exactly as it arrived. Nothing here inspects or builds one:
 * the server refuses a token that fails its own checksum, or one issued under different filters,
 * with a 400, and that refusal is meant to surface rather than be retried without the cursor. Those
 * two are the only causes; a list that gains or loses findings mid-walk is not one of them, because
 * the cursor names a place in the order rather than a count of what came before it.
 * @param {string} path
 * @param {Record<string, unknown>} [params]
 * @returns {AsyncGenerator<any[], void, void>}
 */
async function* paginate(path, params = {}) {
  /** @type {string | undefined} */
  let cursor;
  while (true) {
    const page = await request("GET", path, { query: { ...params, cursor } });
    yield page.items;
    if (!page.next_cursor) return;
    cursor = page.next_cursor;
  }
}

/**
 * collectAllPages exhausts a list* function's async generator into one flat array. Exported, unlike
 * paginate itself, for a page that wants the complete set rather than incremental loading.
 * @template T
 * @param {AsyncGenerator<T[], void, void>} pager
 * @returns {Promise<T[]>}
 */
export async function collectAllPages(pager) {
  const all = [];
  for await (const page of pager) {
    all.push(...page);
  }
  return all;
}

// ---------------------------------------------------------------------------------------------
// Shared enums (api/openapi-portal.yaml components/schemas)
// ---------------------------------------------------------------------------------------------

/** @typedef {("critical"|"high"|"medium"|"low"|"info")} Severity */
/** @typedef {("vulnerability"|"observation"|"defect")} FindingClass */
/** @typedef {("open"|"partially_fixed"|"fixed"|"reopened")} VerificationStatus */
/** @typedef {("none"|"risk_accepted"|"false_positive"|"out_of_scope")} Disposition */
/** @typedef {("effective"|"partially_effective"|"ineffective")} RetestResult */
/** @typedef {("pdf"|"markdown"|"xlsx")} ReportFormat */

// ---------------------------------------------------------------------------------------------
// Shared object schemas
// ---------------------------------------------------------------------------------------------

/**
 * @typedef {Object} PortalSession
 * @property {string} user_id
 * @property {string} display_name
 * @property {string} client_name
 * @property {string} locale
 * @property {string} expires_at
 * @property {boolean} totp_enabled
 */

/**
 * @typedef {Object} PortalAsset
 * @property {string} id
 * @property {string} name
 * @property {string} kind
 */

/**
 * @typedef {Object} PortalEngagement
 * @property {string} id
 * @property {string} code
 * @property {string} title
 * @property {?string} starts_on
 * @property {?string} ends_on
 * @property {?string} test_window_start
 * @property {?string} test_window_end
 * @property {string} timezone
 * @property {string} scope_text
 * @property {string} methodology_text
 * @property {PortalAsset[]} assets
 * @property {Record<string, number>} finding_counts Counts of published findings by severity.
 */

/**
 * @typedef {Object} PortalFindingSummary
 * @property {string} id
 * @property {string} engagement_id
 * @property {string} display_id
 * @property {string} asset_id
 * @property {string} title
 * @property {FindingClass} class
 * @property {Severity} severity
 * @property {?string} severity_adjusted
 * @property {VerificationStatus} verification_status
 * @property {Disposition} disposition
 * @property {?string} remediation_due_on
 * @property {boolean} under_revision True while the consultancy is editing. No further detail.
 * @property {string} published_at
 */

/**
 * @typedef {Object} PortalMapping
 * @property {string} taxonomy
 * @property {string} code
 * @property {string} label
 */

/**
 * @typedef {Object} PortalEvidenceRef Rendition metadata only, never the original file.
 * @property {string} rendition_id
 * @property {string} kind
 * @property {string} caption
 * @property {number} position
 */

/**
 * @typedef {Object} PortalRetest
 * @property {string} performed_on
 * @property {RetestResult} result
 * @property {string} notes
 * @property {PortalEvidenceRef[]} evidence
 */

/**
 * @typedef {PortalFindingSummary & {
 *   severity_adjust_reason: string, cvss_vector: ?string, cvss_score: ?number,
 *   disposition_reason: string, executive_summary: string, technical_description: string,
 *   recommendation: string, references_note: string, defense_note: string, deepening_impact: string, chain_note: string,
 *   mappings: PortalMapping[], evidence: PortalEvidenceRef[], retests: PortalRetest[],
 *   revision_number: number
 * }} PortalFinding
 */

/**
 * @typedef {Object} PortalNotification Identifier and classification only, never content -- the
 * portal builds the link to the finding or report page itself, from type, subject_id and
 * engagement_id, rather than the response naming a URL.
 * @property {string} id
 * @property {("finding_published"|"report_ready")} type
 * @property {string} engagement_id
 * @property {string} code The engagement's own code, for a human-readable label.
 * @property {string} subject_id The finding or report this notification is about.
 * @property {?string} display_id The finding's display_id, only for type "finding_published".
 * @property {?Severity} severity The severity frozen at publish time, null for "report_ready".
 * @property {string} occurred_at
 */

/**
 * @typedef {Object} PortalReport
 * @property {string} id
 * @property {ReportFormat} format
 * @property {"full"|"retest_summary"} document_kind
 * @property {string} locale
 * @property {number} size_bytes
 * @property {string} sha256 Names whichever bytes this milestone actually serves: the signed
 *   artefact's own hash when signed is true, the PEART-generated one otherwise.
 * @property {string} generated_at
 * @property {boolean} signed task REPORT-SIGNED-IMPORT: true when this milestone has an
 *   externally-signed artefact imported; downloading it returns that artefact's own bytes.
 * @property {string} signed_provider External signing provider's own name. Empty unless signed.
 * @property {string} signed_at Operator-supplied, not verified by PEART. Empty unless signed.
 */

// ---------------------------------------------------------------------------------------------
// auth
// ---------------------------------------------------------------------------------------------

/**
 * @param {{email: string, password: string}} credentials
 * @returns {Promise<{totp_required: boolean, challenge_id?: string}>}
 */
export function login(credentials) {
  return request("POST", "/auth/login", { body: credentials });
}

/**
 * @param {{challenge_id: string, code: string}} input
 * @returns {Promise<PortalSession>}
 */
export function completeTotp(input) {
  return request("POST", "/auth/totp", { body: input });
}

/** @returns {Promise<PortalSession>} */
export function getSession() {
  return request("GET", "/auth/session");
}

/** Idempotent: succeeds even with no active session. @returns {Promise<void>} */
export function logout() {
  return request("DELETE", "/auth/session");
}

/**
 * Looks up a portal invite token -- task 11.5's own enroll.html, reached from the raw token an
 * administrator hands over through a trusted channel, the internal surface's own equivalent
 * mechanism (user-list.js's own doc comment on why this surface cannot build the link itself).
 * @param {{token: string}} input
 * @returns {Promise<{email: string, pending_token: string}>}
 */
export function beginEnrollment(input) {
  return request("POST", "/auth/enroll", { body: input });
}

/**
 * Sets the invited account's first password and, on success, signs it in directly -- the same
 * session shape a fresh login would produce.
 * @param {{token: string, pending_token: string, password: string}} input
 * @returns {Promise<PortalSession>}
 */
export function confirmEnrollment(input) {
  return request("POST", "/auth/enroll/confirm", { body: input });
}

// ---------------------------------------------------------------------------------------------
// account (task TOTP-PORTAL: self-service TOTP, opt in, never required)
// ---------------------------------------------------------------------------------------------

/**
 * Generates a fresh secret for the caller's own account and returns it packed into pending_token
 * plus a provisioning_uri for a QR code. Nothing is written to the account yet.
 * @returns {Promise<{pending_token: string, provisioning_uri: string}>}
 */
export function beginTOTPActivation() {
  return request("POST", "/auth/totp/activation");
}

/**
 * The second step beginTOTPActivation's own pending_token exists for: only once code checks out
 * does the account actually gain TOTP.
 * @param {{pending_token: string, code: string}} input
 * @returns {Promise<void>}
 */
export function confirmTOTPActivation(input) {
  return request("POST", "/auth/totp/activation/confirm", { body: input });
}

/** The caller's own self-service "desativar", while already signed in. @returns {Promise<void>} */
export function disableTOTP() {
  return request("DELETE", "/auth/totp/activation");
}

// ---------------------------------------------------------------------------------------------
// meta
// ---------------------------------------------------------------------------------------------

/** @returns {Promise<{status?: string}>} */
export function healthz() {
  return request("GET", "/healthz");
}

// ---------------------------------------------------------------------------------------------
// engagements
// ---------------------------------------------------------------------------------------------

/** Scope comes from the session, never from a parameter. @returns {Promise<PortalEngagement[]>} */
export function listEngagements() {
  return request("GET", "/engagements");
}

/** An engagement of another client answers not found, never forbidden.
 * @param {string} engagementId @returns {Promise<PortalEngagement>} */
export function getEngagement(engagementId) {
  return request("GET", `/engagements/${seg(engagementId)}`);
}

// ---------------------------------------------------------------------------------------------
// findings
// ---------------------------------------------------------------------------------------------

/**
 * @param {string} engagementId
 * @param {{severity?: Severity[], class?: FindingClass, verification_status?: VerificationStatus,
 *   limit?: number}} [filters]
 * @returns {AsyncGenerator<PortalFindingSummary[], void, void>}
 */
export function listFindings(engagementId, filters) {
  return paginate(`/engagements/${seg(engagementId)}/findings`, filters);
}

/**
 * Returns the latest published revision. While the consultancy is editing, this keeps returning
 * the same content, with under_revision true and no further detail.
 * @param {string} findingId @returns {Promise<PortalFinding>}
 */
export function getFinding(findingId) {
  return request("GET", `/findings/${seg(findingId)}`);
}

/**
 * declareFix records what this client says they did about a finding: the one write of content this
 * surface has (ADR 0021). Append-only on the server, so calling it again adds a statement and
 * replaces nothing, and "withdrawn" is how a claim is taken back.
 *
 * It changes nothing the report asserts. verification_status comes from a retest and disposition is
 * the consultancy's own; neither moves because of this call.
 * @param {string} findingId
 * @param {{state: "fixed"|"mitigated"|"withdrawn", note?: string}} declaration
 * @returns {Promise<{state: string, note: string, declared_at: string, declared_by_label: string}>}
 */
export function declareFix(findingId, declaration) {
  return request("POST", `/findings/${seg(findingId)}/fix-declaration`, { body: declaration });
}

// ---------------------------------------------------------------------------------------------
// evidence
// ---------------------------------------------------------------------------------------------

/**
 * renditionURL returns the same URL a rendition's bytes are served from, as a plain string, for an
 * `<img src>` to reference directly rather than fetching a Blob into an object URL: CSP's
 * `img-src 'self'` does not allow `blob:`, and a same-origin URL already carries the session
 * cookie the way a normal image request does.
 * @param {string} renditionId @returns {string}
 */
export function renditionURL(renditionId) {
  return BASE_PATH + `/evidence/${seg(renditionId)}`;
}

// ---------------------------------------------------------------------------------------------
// reports
// ---------------------------------------------------------------------------------------------

/** Newest first, released artefacts only. @param {string} engagementId @returns {Promise<PortalReport[]>} */
export function listReports(engagementId) {
  return request("GET", `/engagements/${seg(engagementId)}/reports`);
}

/** @param {string} reportId @returns {Promise<{blob: Blob, contentType: string, filename: string}>} */
export function downloadReport(reportId) {
  return requestBlob("GET", `/reports/${seg(reportId)}/download`);
}

/**
 * reportDownloadURL returns the same URL downloadReport fetches, as a plain string, for a page
 * that wants a plain `<a href>` download link instead of fetching the bytes into a Blob itself --
 * the same reasoning renditionURL documents, and, like it, the one sanctioned way a page reaches
 * this path without hand-building it.
 * @param {string} reportId @returns {string}
 */
export function reportDownloadURL(reportId) {
  return BASE_PATH + `/reports/${seg(reportId)}/download`;
}

// ---------------------------------------------------------------------------------------------
// notifications
// ---------------------------------------------------------------------------------------------

/** The logged-in client's own notifications, newest first. @returns {Promise<PortalNotification[]>} */
export function listNotifications() {
  return request("GET", "/notifications");
}
