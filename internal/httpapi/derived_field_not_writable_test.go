// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// assertNoJSONTagNamed walks every request type a route decodes into and fails if any field, at any
// nesting depth, carries the protected JSON tag.
//
// This is the arm that proves the invariant, and it is deliberately not an assertion about the
// decoder. Since task THE-BODY-IS-REFUSED-WHEN-IT-CARRIES-WHAT-NOBODY-DECLARED a smuggled field is
// refused with 422, and a test that only asserted that refusal would be satisfied by the decoder
// rather than by the guarantee: it would stay green with the protected field declared on the struct
// and written straight to the database, as long as some other field in the body were unknown.
//
// The real invariant was never "the body carrying this field is refused". It is "no field of this
// route's request type decodes into this attribute", and the silent drop that used to prove it was
// a consequence of that, not the cause. Asserting the cause is what makes this survive a future
// decision to turn the strictness off.
//
// Deliberately not a gate guard: a guard would need a hand-maintained list of protected names
// beside the structs it is meant to watch, which is the shape of registry this work has removed
// three times. Two attributes, two tests, each asserting about its own.
func assertNoJSONTagNamed(t *testing.T, protected string, types map[string]reflect.Type) {
	t.Helper()
	for name, typ := range types {
		if path, found := jsonTagPath(typ, protected, nil); found {
			t.Errorf("%s declares the JSON field %q at %s, so a request body can now write it."+
				" This attribute is derived and is never written from a request (CLAUDE.md invariant 9"+
				" for verification_status, task 16.7 for remediation_due_on): remove the field, or if"+
				" this route really is meant to accept it, that is a contract decision and this test"+
				" is where it gets argued", name, protected, strings.Join(path, "."))
		}
	}
}

// jsonTagPath reports where, if anywhere, typ declares the tag, following structs, pointers and
// slices so that a field buried one level down is found too.
func jsonTagPath(typ reflect.Type, want string, trail []string) ([]string, bool) {
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return nil, false
	}
	for i := range typ.NumField() {
		f := typ.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		here := append(append([]string{}, trail...), f.Name)
		if name == want {
			return here, true
		}
		if path, found := jsonTagPath(f.Type, want, here); found {
			return path, true
		}
	}
	return nil, false
}

// assertSmuggledFieldIsRefused is the first arm: the route refuses the body and names the field.
// It says what the caller now experiences, and it is the weaker of the two halves on purpose, which
// is why it never appears without the structural one beside it.
func assertSmuggledFieldIsRefused(t *testing.T, rec *httptest.ResponseRecorder, route, field string) {
	t.Helper()
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("%s with %q smuggled into the body answered %d, want 422: body = %s",
			route, field, rec.Code, rec.Body.String())
		return
	}
	got := decodeBody[Problem](t, rec)
	if len(got.Errors) != 1 || got.Errors[0].Field != field {
		t.Errorf("%s refused the body with errors = %+v, want exactly one naming %q",
			route, got.Errors, field)
		return
	}
	t.Logf("%s -> %d, errors[0].field = %q", route, rec.Code, got.Errors[0].Field)
}
