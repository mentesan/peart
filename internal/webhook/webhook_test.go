// SPDX-License-Identifier: AGPL-3.0-only

package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

func strPtr(s string) *string { return &s }

// allowlistPath is the reviewed list of field names the payload may carry. A file rather than a map
// in this package, for the reason the file's own header gives at length: widening the outbound
// payload should be a diff somebody reads, the same way api/portal-write-allowlist.txt makes
// widening the portal's write surface one.
const allowlistPath = "event_field_allowlist.txt"

// allowedEventFields reads allowlistPath, one field name per line, blank lines and # comments
// ignored.
//
// Missing, unreadable and empty each fail with their own message, because the repairs differ:
// restoring a deleted control file and restoring an emptied one are not the same act. A file with
// content whose every line is a comment fails too -- it is readable, it is not empty, and it still
// says nothing.
func allowedEventFields(t *testing.T) map[string]bool {
	t.Helper()
	info, err := os.Stat(allowlistPath)
	switch {
	case errors.Is(err, os.ErrNotExist):
		t.Fatalf("%s is missing: it is the reviewed list of fields the outbound payload may carry,"+
			" and without it there is nothing to check the struct against. Restore it rather than"+
			" removing this check", allowlistPath)
	case err != nil:
		t.Fatalf("%s cannot be read: %v", allowlistPath, err)
	case info.Size() == 0:
		t.Fatalf("%s is empty: not \"no field is allowed\", which would fail every field at once,"+
			" but a file with nothing in it for this check to read. If you emptied it by accident,"+
			" restore it", allowlistPath)
	}

	raw, err := os.ReadFile(allowlistPath)
	if err != nil {
		t.Fatalf("read %s: %v", allowlistPath, err)
	}
	allowed := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		allowed[line] = true
	}
	if len(allowed) == 0 {
		t.Fatalf("%s names no field: it has content but every line is a comment or blank, so nothing"+
			" was read and the struct would be compared against an empty set", allowlistPath)
	}
	return allowed
}

// eventJSONFields reads the field names off the Event type itself, by reflection.
//
// This is the whole point of the check that follows, and the reason the old one could not work: a
// hand-written instance proves how a value serializes, never which fields exist. A field added to
// the struct is absent from every instance the test wrote until somebody populates it, so it could
// enter the type, enter the production payload, and leave the test green. The type is the thing to
// ask.
//
// A field tagged json:"-" is skipped: it never reaches the wire, so it is not part of what this
// list governs. An untagged field falls back to its Go name, which is what encoding/json would
// marshal it as, so forgetting the tag cannot be a way past the list either.
func eventJSONFields(t *testing.T) []string {
	t.Helper()
	typ := reflect.TypeOf(Event{})
	var names []string
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		if field.PkgPath != "" {
			// Unexported: encoding/json never emits it.
			continue
		}
		name := field.Name
		if tag, ok := field.Tag.Lookup("json"); ok {
			head := strings.Split(tag, ",")[0]
			if head == "-" {
				continue
			}
			if head != "" {
				name = head
			}
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		t.Fatal("Event marshals no field at all, so this check would pass over any payload")
	}
	sort.Strings(names)
	return names
}

// TestEventFieldsAreAllOnTheAllowlist is the fail-closed half, and it reads the struct rather than
// samples of it.
//
// What it proves: every field webhook.Event puts on the wire is named in a file somebody reviewed.
// Adding "Note string" to the struct fails here, naming the field, until a person edits the
// allowlist -- and editing the allowlist is the moment somebody asks whether the outbound payload
// should be carrying that. docs/security.md section 9 is the rule behind it: identifiers and
// classification, never content.
//
// What it does not prove, and what TestEventJSONHasOnlyAllowedFields and
// TestEventJSONOmitsTheOtherTypesFields do instead: that a given event's JSON carries only the
// fields belonging to its own type. The two halves are different questions -- which fields can ever
// exist, and which appear on which type -- and neither covers the other.
func TestEventFieldsAreAllOnTheAllowlist(t *testing.T) {
	allowed := allowedEventFields(t)
	for _, name := range eventJSONFields(t) {
		if !allowed[name] {
			t.Errorf("Event carries the field %q and %s does not name it. If it is an identifier or a"+
				" classification, add it there in this same change, after reading what that file says"+
				" the payload is allowed to be; if it is content, it does not belong on the wire at all",
				name, allowlistPath)
		}
	}
}

