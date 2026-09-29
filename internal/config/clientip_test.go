// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

const forwardedHeader = "CF-Connecting-IP"

// requestFrom builds a request whose TCP peer is peer and which carries header: value when value is
// not empty. The peer is what net/http would have observed; the header is what a proxy, or a client
// pretending to be one, would have sent.
func requestFrom(peer, header, value string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = peer + ":41234"
	if value != "" {
		r.Header.Set(header, value)
	}
	return r
}

// TestResolveIgnoresTheHeaderWithNothingConfigured is the compatibility contract, and it is the
// reason the zero value had to be the old behaviour rather than a special case: an installation that
// never configures any of this must see no change at all, including when a client sends the header
// hoping somebody reads it.
func TestResolveIgnoresTheHeaderWithNothingConfigured(t *testing.T) {
	r := NewClientIPResolver(SurfaceConfig{}, nil)
	req := requestFrom("127.0.0.1", forwardedHeader, "203.0.113.7")

	if got := r.Resolve(req); got != "127.0.0.1" {
		t.Errorf("Resolve = %q, want the TCP peer %q: with no trusted_proxies configured no header is"+
			" read at all, which is what an untouched installation must keep getting", got, "127.0.0.1")
	}
}

// TestResolveReadsTheHeaderFromATrustedPeer is the case the task exists for: behind a declared
// terminator, the address everything records is the client's and not the connector's.
func TestResolveReadsTheHeaderFromATrustedPeer(t *testing.T) {
	r := NewClientIPResolver(SurfaceConfig{
		TrustedProxies: []string{"127.0.0.1"}, TrustedProxyHeader: forwardedHeader,
	}, nil)
	req := requestFrom("127.0.0.1", forwardedHeader, "203.0.113.7")

	if got := r.Resolve(req); got != "203.0.113.7" {
		t.Errorf("Resolve = %q, want the forwarded client %q", got, "203.0.113.7")
	}
}

// TestResolveIgnoresTheHeaderFromAnUntrustedPeer is the security criterion, and the one line that
// separates this from handing every client the ability to name its own address.
//
// The request is byte for byte the one above, header included. Only the peer differs. A resolver
// that read the header on any other basis -- it looks plausible, it is the only source available,
// the peer is a loopback address -- would pass the test above and fail here, which is why both
// exist and why this one is the mutation target.
func TestResolveIgnoresTheHeaderFromAnUntrustedPeer(t *testing.T) {
	r := NewClientIPResolver(SurfaceConfig{
		TrustedProxies: []string{"127.0.0.1"}, TrustedProxyHeader: forwardedHeader,
	}, nil)
	req := requestFrom("198.51.100.4", forwardedHeader, "203.0.113.7")

	if got := r.Resolve(req); got != "198.51.100.4" {
		t.Errorf("Resolve = %q, want the peer %q: a peer outside trusted_proxies has its header ignored,"+
			" and reading it would let any client claim any address it likes -- which is the whole"+
			" defect this resolver exists to prevent", got, "198.51.100.4")
	}
}

// TestResolveAcceptsACIDRRange covers the shape most real lists take: a connector whose address
// moves within a subnet is declared as the subnet, not re-declared on every restart.
func TestResolveAcceptsACIDRRange(t *testing.T) {
	r := NewClientIPResolver(SurfaceConfig{
		TrustedProxies: []string{"10.0.0.0/8"}, TrustedProxyHeader: forwardedHeader,
	}, nil)

	for _, tc := range []struct{ peer, want string }{
		{"10.4.5.6", "203.0.113.7"}, // inside the range: the header is read
		{"11.4.5.6", "11.4.5.6"},    // one bit outside: it is not
	} {
		if got := r.Resolve(requestFrom(tc.peer, forwardedHeader, "203.0.113.7")); got != tc.want {
			t.Errorf("peer %s: Resolve = %q, want %q", tc.peer, got, tc.want)
		}
	}
}

