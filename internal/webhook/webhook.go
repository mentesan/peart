// SPDX-License-Identifier: AGPL-3.0-only

// Package webhook implements the outbound notification webhook (task NOTIFICATIONS-3): a single,
// operator-configured HTTP endpoint PEART pushes an HMAC-signed, identifier-only event to after a
// finding is published at a severity configured to notify, or a report is released to the client
// portal. The operator routes this one signal to wherever it actually needs to reach a client --
// Slack, a mailer, a bridge -- PEART itself never sends email.
//
// Best-effort by design, and deliberately so: internal/store's own notification table (task
// NOTIFICATIONS-1) is written inside the same transaction as the event it announces and is the
// durable record; the client portal reads that table directly (task NOTIFICATIONS-2), never this
// webhook. A delivery that fails, times out, or was never configured in the first place loses
// nothing a client would otherwise see -- see Dispatcher's own doc comment for what that guarantees
// every caller.
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// SignatureHeader carries the hex-encoded HMAC-SHA256 of the raw JSON body, computed under the
// configured secret, on every request an HTTPDispatcher sends -- how a receiver confirms a request
// actually came from this installation and was not altered in transit, the same purpose
// internal/report.Client's own bearer token (X-Peart-Token, render.go) serves for the render
// sidecar, adapted to a signature here because a webhook receiver, unlike the sidecar, is not code
// this installation controls.
const SignatureHeader = "X-Peart-Signature"

// The two notification event types, mirroring migrations/0028_notification.sql's own CHECK on
// notification.type and internal/store's NotificationTypeFindingPublished/NotificationTypeReportReady
// exactly. Not imported from internal/store: this package has no dependency on it at all, by
// design -- see Event's own doc comment.
const (
	TypeFindingPublished = "finding_published"
	TypeReportReady      = "report_ready"
)

// TypeClientFixDeclared announces that a client stated what they did about a finding (ADR 0021's
// own portal write). Named in the same shape as the two above -- lowercase, underscore, no dot --
// because a third form of type name in a wire contract is a trap for whoever writes the receiver,
// and there is no precedent for a dot here.
//
// Unlike the two above it has no row in notification: that table is what the client's own portal
// reads, and a client does not need to be notified of what a client just did. This event exists for
// the pentester, through whatever the operator has routed the webhook to.
//
// Nothing dispatches it, and that is a refusal rather than an unfinished job -- do not read this as a
// gap to close. The declaration is written by internal/portal (ADR 0021), so the only process that
// knows it happened is the internet-facing one, and announcing it would mean that process holding the
// webhook signing secret. The handbook names webhook.secret as a field the exposed surface must not be
// able to read, PEART_WEBHOOK_SECRET is documented as belonging to the internal surface alone, and
// cmd/peart's own comment on reading it says the portal never sees it. A portal that dispatched would
// sign with the placeholder and have every event rejected, or refuse to boot.
//
// So the type and State exist, carrying the payload shape the decision will need whichever way it
// goes, and the dispatch waits on a decision that is the architect's: move the secret, give the portal
// a secret of its own, or drain an outbound queue from the internal surface.
const TypeClientFixDeclared = "client_fix_declared"

// Event is the identifier-only payload a Dispatcher sends -- json field names are the wire
// contract. It carries nothing docs/security.md section 9's own "a trilha registra identificadores
// e nunca valores de conteúdo" would call content: no title, no description, no evidence. That is
// the same boundary internal/store's own notification table already keeps by construction
// (migrations/0028_notification.sql), reflected here rather than reinvented -- this package takes
// no dependency on internal/store; a caller resolves every field from whatever it already has in
// hand and builds one of these directly.
//
// Severity is set only for TypeFindingPublished; ReportID only for TypeReportReady; State only for
// TypeClientFixDeclared; DisplayID for the two that are about one finding -- never a field
// belonging to another type on the same Event, mirroring notification.subject_id/severity's own
// type-conditional shape. json:",omitempty" on all four keeps an event's own JSON free of a null
// field the type in hand would never have populated in the first place.
//
// What State deliberately does not come with: the note the client wrote, and the label of whoever
// wrote it. The note is content, which the paragraph above already rules out. The label is a
// client employee's name -- personal data about somebody who never agreed to be announced to
// whatever endpoint an operator configured -- and this payload has never carried a person before;
// it carries codes and classifications. Whoever needs to know who declared opens PEART, where the
// audit trail records actor and label.
type Event struct {
	Type           string  `json:"type"`
	EngagementCode string  `json:"engagement_code"`
	DisplayID      *string `json:"display_id,omitempty"`
	Severity       *string `json:"severity,omitempty"`
	ReportID       *string `json:"report_id,omitempty"`
	State          *string `json:"state,omitempty"`
	OccurredAt     string  `json:"occurred_at"`
	URL            string  `json:"url"`
}