// TestTheAllowlistNamesNoFieldThatIsGone is the other direction, and it is here so the list cannot
// rot into a permission nobody meant to grant: a name left behind after its field is removed would
// silently pre-approve that name coming back as something else.
func TestTheAllowlistNamesNoFieldThatIsGone(t *testing.T) {
	onTheWire := map[string]bool{}
	for _, name := range eventJSONFields(t) {
		onTheWire[name] = true
	}
	for name := range allowedEventFields(t) {
		if !onTheWire[name] {
			t.Errorf("%s names %q and Event has no such field. Remove the line in the same change"+
				" that removed the field: a leftover name is a review nobody will be asked to do again",
				allowlistPath, name)
		}
	}
}

func keysOf(t *testing.T, raw []byte) []string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal event JSON: %v", err)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// TestEventJSONHasOnlyAllowedFields checks the serialization of each event shape against the
// allowlist: every key these instances actually marshal is named in the reviewed file.
//
// What it does NOT do, and used to claim it did: catch a field added to Event. Its comment promised
// that "a future field added to Event (a title, a description) without updating this list fails
// here, not in production", and it did not. The cases below are instances written by hand, and a new
// field with omitempty is absent from all of them until somebody populates it -- so the field could
// enter the type, enter the payload, and leave this green. Proved by planting "Note string": this
// test passed. TestEventFieldsAreAllOnTheAllowlist is what asks the type, and the promise moved
// there with the capability.
//
// This half stays because it covers something that one does not: that each shape serializes the way
// the wire contract says, through encoding/json rather than through a tag read by reflection.
func TestEventJSONHasOnlyAllowedFields(t *testing.T) {
	allowedEventFields := allowedEventFields(t)
	tests := []struct {
		name  string
		event Event
	}{
		{
			name: "finding_published",
			event: Event{
				Type: TypeFindingPublished, EngagementCode: "ACME-01",
				DisplayID: strPtr("F-001"), Severity: strPtr("high"),
				OccurredAt: "2026-01-01T00:00:00Z", URL: "https://portal.example.com/finding.html?id=f1",
			},
		},
		{
			name: "report_ready",
			event: Event{
				Type: TypeReportReady, EngagementCode: "ACME-01",
				ReportID:   strPtr("r1"),
				OccurredAt: "2026-01-01T00:00:00Z", URL: "https://portal.example.com/engagement.html?id=e1",
			},
		},
		{
			name: "client_fix_declared",
			event: Event{
				Type: TypeClientFixDeclared, EngagementCode: "ACME-01",
				DisplayID: strPtr("F-001"), State: strPtr("fixed"),
				OccurredAt: "2026-01-01T00:00:00Z", URL: "https://portal.example.com/finding.html?id=f1",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := json.Marshal(tt.event)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			for _, key := range keysOf(t, raw) {
				if !allowedEventFields[key] {
					t.Errorf("event JSON has field %q, not in the allowed set %v -- content boundary violated:\n%s",
						key, allowedEventFields, raw)
				}
			}
		})
	}
}

