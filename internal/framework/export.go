// SPDX-License-Identifier: AGPL-3.0-only

package framework

import "gopkg.in/yaml.v3"

// Export marshals cat back into a catalogue file. docs/framework-format.md section 5's own closing
// line is the requirement this exists to satisfy: "exportar um framework produz de volta um
// arquivo equivalente ao importado." Equivalent, not byte-identical -- field order and block-scalar
// style are the YAML encoder's own choice, not preserved from whatever the original file happened
// to use. What Export guarantees is that Import(Export(cat)) yields a Catalogue equal to cat field
// for field; TestImportExportRoundTripIsEquivalent proves exactly that property against the
// shipped seed catalogue and against fixtures covering every optional field.
func Export(cat *Catalogue) ([]byte, error) {
	return yaml.Marshal(cat)
}
