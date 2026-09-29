// SPDX-License-Identifier: AGPL-3.0-only

package framework

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/mentesan/peart/internal/content"
	"gopkg.in/yaml.v3"
)

// Limits bounding a single catalogue file, all named in docs/framework-format.md section 5 step 3
// ("limites estruturais"). Categories and test cases comfortably fit "de cem a trezentas entradas"
// (section 2) in the catalogues this format was designed for; these ceilings are an order of
// magnitude above that, generous for a genuinely large methodology while still bounding the work
// Import does on a file nobody has reviewed yet.
const (
	// MaxCatalogueBytes bounds the raw file, checked before any decoding happens (section 5 step
	// 1). A catalogue is authored text, not a binary upload: a few megabytes is already an
	// enormous methodology document.
	MaxCatalogueBytes = 4 << 20 // 4 MiB

	MaxCategories     = 200
	MaxTestCasesTotal = 5000
	// MaxTitleBytes is deliberately much smaller than content.DefaultMaxFieldBytes: a test title
	// is meant to be a short label, not a paragraph -- Description is the field for detail. It is
	// not as small as "one line" first suggested, though: the real OWASP ASVS 5.0.0 release (task
	// 9.3, tools/asvs-import) has no separate short-title field at all, only one requirement
	// sentence per entry, the longest of which is 620 bytes -- so this has to accommodate a real
	// official source's own only available title text, not an idealised one-line label.
	MaxTitleBytes       = 1000
	MaxDescriptionBytes = content.DefaultMaxFieldBytes
)

// Errors Import returns. Each corresponds to one numbered step of docs/framework-format.md section
// 5; a caller mapping this to an HTTP 422 response can use errors.Is against any of these for a
// field-level message, and errors.Join lets more than one problem surface from steps 3, 5 and 6,
// which each scan the whole file rather than stopping at the first offense.
var (
	ErrTooLarge            = errors.New("framework: catalogue file exceeds the size limit")
	ErrMalformed           = errors.New("framework: catalogue file is not valid for this format")
	ErrUnknownField        = errors.New("framework: catalogue file has an unrecognised field")
	ErrAnchorOrAlias       = errors.New("framework: catalogue file uses a YAML anchor or alias, which is refused")
	ErrStructuralLimit     = errors.New("framework: catalogue file exceeds a structural limit")
	ErrUnsupportedSchema   = errors.New("framework: catalogue file declares an unsupported schema")
	ErrDuplicateCode       = errors.New("framework: catalogue file has a duplicate code")
	ErrAttributionRequired = errors.New("framework: catalogue file's licence requires attribution, and none was given")
	ErrMissingField        = errors.New("framework: catalogue file is missing a required field")
)

// noAttributionRequired are SPDX licence identifiers this package treats as not requiring
// attribution: public domain dedications, and the empty string, which means the catalogue names no
// external licence at all (an original work, docs/framework-format.md section 7's own example is
// exactly this shape). Every other non-empty licence -- including permissive ones like Apache-2.0 or
// MIT that only require notice retention rather than a rendered credit line -- is treated as
// requiring Source.Attribution, the conservative reading: asking a contributor for one sentence of
// attribution costs nothing, and the failure mode of assuming a licence needs none when it does is
// a real compliance problem discovered at the worst time (docs/framework-format.md section 7's own
// "não sou advogado, e vale confirmar antes da primeira publicação").
var noAttributionRequired = map[string]bool{
	"":          true,
	"CC0-1.0":   true,
	"Unlicense": true,
}

// Import parses and validates data as a catalogue file, in the exact order
// docs/framework-format.md section 5 specifies, each step gating the next: a file that fails size
// checking is never decoded, a file that fails decoding never reaches structural limits, and so on
// through schema, code uniqueness and attribution. It touches no database and makes no network
// call; validateCatalogueIdentity against an existing installation (section 5 step 7, "conflito de
// identidade") is deferred to whatever layer actually has a database connection to check against.
func Import(data []byte) (*Catalogue, error) {
	// Step 1: size, before any decoding.
	if len(data) > MaxCatalogueBytes {
		return nil, fmt.Errorf("%w: %d bytes, limit is %d", ErrTooLarge, len(data), MaxCatalogueBytes)
	}

	// Anchors and aliases are refused on the raw node tree, independent of and before the typed,
	// strict-fields decode below: an alias is syntactically valid YAML that decode would happily
	// walk into and expand, exactly the exponential-expansion vector section 5 step 3 names.
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	if err := refuseAnchorsAndAliases(&root); err != nil {
		return nil, err
	}

	// Step 2: strict decode, unknown field refused.
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var cat Catalogue
	if err := dec.Decode(&cat); err != nil {
		if isUnknownFieldError(err) {
			return nil, fmt.Errorf("%w: %v", ErrUnknownField, err)
		}
		return nil, fmt.Errorf("%w: %v", ErrMalformed, err)
	}

	// Required fields, checked right after decode: KnownFields(true) only rejects a field the
	// struct does not recognise, never a field the file simply left out, so schema, family,
	// version, locale, name, and every category and test code/name/title, still need an explicit
	// presence check here or an omitted required field decodes silently as "".
	if err := validateRequiredFields(&cat); err != nil {
		return nil, err
	}

	// Step 3: structural limits.
	if err := validateStructuralLimits(&cat); err != nil {
		return nil, err
	}

	// Step 4: schema recognised.
	if cat.Schema != SupportedSchema {
		return nil, fmt.Errorf("%w: got %q, want %q", ErrUnsupportedSchema, cat.Schema, SupportedSchema)
	}

	// Step 5: uniqueness of category and test codes.
	if err := validateUniqueCodes(&cat); err != nil {
		return nil, err
	}

	// Step 6: attribution required when the licence demands it.
	if err := validateAttribution(&cat); err != nil {
		return nil, err
	}

	return &cat, nil
}

