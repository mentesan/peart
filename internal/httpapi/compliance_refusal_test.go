// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/compliance"
	"github.com/mentesan/peart/internal/domain"
)

// candidateControlID is deliberately looser than compliance.NISTControlIDPattern: it finds anything
// in the message shaped like an identifier at all, and the strict pattern is what judges them.
// Extracting with the strict pattern itself would make the assertion below vacuous, since every
// token it found would match by construction. "NIST-800-53", the framework name whose appearance in
// the field is what this message exists to answer, is exactly the kind of candidate this finds and
// the strict pattern refuses. Looser in the dimensions that actually go wrong: any number of
// leading letters instead of exactly two, letters as well as digits after the dash, lowercase, and
// further dashed groups -- while still requiring balanced parentheses, or it swallows the closing
// one of the sentence's own parenthetical and judges a token nobody wrote.
var candidateControlID = regexp.MustCompile(`[A-Za-z]{2,}-[0-9A-Za-z]+(\([0-9A-Za-z]+\))?(-[0-9A-Za-z]+)*`)

// TestMalformedControlRefusalTeachesAShapeTheRuleAccepts is what keeps the refusal from drifting
// away from the rule it speaks for. Every identifier-shaped token in the sentence has to be
// something NISTControlIDPattern actually takes, so an example that stops being valid, or a pattern
// that stops accepting an example, fails here and forces the two back together.
func TestMalformedControlRefusalTeachesAShapeTheRuleAccepts(t *testing.T) {
	message := malformedControlMessage()

	found := candidateControlID.FindAllString(message, -1)
	if len(found) == 0 {
		t.Fatalf("the refusal carries no example at all: %q."+
			" A refusal that names what is wrong and never what would be right makes the second"+
			" attempt guesswork, which is the defect this message had.", message)
	}
	for _, example := range found {
		if !compliance.NISTControlIDPattern.MatchString(example) {
			t.Errorf("the refusal shows %q, which NISTControlIDPattern (internal/compliance/nist.go)"+
				" does not accept. Teaching a shape the rule refuses is worse than teaching none."+
				"\nmessage: %s", example, message)
		}
	}

	// The shape in prose as well, because examples alone leave someone guessing how many digits are
	// allowed, and this is the half that survives a reader who does not pattern-match.
	for _, want := range []string{"two uppercase letters", "dash", "digits", "parentheses"} {
		if !strings.Contains(message, want) {
			t.Errorf("the refusal does not say %q, so it describes the shape only by example: %s", want, message)
		}
	}
}

// TestEmptyAndMalformedControlAreRefusedDifferently is contract 3 at the route: forgetting the
// field and pasting the framework name into it are different mistakes, and one sentence served
// neither. Driven through the handler rather than the validate method alone, so what is asserted is
// what a client actually reads.
func TestEmptyAndMalformedControlAreRefusedDifferently(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	controlMessage := func(control string) string {
		t.Helper()
		body := map[string]any{
			"framework": "NIST-800-53", "control": control, "op": "add",
			"relation": "mitigates", "confidence": "high",
		}
		rec := doRequest(t, mux, http.MethodPut, "/findings/"+created.ID+"/compliance-overrides", &admin, body)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("control %q: status = %d, want 422, body = %s", control, rec.Code, rec.Body.String())
		}
		problem := decodeBody[Problem](t, rec)
		for _, fe := range problem.Errors {
			if fe.Field == "control" {
				return fe.Message
			}
		}
		t.Fatalf("control %q: no field error on \"control\": %+v", control, problem.Errors)
		return ""
	}

	// The exact value from the report that prompted this: the framework name, which is the text most
	// to hand on that screen because the section heading carries it.
	empty, malformed := controlMessage(""), controlMessage("NIST-800-53")
	if empty == malformed {
		t.Errorf("both refusals read %q: someone who left the field blank and someone who wrote the"+
			" framework name into it need different sentences", empty)
	}
	if !strings.Contains(empty, "required") {
		t.Errorf("the empty-field refusal is %q, want it to say the field is required", empty)
	}
	if malformed != malformedControlMessage() {
		t.Errorf("the malformed refusal is %q, want %q", malformed, malformedControlMessage())
	}
}