// Dispatcher pushes one Event to wherever an installation has chosen to relay it. Best-effort by
// contract: Dispatch's own returned error is for a caller's own logging and audit policy, never a
// reason to undo or block the publish or report-release it announces. internal/httpapi's own
// handlers call this from a background goroutine, on a context already detached from the request
// that triggered it (context.WithoutCancel) and already past the point the caller's own response
// was decided -- exactly so a slow or failing endpoint here can never add latency to, or fail, the
// request that produced the event.
type Dispatcher interface {
	Dispatch(ctx context.Context, event Event) error
}

// Noop is a Dispatcher that does nothing and never fails: the shape an unconfigured webhook takes
// (WebhookConfig's own doc comment, internal/config) -- degrading exactly the way
// internal/report's own render sidecar degrades when unconfigured, a feature quietly off rather
// than a boot error.
type Noop struct{}

// Dispatch does nothing and always succeeds.
func (Noop) Dispatch(context.Context, Event) error { return nil }

// HTTPDispatcher is the real Dispatcher: POSTs an Event as JSON to a single configured URL, signed
// with HMAC-SHA256 over the raw request body under secret, in SignatureHeader. Modeled on
// internal/report.Client (render.go's own doc comment): a plain http.Client, a per-call timeout
// applied fresh through context.WithTimeout on every Dispatch, never whatever remained on the
// caller's own context -- "timeout aplicado do lado do cliente," the same phrase that client's own
// callSidecar documents.
type HTTPDispatcher struct {
	url        string
	secret     string
	timeout    time.Duration
	httpClient *http.Client
}

// NewHTTPDispatcher returns an HTTPDispatcher posting to url, signing with secret, bounding every
// Dispatch call to timeout. All three are required: an HTTPDispatcher with no secret could not sign
// a request meaningfully, so this constructor refuses to build one rather than silently sending
// unsigned requests. A caller with no configured URL never calls this at all -- it builds a Noop
// instead (WebhookConfig's own doc comment, internal/config); this constructor's own refusal is a
// second, independent guard against an HTTPDispatcher ever existing half-configured.
func NewHTTPDispatcher(url, secret string, timeout time.Duration) (*HTTPDispatcher, error) {
	if url == "" {
		return nil, fmt.Errorf("webhook: url is required")
	}
	if secret == "" {
		return nil, fmt.Errorf("webhook: secret is required")
	}
	if timeout <= 0 {
		return nil, fmt.Errorf("webhook: timeout must be positive")
	}
	return &HTTPDispatcher{url: url, secret: secret, timeout: timeout, httpClient: &http.Client{}}, nil
}

// Dispatch encodes event, signs it, and POSTs it to d's own configured URL, bounded by d's own
// timeout applied fresh to ctx (the caller's own context.WithoutCancel'd, detached one -- see
// Dispatcher's own doc comment). Any non-2xx response, any transport failure and a timeout are all
// returned as an error for the caller to log and audit; none of them retry -- task NOTIFICATIONS-3's
// own "fila de retry/reentrega" is explicitly out of the 1.0 this dispatches for.
func (d *HTTPDispatcher) Dispatch(ctx context.Context, event Event) error {
	body, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("webhook: encode event: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("webhook: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(SignatureHeader, Sign(d.secret, body))

	resp, err := d.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("webhook: request timed out: %w", ctx.Err())
		}
		return fmt.Errorf("webhook: request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook: endpoint returned status %d", resp.StatusCode)
	}
	return nil
}

// Sign returns the hex-encoded HMAC-SHA256 of body under secret -- the exact computation
// HTTPDispatcher.Dispatch puts in SignatureHeader, exported so a test (or code outside this
// codebase implementing a real receiver) can compute the same value independently to verify one.
func Sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}