// TestEventJSONOmitsTheOtherTypesFields confirms the omitempty tags actually do their job: a
// finding_published event carries no report_id, and a report_ready event carries no display_id or
// severity -- not present as null, absent entirely, matching notification.subject_id/severity's own
// type-conditional shape (migrations/0028_notification.sql).
func TestEventJSONOmitsTheOtherTypesFields(t *testing.T) {
	finding := Event{
		Type: TypeFindingPublished, EngagementCode: "ACME-01",
		DisplayID: strPtr("F-001"), Severity: strPtr("high"),
		OccurredAt: "2026-01-01T00:00:00Z", URL: "https://portal.example.com/finding.html?id=f1",
	}
	raw, err := json.Marshal(finding)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	keys := keysOf(t, raw)
	for _, forbidden := range []string{"report_id"} {
		for _, k := range keys {
			if k == forbidden {
				t.Errorf("finding_published event carries %q, want it absent:\n%s", forbidden, raw)
			}
		}
	}

	report := Event{
		Type: TypeReportReady, EngagementCode: "ACME-01",
		ReportID:   strPtr("r1"),
		OccurredAt: "2026-01-01T00:00:00Z", URL: "https://portal.example.com/engagement.html?id=e1",
	}
	raw, err = json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	keys = keysOf(t, raw)
	for _, forbidden := range []string{"display_id", "severity"} {
		for _, k := range keys {
			if k == forbidden {
				t.Errorf("report_ready event carries %q, want it absent:\n%s", forbidden, raw)
			}
		}
	}

	declared := Event{
		Type: TypeClientFixDeclared, EngagementCode: "ACME-01",
		DisplayID: strPtr("F-001"), State: strPtr("fixed"),
		OccurredAt: "2026-01-01T00:00:00Z", URL: "https://portal.example.com/finding.html?id=f1",
	}
	raw, err = json.Marshal(declared)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	keys = keysOf(t, raw)
	for _, forbidden := range []string{"severity", "report_id"} {
		for _, k := range keys {
			if k == forbidden {
				t.Errorf("client_fix_declared event carries %q, want it absent:\n%s", forbidden, raw)
			}
		}
	}
}