// TestResolveFallsBackAndSaysSo is contract 6. A trusted peer sending nothing is a misconfigured
// proxy, and the conservative answer is the peer's own address rather than a refusal: refusing would
// turn that into an outage and buy nothing. What the fallback must not be is silent, because a
// silent fallback is indistinguishable from the feature working.
func TestResolveFallsBackAndSaysSo(t *testing.T) {
	var gotPeer, gotHeader string
	calls := 0
	r := NewClientIPResolver(SurfaceConfig{
		TrustedProxies: []string{"127.0.0.1"}, TrustedProxyHeader: forwardedHeader,
	}, func(peer, header string) {
		calls++
		gotPeer, gotHeader = peer, header
	})

	tests := []struct {
		name, value string
	}{
		{"header absent", ""},
		{"header present but not an address", "not-an-ip"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls, gotPeer, gotHeader = 0, "", ""
			req := requestFrom("127.0.0.1", forwardedHeader, tt.value)

			if got := r.Resolve(req); got != "127.0.0.1" {
				t.Errorf("Resolve = %q, want the peer %q", got, "127.0.0.1")
			}
			if calls != 1 {
				t.Fatalf("the fallback was reported %d time(s), want exactly 1: an unreported fallback is"+
					" indistinguishable from the header being read", calls)
			}
			if gotPeer != "127.0.0.1" || gotHeader != forwardedHeader {
				t.Errorf("reported peer/header = %q/%q, want %q/%q",
					gotPeer, gotHeader, "127.0.0.1", forwardedHeader)
			}
		})
	}
}

// TestResolveDoesNotReportAFallbackItDidNotTake guards the other side of the report: a resolver that
// called onFallback unconditionally would satisfy the test above and make the log useless.
func TestResolveDoesNotReportAFallbackItDidNotTake(t *testing.T) {
	calls := 0
	r := NewClientIPResolver(SurfaceConfig{
		TrustedProxies: []string{"127.0.0.1"}, TrustedProxyHeader: forwardedHeader,
	}, func(string, string) { calls++ })

	r.Resolve(requestFrom("127.0.0.1", forwardedHeader, "203.0.113.7"))
	r.Resolve(requestFrom("198.51.100.4", forwardedHeader, "203.0.113.7"))

	if calls != 0 {
		t.Errorf("the fallback was reported %d time(s) on requests that took no fallback", calls)
	}
}

// TestResolveReadsTheLeftmostForwardedAddress covers the appending convention: a header that has
// been through more than one hop lists the original client first.
func TestResolveReadsTheLeftmostForwardedAddress(t *testing.T) {
	r := NewClientIPResolver(SurfaceConfig{
		TrustedProxies: []string{"127.0.0.1"}, TrustedProxyHeader: "X-Forwarded-For",
	}, nil)
	req := requestFrom("127.0.0.1", "X-Forwarded-For", "203.0.113.7, 70.41.3.18, 150.172.238.178")

	if got := r.Resolve(req); got != "203.0.113.7" {
		t.Errorf("Resolve = %q, want the leftmost address %q", got, "203.0.113.7")
	}
}

// TestValidateTrustedProxiesRefusesIncoherentConfiguration is criterion 5. Each of the three is
// refused with its own sentence, because "invalid config" sends an operator to read the whole file.
func TestValidateTrustedProxiesRefusesIncoherentConfiguration(t *testing.T) {
	tests := []struct {
		name    string
		surface SurfaceConfig
		want    string
	}{
		{
			name:    "list without a header name",
			surface: SurfaceConfig{TrustedProxies: []string{"127.0.0.1"}},
			want:    "trusted_proxy_header is empty",
		},
		{
			name:    "header name without a list",
			surface: SurfaceConfig{TrustedProxyHeader: forwardedHeader},
			want:    "trusted_proxies is empty",
		},
		{
			name: "entry that is neither an address nor a range",
			surface: SurfaceConfig{
				TrustedProxies: []string{"127.0.0.1", "not-an-address"}, TrustedProxyHeader: forwardedHeader,
			},
			want: "not a valid IP address or CIDR range",
		},
		{
			name: "range that does not parse",
			surface: SurfaceConfig{
				TrustedProxies: []string{"10.0.0.0/99"}, TrustedProxyHeader: forwardedHeader,
			},
			want: "not a valid CIDR range",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateTrustedProxies("portal", tt.surface)
			if err == nil {
				t.Fatalf("validateTrustedProxies accepted %+v", tt.surface)
			}
			if !contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to explain %q", err, tt.want)
			}
			if !contains(err.Error(), "portal") {
				t.Errorf("error = %q, want it to name the surface it is about", err)
			}
		})
	}
}

// TestValidateTrustedProxiesAcceptsBothHalvesOrNeither is the other side: the two states an operator
// is allowed to be in.
func TestValidateTrustedProxiesAcceptsBothHalvesOrNeither(t *testing.T) {
	for _, tt := range []struct {
		name    string
		surface SurfaceConfig
	}{
		{"neither", SurfaceConfig{}},
		{"both", SurfaceConfig{
			TrustedProxies:     []string{"127.0.0.1", "10.0.0.0/8", "::1"},
			TrustedProxyHeader: forwardedHeader,
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := validateTrustedProxies("internal", tt.surface); err != nil {
				t.Errorf("validateTrustedProxies rejected %+v: %v", tt.surface, err)
			}
		})
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
