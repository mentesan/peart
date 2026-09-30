// SPDX-License-Identifier: AGPL-3.0-only

package webhook

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"
	"time"
)

func strPtr(s string) *string { return &s }

// allowedEventFields is the closed list task NOTIFICATIONS-3 asks for, in the same spirit as
// api/portal-field-allowlist.txt's own fail-closed guard (task PORTAL-ALLOWLIST): a field this
// list does not name fails the test below, whatever it is named -- the default for a name nobody
// reviewed is "not allowed," not the other way around.
var allowedEventFields = map[string]bool{
	"type": true, "engagement_code": true, "display_id": true, "severity": true,
	"report_id": true, "state": true, "occurred_at": true, "url": true,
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

// TestEventJSONHasOnlyAllowedFields is task NOTIFICATIONS-3's own required proof: "afirmar contra a
// lista fechada de chaves permitidas, no espírito do portal-fieldcheck; um campo de conteúdo no
// payload reprova." Every key either Event shape actually marshals must already be in
// allowedEventFields -- a future field added to Event (a title, a description) without updating
// this list fails here, not in production.
func TestEventJSONHasOnlyAllowedFields(t *testing.T) {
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
