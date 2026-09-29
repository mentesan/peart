// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
)

// ClientIPResolver answers one question for a surface: which address is the client's.
//
// Both surfaces used to answer it with r.RemoteAddr alone, each with its own copy of the same
// function and the same comment explaining why nothing else was safe. That comment was right, and
// it was right about the code rather than about the world: with no declared list of trusted
// proxies, reading a header the client controls lets the client claim any address it likes. What
// was missing was the declaration, not the caution (task A-TRUSTED-PROXY-CAN-NAME-THE-CLIENT).
//
// There is one implementation for both surfaces on purpose. Two copies of a rule this shape is a
// rule that will eventually be two different rules, and the day they diverge is the day one of them
// trusts a header it should not. cmd/peart and cmd/peart-portal stay separate processes (ADR 0007);
// that separation is of HTTP surfaces, not of the packages they share, and both already import this
// one.
//
// The zero value is the old behaviour exactly: no trusted peers, no header read, the TCP peer's own
// address. A deployment that never configures anything sees no change at all, which is the
// compatibility contract.
type ClientIPResolver struct {
	// trusted is the set of peers whose forwarded header is believed. Empty means believe nobody.
	trusted []netPrefix
	// header is the name to read from a trusted peer. Never guessed: a Cloudflare tunnel sends
	// CF-Connecting-IP, an nginx sends whatever the operator told it to, and picking
	// X-Forwarded-For because it is common is picking one deployment's answer for every deployment.
	header string
	// configuredHeader is the name exactly as the operator wrote it. header is canonicalised for
	// lookup, which turns CF-Connecting-IP into Cf-Connecting-Ip; a fallback report naming that back
	// at an operator who is trying to find their own typo would be answering with a different string
	// than the one in their file.
	configuredHeader string
	// onFallback is called when a trusted peer sends no usable header. Optional; see Resolve.
	onFallback func(peer, header string)
}

// netPrefix is one entry of the trusted list: either a single address or a CIDR range. Both are
// stored as a prefix, a single address being a prefix with every bit significant, so matching has
// one path rather than two.
type netPrefix struct {
	prefix net.IPNet
	raw    string
}

func (p netPrefix) contains(ip net.IP) bool { return p.prefix.Contains(ip) }

// parseTrustedPeer accepts "10.0.0.7" or "10.0.0.0/8" and rejects anything else, which is what
// makes a typo in the list a refusal at boot instead of a peer that silently never matches.
func parseTrustedPeer(raw string) (netPrefix, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return netPrefix{}, fmt.Errorf("empty entry")
	}
	if strings.Contains(raw, "/") {
		_, network, err := net.ParseCIDR(raw)
		if err != nil {
			return netPrefix{}, fmt.Errorf("%q is not a valid CIDR range: %w", raw, err)
		}
		return netPrefix{prefix: *network, raw: raw}, nil
	}
	ip := net.ParseIP(raw)
	if ip == nil {
		return netPrefix{}, fmt.Errorf("%q is not a valid IP address or CIDR range", raw)
	}
	bits := 8 * net.IPv4len
	if ip.To4() == nil {
		bits = 8 * net.IPv6len
	}
	return netPrefix{prefix: net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)}, raw: raw}, nil
}

// NewClientIPResolver builds the resolver a surface uses, from that surface's own configuration.
// It assumes Validate has already run: the two fields are validated together at boot
// (validateTrustedProxies), so an entry that does not parse here is dropped rather than guessed at,
// which cannot happen on a configuration that started.
//
// onFallback may be nil. When it is not, it is called on every request from a trusted peer that
// carries no usable header -- see Resolve for why that case is reported rather than refused.
func NewClientIPResolver(c SurfaceConfig, onFallback func(peer, header string)) ClientIPResolver {
	r := ClientIPResolver{
		header:           http.CanonicalHeaderKey(c.TrustedProxyHeader),
		configuredHeader: c.TrustedProxyHeader,
		onFallback:       onFallback,
	}
	for _, raw := range c.TrustedProxies {
		p, err := parseTrustedPeer(raw)
		if err != nil {
			continue
		}
		r.trusted = append(r.trusted, p)
	}
	return r
}

