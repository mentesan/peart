// SPDX-License-Identifier: AGPL-3.0-only

package jsonbody

import (
	"strings"
	"testing"
)

// TestUnknownFieldReadsWhatTheStandardLibraryWrites pins the one thing this package cannot control:
// the text encoding/json produces for an undeclared field. There is no typed error for that case,
// so the field name is parsed out of a message, and a Go release that reworded it would leave
// UnknownField silently returning false and every surface falling back to its generic refusal.
//
// Falling back is the safe direction and is deliberate, which is exactly why it needs a test: a
// safe silent degradation is still a silent one, and this is what makes the upgrade loud.
func TestUnknownFieldReadsWhatTheStandardLibraryWrites(t *testing.T) {
	var target struct {
		Declared string `json:"declared"`
	}
	err := DecodeFrom(strings.NewReader(`{"declared":"ok","invented":1}`), &target)
	if err == nil {
		t.Fatal("decoding a body with an undeclared field returned no error: the decoder is not strict")
	}
	name, ok := UnknownField(err)
	if !ok {
		t.Fatalf("UnknownField did not recognise %q. If the standard library reworded this message,"+
			" update unknownFieldPrefix/Suffix; until then every surface answers its generic refusal"+
			" and no field name reaches the caller", err)
	}
	if name != "invented" {
		t.Errorf("UnknownField = %q, want %q", name, "invented")
	}
}

// TestUnknownFieldIgnoresEveryOtherError is the other half: a malformed body and a type mismatch
// must not be read as an undeclared field, because their messages name Go types and offsets that
// have no business in a response (contract 7 of the task).
func TestUnknownFieldIgnoresEveryOtherError(t *testing.T) {
	var target struct {
		Declared string `json:"declared"`
		Count    int    `json:"count"`
	}
	for _, tt := range []struct {
		name string
		body string
	}{
		{"malformed json", `{"declared":`},
		{"wrong type", `{"count":"not a number"}`},
		{"a value that contains the phrase", `{"declared":"json: unknown field \"faked\""}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var v = target
			err := DecodeFrom(strings.NewReader(tt.body), &v)
			if tt.name == "a value that contains the phrase" {
				if err != nil {
					t.Fatalf("this body is valid and must decode: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("want a decoding error")
			}
			if name, ok := UnknownField(err); ok {
				t.Errorf("UnknownField read %q out of %q, and this error is not an undeclared field",
					name, err)
			}
		})
	}
}
