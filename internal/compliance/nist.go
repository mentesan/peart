// SPDX-License-Identifier: AGPL-3.0-only

// Package compliance relates a testing weakness (CWE) to a compliance framework's own controls, from
// a versioned, human-curated crosswalk -- never a certification, and never derived or guessed by this
// codebase. Task COMPLIANCE-NIST-SLICE's own principle: "relacionar, não certificar; derivar, não
// mapear à mão." This first slice ships one crosswalk, CWE -> NIST SP 800-53 rev5
// (catalogs/crosswalks/cwe-nist-800-53-rev5-1.0.yaml, curated and frozen with a certified DPO); a
// future slice may add others (ISO 27001, CIS, LGPD), each its own crosswalk file and, likely, its
// own Go type here, since a control id's own shape and a framework's own header fields are not
// guaranteed to generalise across frameworks the way this package's name might suggest.
package compliance

import (
	"fmt"
	"regexp"

	"github.com/mentesan/peart/catalogs"
	"gopkg.in/yaml.v3"
)

// nistCrosswalkFile is the embedded CWE -> NIST 800-53 crosswalk's own file name under
// catalogs/crosswalks/ -- the only crosswalk this slice ships.
const nistCrosswalkFile = "cwe-nist-800-53-rev5-1.0.yaml"

// FrameworkNIST80053 is the framework identifier this codebase writes, everywhere a compliance
// control needs to be tagged by which framework it belongs to: Override.Framework,
// ComposedControl.Framework, and compliance_control_override.framework (task
// COMPLIANCE-OVERRIDE-CHECKPOINT). A plain string, not an enum -- override.go's own ComposeControls
// takes framework as an opaque label, never branches on its value, so a future ISO 27001 or LGPD
// slice only ever needs its own constant here, never a change to how composition itself works.
const FrameworkNIST80053 = "NIST-800-53"

// NISTControlIDPattern is a well-formed NIST 800-53 rev5 control id's own shape: two uppercase
// letters, a dash, digits, and an optional parenthesised enhancement number (AC-3, SI-10(6),
// IA-2(8)). Exported for internal/httpapi's own override-body validation (task
// COMPLIANCE-OVERRIDE-CHECKPOINT) to check a specialist-supplied control id against before it ever
// reaches storage, the same "recusada na validação, não como um erro 500 opaco" reasoning
// validateMappings already gives finding_mapping.taxonomy; nist_test.go's own crosswalk-integrity
// check uses this identical pattern against every control the shipped crosswalk itself derives.
var NISTControlIDPattern = regexp.MustCompile(`^[A-Z]{2}-\d+(\(\d+\))?$`)

// NISTLink is one entry of NISTCrosswalk.Mappings: one CWE related to one or more NIST 800-53
// controls, exactly the per-link schema the crosswalk file's own header documents (the DPO's own
// proposal). Relation is "mitigates" or "supports"; Confidence is "high" or "conditional"; Condition
// is set only when Confidence is "conditional" -- the context in which the link holds, stated rather
// than implied, since a conditional link a report cannot explain the condition of is not honestly
// reportable at all.
type NISTLink struct {
	CWE           string   `yaml:"cwe"`
	Controls      []string `yaml:"controls"`
	Relation      string   `yaml:"relation"`
	Confidence    string   `yaml:"confidence"`
	Condition     string   `yaml:"condition,omitempty"`
	Justification string   `yaml:"justification"`
}

// NISTCrosswalk is the parsed CWE -> NIST SP 800-53 crosswalk. Version is the crosswalk's own
// citable version (a report's provenance line cites this, never a git commit or a file's mtime);
// NISTRevision names which NIST SP 800-53 revision Mappings' own control ids come from. CWEVersion
// (task COMPLIANCE-PROVENANCE-LICENSE) names which MITRE CWE version Mappings' own cwe ids were
// checked against -- fixed here, in the data, rather than hard-coded in any writer that cites it, so
// a future crosswalk revision that moves to a newer CWE release only ever needs to change this file.
type NISTCrosswalk struct {
	Version      string     `yaml:"version"`
	NISTRevision string     `yaml:"nist_revision"`
	CWEVersion   string     `yaml:"cwe_version"`
	Mappings     []NISTLink `yaml:"mappings"`
}

// LoadNISTCrosswalk parses the embedded CWE -> NIST SP 800-53 crosswalk. It does no more than parse
// and check the result is non-empty -- deeper validation (every CWE well-formed, every control id
// well-formed, every conditional link carries a condition, every CWE the technique catalogue actually
// uses is either mapped or named as a deliberate blank) belongs to nist_test.go, which runs once
// against known, checked-in content, not to every process that loads it at runtime -- the same split
// internal/techniques.Load's own doc comment describes for that catalogue.
func LoadNISTCrosswalk() (NISTCrosswalk, error) {
	data, err := catalogs.CrosswalksFS.ReadFile("crosswalks/" + nistCrosswalkFile)
	if err != nil {
		return NISTCrosswalk{}, fmt.Errorf("compliance: read %s: %w", nistCrosswalkFile, err)
	}
	var cw NISTCrosswalk
	if err := yaml.Unmarshal(data, &cw); err != nil {
		return NISTCrosswalk{}, fmt.Errorf("compliance: parse %s: %w", nistCrosswalkFile, err)
	}
	if len(cw.Mappings) == 0 {
		return NISTCrosswalk{}, fmt.Errorf("compliance: %s has no mappings", nistCrosswalkFile)
	}
	return cw, nil
}