// PeerIP is the TCP peer's own address, without its port: what net/http itself observed, and what
// every caller used before this type existed. Exported because the resolver is not the only thing
// that ever wants the peer -- the fallback report names it, and a test asserting the difference
// needs both halves.
func PeerIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// Resolve returns the address to treat as the client's.
//
// The header is read if and only if the TCP peer is in the trusted list. Not "if the header looks
// plausible", not "if the peer is a loopback address", not "if no other source is available": the
// peer check is the single line between this and handing every client the ability to name its own
// address, which is the defect the two old implementations existed to avoid.
//
// A trusted peer that sends no header, or an unparseable one, falls back to the peer's own address
// and reports it. Falling back rather than refusing is the conservative side: refusing would turn a
// misconfigured proxy into an outage, and buys nothing, while collapsing every client into one
// bucket limits too much and never too little. Reporting is what keeps that state from being
// indistinguishable from working.
//
// A note for whoever reads the session table later: once a deployment turns this on, rows written
// before and after carry addresses of different natures -- the connector's for the old ones, the
// client's for the new. There is no migration, only that reading.
func (c ClientIPResolver) Resolve(r *http.Request) string {
	peer := PeerIP(r)
	if len(c.trusted) == 0 || c.header == "" {
		return peer
	}

	ip := net.ParseIP(peer)
	if ip == nil {
		return peer
	}
	trusted := false
	for _, p := range c.trusted {
		if p.contains(ip) {
			trusted = true
			break
		}
	}
	if !trusted {
		return peer
	}

	forwarded := firstForwardedAddress(r.Header.Get(c.header))
	if forwarded == "" {
		if c.onFallback != nil {
			c.onFallback(peer, c.configuredHeader)
		}
		return peer
	}
	return forwarded
}

// firstForwardedAddress takes the leftmost address of a forwarded header and returns it only if it
// parses as an IP. Leftmost because that is where the original client sits in the X-Forwarded-For
// convention every proxy that appends follows; single-value headers such as CF-Connecting-IP have
// exactly one element and read the same way. An unparseable value is no value: a resolver that
// passed a string through unchecked would put whatever a proxy sent straight into the audit trail.
func firstForwardedAddress(value string) string {
	first, _, _ := strings.Cut(value, ",")
	first = strings.TrimSpace(first)
	if first == "" {
		return ""
	}
	// A proxy that sends host:port (rare, but Forwarded-style values do exist) still names an
	// address; anything that is not an address at all is discarded.
	if host, _, err := net.SplitHostPort(first); err == nil {
		first = host
	}
	first = strings.Trim(first, "[]")
	if net.ParseIP(first) == nil {
		return ""
	}
	return first
}

// validateTrustedProxies is the boot-time half, in the same shape validatePublicURL already uses:
// well-formed when present, and the two fields required together.
//
// Together, because either one alone is configuration that looks switched on and is not. A list
// with no header name reads nothing and silently keeps the old behaviour; a header name with no
// list is believed for nobody. Both are the kind of half-configuration an operator writes once and
// then trusts for a year.
func validateTrustedProxies(name string, c SurfaceConfig) error {
	list, header := c.TrustedProxies, strings.TrimSpace(c.TrustedProxyHeader)

	if len(list) > 0 && header == "" {
		return fmt.Errorf(
			"config: %s.trusted_proxies is set but %s.trusted_proxy_header is empty: without the header "+
				"name there is nothing to read, so the list would be believed and never used", name, name)
	}
	if header != "" && len(list) == 0 {
		return fmt.Errorf(
			"config: %s.trusted_proxy_header is set but %s.trusted_proxies is empty: the header is only "+
				"ever read from a peer on that list, so this reads it from nobody", name, name)
	}
	for _, raw := range list {
		if _, err := parseTrustedPeer(raw); err != nil {
			return fmt.Errorf("config: %s.trusted_proxies: %w", name, err)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------------------------
// Carrying the resolved address through a request
// ---------------------------------------------------------------------------------------------

type clientIPContextKey struct{}

// Middleware resolves the client address once per request and puts it where every consumer on that
// request reads it. Once, because Resolve walks the trusted list and a request has one answer:
// resolving per consumer would let the access log and the session row disagree if the list ever
// changed under them, and would pay for the walk five times on a login.
//
// It is the only writer of that context value. A surface that forgets to install this middleware
// gets ClientIPFrom's fallback, which is the TCP peer -- the behaviour from before this existed, so
// a wiring mistake is conservative rather than dangerous. It is still a mistake, and each surface
// has a test that the resolved address actually reaches its log and its session.
func (c ClientIPResolver) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), clientIPContextKey{}, c.Resolve(r))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// ClientIPFrom is what every consumer calls: the address Middleware resolved for this request, or
// the TCP peer when no middleware ran. Both surfaces call this and neither keeps a clientIP of its
// own any more -- one rule, one implementation, which for a security rule is the whole point.
func ClientIPFrom(r *http.Request) string {
	if v, ok := r.Context().Value(clientIPContextKey{}).(string); ok && v != "" {
		return v
	}
	return PeerIP(r)
}
