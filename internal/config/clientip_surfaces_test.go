// SPDX-License-Identifier: AGPL-3.0-only

// Package config_test holds the one test that has to see both surfaces at once.
//
// It lives in an external test package, and in this package rather than in either surface, because
// CLAUDE.md's own invariant is that internal/portal never imports internal/httpapi: the portal
// process must not depend on the internal surface's package. An external test package compiled
// beside internal/config depends on neither at build time and creates no cycle, so the assertion
// can exist without the dependency it is asserting about.
package config_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mentesan/peart/internal/config"
	"github.com/mentesan/peart/internal/httpapi"
	"github.com/mentesan/peart/internal/portal"
)

// surfaceUnderProxy is the configuration a real install writes once it puts a terminator in front:
// the connector's own address, and the header that connector sends.
var surfaceUnderProxy = config.SurfaceConfig{
	TrustedProxies:     []string{"127.0.0.1"},
	TrustedProxyHeader: "CF-Connecting-IP",
}

// TestBothSurfacesResolveTheSameAddress is contract 7 stated as a test rather than as a promise.
//
// There used to be two clientIP functions, one per surface, with the same body and equivalent
// comments. Two copies of a security rule is a rule that will eventually be two rules, and the day
// they diverge is the day one of them believes a header it should not. There is one implementation
// now, and this is what would catch a second one growing back: the same four requests through both
// surfaces' own middleware chains, asserting they agree.
func TestBothSurfacesResolveTheSameAddress(t *testing.T) {
	resolver := config.NewClientIPResolver(surfaceUnderProxy, nil)

	tests := []struct {
		name, peer, header, want string
	}{
		{"trusted peer, header read", "127.0.0.1", "203.0.113.7", "203.0.113.7"},
		{"untrusted peer, header ignored", "198.51.100.4", "203.0.113.7", "198.51.100.4"},
		{"trusted peer, no header", "127.0.0.1", "", "127.0.0.1"},
		{"trusted peer, unusable header", "127.0.0.1", "not-an-ip", "127.0.0.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The portal's own chain, and the internal surface's own chain, each ending in a handler
			// that records what its package would have used.
			var fromPortal, fromInternal string
			portalChain := portal.Chain(resolver.Middleware)(http.HandlerFunc(
				func(_ http.ResponseWriter, r *http.Request) { fromPortal = config.ClientIPFrom(r) }))
			internalChain := httpapi.Chain(resolver.Middleware)(http.HandlerFunc(
				func(_ http.ResponseWriter, r *http.Request) { fromInternal = config.ClientIPFrom(r) }))

			for _, h := range []http.Handler{portalChain, internalChain} {
				req := httptest.NewRequest(http.MethodGet, "/", nil)
				req.RemoteAddr = tt.peer + ":41234"
				if tt.header != "" {
					req.Header.Set("CF-Connecting-IP", tt.header)
				}
				h.ServeHTTP(httptest.NewRecorder(), req)
			}

			if fromPortal != tt.want || fromInternal != tt.want {
				t.Errorf("portal resolved %q, internal resolved %q, both want %q",
					fromPortal, fromInternal, tt.want)
			}
		})
	}
}
