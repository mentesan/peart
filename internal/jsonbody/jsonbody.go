// SPDX-License-Identifier: AGPL-3.0-only

// Package jsonbody decodes a JSON request body against the contract its target type declares, and
// names the field when the body carries one the contract does not.
//
// It exists so that the two HTTP surfaces share one definition of what strict means and one reading
// of the standard library's own error, without sharing a Problem vocabulary: internal/portal never
// imports internal/httpapi, and each surface builds its own refusal from what UnknownField returns.
package jsonbody

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// Decode reads r's body into v and refuses a body carrying a field v does not declare.
//
// Refusing is the point (ADR 0023). A field nobody declared used to be dropped in silence, so a
// client that wrote "severty" got a 200 and believed it had changed something; on a PATCH, where an
// absent field means "leave this alone", the typo was indistinguishable from an intention.
//
// The one place this does not reach is a type with its own UnmarshalJSON: the decoder hands that
// method the bytes and the method decides everything, strictness included. engagementPatch is the
// only such type today and turns the strictness back on itself, with the struct tags as the set of
// known keys. A new UnmarshalJSON would be born permissive again, which is a candidate for a guard
// of its own and is written here for whoever adds the second one.
func Decode(r *http.Request, v any) error {
	return DecodeFrom(r.Body, v)
}

// DecodeFrom is Decode against any reader, for a caller that already holds the bytes.
func DecodeFrom(body io.Reader, v any) error {
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// unknownFieldPrefix and unknownFieldSuffix bracket the standard library's own message for this
// case, `json: unknown field "x"`, which carries no type a caller could match on.
const (
	unknownFieldPrefix = `json: unknown field "`
	unknownFieldSuffix = `"`
)

// UnknownField returns the field name when err is the decoder refusing an undeclared field.
//
// Matched by exact prefix and suffix over the whole message, never by searching inside it: a loose
// search would also fire on a field value that happened to contain the phrase, and would keep
// firing with the wrong name after any change upstream. Anchored this way, a changed message stops
// matching and the caller falls back to its generic refusal, which is the safe direction; the test
// beside this file is what makes that fallback loud on a Go upgrade instead of silent.
func UnknownField(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	rest, ok := strings.CutPrefix(err.Error(), unknownFieldPrefix)
	if !ok {
		return "", false
	}
	name, ok := strings.CutSuffix(rest, unknownFieldSuffix)
	if !ok || name == "" {
		return "", false
	}
	return name, true
}