// TestTheOlderTypesGainedNoField is the other direction of the same worry: adding a third type must
// not change what the two that shipped already put on the wire. A receiver written against them
// reads the same keys today as it did before this field existed.
func TestTheOlderTypesGainedNoField(t *testing.T) {
	cases := []struct {
		name  string
		event Event
		want  string
	}{
		{
			name: "finding_published",
			event: Event{
				Type: TypeFindingPublished, EngagementCode: "ACME-01",
				DisplayID: strPtr("F-001"), Severity: strPtr("high"),
				OccurredAt: "2026-01-01T00:00:00Z", URL: "https://portal.example.com/finding.html?id=f1",
			},
			want: `{"type":"finding_published","engagement_code":"ACME-01","display_id":"F-001",` +
				`"severity":"high","occurred_at":"2026-01-01T00:00:00Z",` +
				`"url":"https://portal.example.com/finding.html?id=f1"}`,
		},
		{
			name: "report_ready",
			event: Event{
				Type: TypeReportReady, EngagementCode: "ACME-01",
				ReportID:   strPtr("r1"),
				OccurredAt: "2026-01-01T00:00:00Z", URL: "https://portal.example.com/engagement.html?id=e1",
			},
			want: `{"type":"report_ready","engagement_code":"ACME-01","report_id":"r1",` +
				`"occurred_at":"2026-01-01T00:00:00Z",` +
				`"url":"https://portal.example.com/engagement.html?id=e1"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.event)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if string(raw) != tc.want {
				t.Errorf("the wire form changed.\n got: %s\nwant: %s", raw, tc.want)
			}
		})
	}
}

func TestSignIsDeterministicAndKeyed(t *testing.T) {
	body := []byte(`{"type":"finding_published"}`)

	a := Sign("secret-a", body)
	b := Sign("secret-a", body)
	if a != b {
		t.Errorf("Sign is not deterministic: %q != %q for the same secret and body", a, b)
	}

	c := Sign("secret-b", body)
	if a == c {
		t.Error("Sign produced the same signature for two different secrets over the same body")
	}

	d := Sign("secret-a", []byte(`{"type":"report_ready"}`))
	if a == d {
		t.Error("Sign produced the same signature for two different bodies under the same secret")
	}
}

func TestNoopNeverFails(t *testing.T) {
	if err := (Noop{}).Dispatch(context.Background(), Event{Type: TypeReportReady}); err != nil {
		t.Errorf("Noop.Dispatch = %v, want nil", err)
	}
}

func TestNewHTTPDispatcherRequiresURLSecretAndTimeout(t *testing.T) {
	tests := []struct {
		name        string
		url, secret string
		timeout     time.Duration
	}{
		{"no url", "", "secret", time.Second},
		{"no secret", "https://example.com/hook", "", time.Second},
		{"zero timeout", "https://example.com/hook", "secret", 0},
		{"negative timeout", "https://example.com/hook", "secret", -time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewHTTPDispatcher(tt.url, tt.secret, tt.timeout); err == nil {
				t.Errorf("NewHTTPDispatcher(%q, %q, %v) = nil error, want a validation failure", tt.url, tt.secret, tt.timeout)
			}
		})
	}
}

// TestHTTPDispatcherSignsRequestCorrectly is the ticket's own required proof: "assinatura HMAC
// correta e verificável com o segredo." A fake receiver reads the raw body and the signature
// header, recomputes Sign independently, and confirms the two match -- the same check a real
// receiver implementing verification would run.
func TestHTTPDispatcherSignsRequestCorrectly(t *testing.T) {
	const secret = "s3cr3t-webhook-key"
	var gotBody []byte
	var gotSignature, gotContentType string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var err error
		gotBody, err = io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read request body: %v", err)
		}
		gotSignature = r.Header.Get(SignatureHeader)
		gotContentType = r.Header.Get("Content-Type")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	d, err := NewHTTPDispatcher(srv.URL, secret, 2*time.Second)
	if err != nil {
		t.Fatalf("NewHTTPDispatcher: %v", err)
	}

	event := Event{
		Type: TypeFindingPublished, EngagementCode: "ACME-01",
		DisplayID: strPtr("F-001"), Severity: strPtr("critical"),
		OccurredAt: "2026-01-01T00:00:00Z", URL: "https://portal.example.com/finding.html?id=f1",
	}
	if err := d.Dispatch(context.Background(), event); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}

	if gotContentType != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", gotContentType)
	}
	want := Sign(secret, gotBody)
	if gotSignature != want {
		t.Errorf("%s = %q, want %q (HMAC-SHA256 of the exact body received, under the configured secret)",
			SignatureHeader, gotSignature, want)
	}
	if gotSignature == "" {
		t.Fatal("signature header was empty")
	}

	// A receiver checking against a different secret must not agree -- the whole point of signing.
	if Sign("wrong-secret", gotBody) == gotSignature {
		t.Error("a signature computed under the wrong secret matched -- signature does not actually depend on the secret")
	}
}

func TestHTTPDispatcherReturnsErrorOnNon2xxStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	d, err := NewHTTPDispatcher(srv.URL, "secret", 2*time.Second)
	if err != nil {
		t.Fatalf("NewHTTPDispatcher: %v", err)
	}
	if err := d.Dispatch(context.Background(), Event{Type: TypeReportReady}); err == nil {
		t.Fatal("Dispatch against a 500 endpoint = nil error, want one")
	}
}

// TestHTTPDispatcherReturnsErrorOnTimeout is the ticket's own required proof of the failure half:
// an endpoint that never answers within the configured timeout returns an error, and does so
// within roughly that timeout, not hanging indefinitely.
func TestHTTPDispatcherReturnsErrorOnTimeout(t *testing.T) {
	block := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-block
	}))
	// Cleanup runs LIFO: closing block (unblocking the handler) has to happen before srv.Close(),
	// which otherwise waits forever for that same still-in-flight handler to return -- registered
	// in call order here, srv.Close (first) then close(block) (second, so it runs first).
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(block) })

	d, err := NewHTTPDispatcher(srv.URL, "secret", 200*time.Millisecond)
	if err != nil {
		t.Fatalf("NewHTTPDispatcher: %v", err)
	}

	start := time.Now()
	err = d.Dispatch(context.Background(), Event{Type: TypeReportReady})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("Dispatch against a stalled endpoint = nil error, want a timeout error")
	}
	if elapsed > 2*time.Second {
		t.Errorf("Dispatch took %v to fail, want it bounded by the configured 200ms timeout", elapsed)
	}
}