// refuseAnchorsAndAliases walks every node reachable from n and reports ErrAnchorOrAlias the
// moment it finds a node with a non-empty Anchor or of Kind AliasNode -- the two YAML constructs
// that let one document byte expand into an unbounded amount of decoded data.
func refuseAnchorsAndAliases(n *yaml.Node) error {
	if n == nil {
		return nil
	}
	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		return fmt.Errorf("%w: at line %d, column %d", ErrAnchorOrAlias, n.Line, n.Column)
	}
	for _, child := range n.Content {
		if err := refuseAnchorsAndAliases(child); err != nil {
			return err
		}
	}
	return nil
}

// isUnknownFieldError reports whether err is what yaml.v3's KnownFields(true) decoder returns for
// a field the target struct has no tag for. yaml.v3 does not export a sentinel for this, only a
// formatted "line N: field X not found in type Y" message, so this checks the one substring every
// version of that message carries; a false negative here only downgrades the wrapped sentinel from
// ErrUnknownField to the more general ErrMalformed, never accepts a file that should be refused.
func isUnknownFieldError(err error) bool {
	return err != nil && bytes.Contains([]byte(err.Error()), []byte("not found in type"))
}

// validateRequiredFields checks every field docs/framework-format.md section 2's table marks
// "sim" (required): the four identity fields, name, and every category and test case's own code,
// name or title. A catalogue with zero categories is not itself refused here -- an empty file is
// syntactically valid and structurally within every limit -- but every category present must be
// complete, and so must every test case inside it.
func validateRequiredFields(cat *Catalogue) error {
	// A slice, not a map: the order here is the order a caller sees fields reported in, and
	// ranging over a map would make that order vary run to run for no reason.
	required := []struct{ field, value string }{
		{"schema", cat.Schema}, {"family", cat.Family}, {"version", cat.Version},
		{"locale", cat.Locale}, {"name", cat.Name},
	}
	for _, r := range required {
		if r.value == "" {
			return fmt.Errorf("%w: %s", ErrMissingField, r.field)
		}
	}
	for _, category := range cat.Categories {
		if category.Code == "" {
			return fmt.Errorf("%w: a category is missing code", ErrMissingField)
		}
		if category.Name == "" {
			return fmt.Errorf("%w: category %q is missing name", ErrMissingField, category.Code)
		}
		for _, tc := range category.Tests {
			if tc.Code == "" {
				return fmt.Errorf("%w: a test case in category %q is missing code", ErrMissingField, category.Code)
			}
			if tc.Title == "" {
				return fmt.Errorf("%w: test %q is missing title", ErrMissingField, tc.Code)
			}
		}
	}
	return nil
}

// validateStructuralLimits enforces the three ceilings docs/framework-format.md section 5 step 3
// names by name: category count, total test case count, and bytes per text field. Every text field
// also goes through content.Validate, the same encoding-level check (valid UTF-8, no NUL byte)
// every other content field in this codebase is held to.
func validateStructuralLimits(cat *Catalogue) error {
	if len(cat.Categories) > MaxCategories {
		return fmt.Errorf("%w: %d categories, limit is %d", ErrStructuralLimit, len(cat.Categories), MaxCategories)
	}
	if err := content.Validate(cat.Description, MaxDescriptionBytes); err != nil {
		return fmt.Errorf("%w: catalogue description: %v", ErrStructuralLimit, err)
	}

	total := 0
	for _, category := range cat.Categories {
		if err := content.Validate(category.Name, MaxTitleBytes); err != nil {
			return fmt.Errorf("%w: category %q name: %v", ErrStructuralLimit, category.Code, err)
		}
		total += len(category.Tests)
		if total > MaxTestCasesTotal {
			return fmt.Errorf("%w: more than %d test cases in the catalogue", ErrStructuralLimit, MaxTestCasesTotal)
		}
		for _, tc := range category.Tests {
			if err := content.Validate(tc.Title, MaxTitleBytes); err != nil {
				return fmt.Errorf("%w: test %q title: %v", ErrStructuralLimit, tc.Code, err)
			}
			if err := content.Validate(tc.Description, MaxDescriptionBytes); err != nil {
				return fmt.Errorf("%w: test %q description: %v", ErrStructuralLimit, tc.Code, err)
			}
		}
	}
	return nil
}

// validateUniqueCodes checks docs/framework-format.md section 5 step 5: category codes unique
// within the catalogue, and test codes unique within the whole catalogue -- not merely within their
// own category, per section 3's own framing of code as the stable, cross-referenced contract.
func validateUniqueCodes(cat *Catalogue) error {
	seenCategories := make(map[string]bool, len(cat.Categories))
	seenTests := make(map[string]bool)
	for _, category := range cat.Categories {
		if seenCategories[category.Code] {
			return fmt.Errorf("%w: category code %q appears more than once", ErrDuplicateCode, category.Code)
		}
		seenCategories[category.Code] = true

		for _, tc := range category.Tests {
			if seenTests[tc.Code] {
				return fmt.Errorf("%w: test code %q appears more than once", ErrDuplicateCode, tc.Code)
			}
			seenTests[tc.Code] = true
		}
	}
	return nil
}

// validateAttribution checks docs/framework-format.md section 5 step 6: a catalogue naming a
// licence that requires attribution must carry one.
func validateAttribution(cat *Catalogue) error {
	if noAttributionRequired[cat.Source.License] {
		return nil
	}
	if cat.Source.Attribution == "" {
		return fmt.Errorf("%w: licence %q", ErrAttributionRequired, cat.Source.License)
	}
	return nil
}
