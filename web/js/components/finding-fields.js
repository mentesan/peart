// @ts-check

// CONTENT_FIELD_KEYS are FindingInput's plain string fields (api/openapi.yaml); always sendable as
// an empty string with no ambiguity, per this codebase's own convention that "empty" and "not
// informed" are the same thing for text (GeneratedReport.error's doc comment states this explicitly;
// api.js's FindingInput typedef mirrors it here). Labels come from labels.js's shared fieldLabels().
// Exported so finding-editor.js, finding-create.js and finding-content-preview.js all show and
// group exactly the same set of fields, never a second, hand-maintained list that could quietly
// drift from this one -- moved out of finding-editor.js itself (Fase 22's own follow-up, "a tela de
// apresentação deve ser sempre esse novo formato") once finding-content-preview.js needed this list
// too and importing it from finding-editor.js would have made the two modules import each other.
//
// Order past the first four (always visible; see ALWAYS_VISIBLE_CONTENT_FIELD_COUNT) is Fase 22's
// own "organize da maior para menor probabilidade de preenchimento": exploitation_steps and
// reproduction_checklist are close to always filled for a real vulnerability, defense_note not far
// behind; deepening_impact, chain_note, objection_draft and presentation_notes are each real but
// occasional. This is a judgement call, not something measured -- it only needs to be roughly right,
// since EXTRA_FIELD_TIER1_COUNT's own point is to open the likelier ones first, not to rank them
// exactly. references_note (Fase 23) was reported to belong right before exploitation_steps, ahead
// of that whole ranking -- inserted there literally, which is also what bumped defense_note out of
// tier 1 and into tier 2 as an automatic consequence of tier grouping being a plain slice of this
// array, not a hand-curated membership list.
//
// The first four are in the order they are shown, changed by task EDITOR-REDESIGN on the operator's
// own reading order: technical description first (what was found), then executive summary (what it
// means to the client), then risk, then recommendation. Only those four moved among themselves --
// the same five names still sit before index 5, so tier 1 and tier 2 keep exactly the members they
// had, which is what makes this a display change and not a regrouping.
//
// risk (task FIELD-RISK) is inserted at index 2, between technical_description and recommendation --
// not appended -- because finding-editor.js's and finding-create.js's own primary block is a
// hand-written two-column layout, not a generic slice of this array (it renders
// technical_description, executive_summary, recommendation and references_note by name); only the
// collapsible "Campos extra" tiers below the primary block are actual slices of CONTENT_FIELD_KEYS.
// Inserting risk without moving anything already-primary out of position, and bumping
// ALWAYS_VISIBLE_CONTENT_FIELD_COUNT from 3 to 4 alongside it, keeps tier1/tier2 exactly the field
// sets they were before this task -- recommendation stays inside the always-visible region instead of
// sliding into tier1, which would otherwise render it a second time (once by the hand-written primary
// layout, once by the tier1 loop) the moment a new field pushed it past index 2.
export const CONTENT_FIELD_KEYS = [
  "technical_description",
  "executive_summary",
  "risk",
  "recommendation",
  "references_note",
  "exploitation_steps",
  "reproduction_checklist",
  "defense_note",
  "deepening_impact",
  "chain_note",
  "objection_draft",
  "presentation_notes",
];

// Task 16.4's own feedback: ten open textareas at once made the edit form the "campos ocupando toda
// a tela" complaint by itself. The first four of CONTENT_FIELD_KEYS -- the ones every finding needs
// for a minimally usable report, risk included as of task FIELD-RISK -- always render open; the rest
// render collapsed by default (a button, not a textarea's worth of space) and expand on demand. This
// slices CONTENT_FIELD_KEYS itself rather than naming the fields again, so the two lists can never
// quietly drift apart.
export const ALWAYS_VISIBLE_CONTENT_FIELD_COUNT = 4;

// Fase 22's own two-level "Campos extra": the seven fields past ALWAYS_VISIBLE_CONTENT_FIELD_COUNT
// split into a first tier of the three likeliest (its own row of 3) and a second tier of the four
// least likely (its own row of 4), each behind its own toggle -- opening the first does not force
// the second open too, since the fields behind it are, by construction, the ones least often worth
// the extra screen space.
export const EXTRA_FIELD_TIER1_COUNT = 3;

// DEFAULT_REMEDIATION_DUE_DAYS mirrors internal/domain.Severity.DefaultRemediationDueDays exactly
// (types.go): store.CreateFinding already applies this server side when the caller sends no
// explicit value, but Fase 21 also needs it client side -- changing Severity on an already-open
// form has to overwrite whatever remediation_due_days currently holds (even a value the pentester
// typed themselves) with the new severity's own default, since a stale window from the old severity
// is actively misleading, not a preference worth preserving across the change.
export const DEFAULT_REMEDIATION_DUE_DAYS = {
  critical: 7,
  high: 15,
  medium: 30,
  low: 60,
  info: 90,
};

// PUBLISH_REQUIRED_FIELDS mirrors domain.FindingSnapshot.Validate (internal/domain/revision.go)
// exactly: the four a finding must carry before it may be published. Both the editor and the
// creation form mark them, so the refusal is not the first time anyone hears about it -- and they
// mark nothing else, because a "required" with no rule behind it teaches people to ignore the ones
// that have one. Here rather than in either component for the same reason CONTENT_FIELD_KEYS is
// here: one list, or the two surfaces drift.
export const PUBLISH_REQUIRED_FIELDS = new Set([
  "title", "executive_summary", "technical_description", "recommendation",
]);
