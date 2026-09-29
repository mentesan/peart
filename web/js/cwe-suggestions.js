// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only

/**
 * CWE entries offered as suggestions when curating a finding's own mappings: the cause-and-defence
 * layer the technique catalogue deliberately does not carry. A technique names the weakness it
 * hunts; whether a given finding is also a story about input validation or about output encoding is
 * a judgement about that finding, and publication would otherwise inherit the generic code into
 * every finding of that technique (internal/store's own unionFindingMappings freezes the union of
 * inherited and curated, so anything added to a technique reaches all of them).
 *
 * Titles are MITRE's own, in English, the same way the technique catalogue stores them: a CWE mapping
 * keeps id plus title, and the URL derives from the id. Every one below was read from
 * cwe.mitre.org/data/definitions/<id>.html rather than recalled.
 *
 * On abstraction, for whoever reviews this list next. CWE-707 and CWE-693 are Pillars, the most
 * abstract level, and they are here precisely because they are the defence axis a pentester wants to
 * name when the failure is architectural; for the concrete weakness the technique's own catalogue
 * already answers. Do not add another Pillar without that same argument.
 *
 * On MITRE's mapping guidance, which is worth knowing before anyone "corrects" this list: MITRE
 * marks CWE-20, CWE-707, CWE-693 and CWE-345 DISCOURAGED, and CWE-116 and CWE-602
 * ALLOWED-WITH-REVIEW, for mapping real-world vulnerabilities. That guidance is aimed at
 * vulnerability databases classifying a CVE for trend analysis, where a high-level code loses the
 * information a specific one would carry. This list is a different job: a pentester saying, in a
 * report, which defence failed. Kept deliberately, not by oversight -- only CWE-1173 and CWE-807 are
 * plainly ALLOWED, and a list trimmed to those two would drop the whole axis this exists for.
 *
 * Suggestions only: the code field stays free text, so any other CWE is still one keystroke away.
 */
export const CWE_SUGGESTIONS = [
  { code: "CWE-20", title: "Improper Input Validation" },
  { code: "CWE-116", title: "Improper Encoding or Escaping of Output" },
  { code: "CWE-707", title: "Improper Neutralization" },
  { code: "CWE-693", title: "Protection Mechanism Failure" },
  { code: "CWE-1173", title: "Improper Use of Validation Framework" },
  { code: "CWE-602", title: "Client-Side Enforcement of Server-Side Security" },
  { code: "CWE-807", title: "Reliance on Untrusted Inputs in a Security Decision" },
  { code: "CWE-345", title: "Insufficient Verification of Data Authenticity" },
];
