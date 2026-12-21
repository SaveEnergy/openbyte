package api_test

import (
	"net/http/httptest"
	"testing"

	"github.com/saveenergy/openbyte/internal/api"
	"github.com/saveenergy/openbyte/internal/config"
)

const (
	clientIPMethod           = "GET"
	clientIPURL              = "http://example.com"
	localhostWithPort        = "127.0.0.1:1234"
	clientLoopbackIP         = "127.0.0.1"
	forwardedClientIP        = "203.0.113.10"
	realClientIP             = "10.0.0.1"
	realIPHeaderValue        = "198.51.100.5"
	headerForwardedFor       = "X-Forwarded-For"
	headerRealIP             = "X-Real-IP"
	trustedLoopbackCIDR      = "127.0.0.0/8"
	trustedPrivateCIDR       = "10.0.0.0/8"
	clientIPWantFmt          = "client ip = %s, want %s"
	clientIPRightmostWantFmt = "client ip = %s, want %s (rightmost untrusted)"
)

func TestClientIPResolverTrustedProxy(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.TrustProxyHeaders = true
	cfg.TrustedProxyCIDRs = []string{trustedLoopbackCIDR, trustedPrivateCIDR}

	resolver := api.NewClientIPResolver(cfg)
	req := httptest.NewRequest(clientIPMethod, clientIPURL, nil)
	req.RemoteAddr = localhostWithPort
	// Rightmost-untrusted: skip 10.0.0.1 (trusted), return 203.0.113.10 (real client)
	req.Header.Set(headerForwardedFor, forwardedClientIP+", "+realClientIP)

	ip := resolver.FromRequest(req)
	if ip != forwardedClientIP {
		t.Fatalf(clientIPWantFmt, ip, forwardedClientIP)
	}
}

func TestClientIPResolverRightmostUntrusted(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.TrustProxyHeaders = true
	cfg.TrustedProxyCIDRs = []string{trustedLoopbackCIDR}

	resolver := api.NewClientIPResolver(cfg)
	req := httptest.NewRequest(clientIPMethod, clientIPURL, nil)
	req.RemoteAddr = localhostWithPort
	// Attacker prepends spoofed IP; rightmost-untrusted returns 10.0.0.1 (real client)
	req.Header.Set(headerForwardedFor, "1.2.3.4, "+realClientIP)

	ip := resolver.FromRequest(req)
	if ip != realClientIP {
		t.Fatalf(clientIPRightmostWantFmt, ip, realClientIP)
	}
}

func TestClientIPResolverUntrustedProxy(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.TrustProxyHeaders = true
	cfg.TrustedProxyCIDRs = []string{trustedPrivateCIDR}

	resolver := api.NewClientIPResolver(cfg)
	req := httptest.NewRequest(clientIPMethod, clientIPURL, nil)
	req.RemoteAddr = localhostWithPort
	req.Header.Set(headerForwardedFor, forwardedClientIP)

	ip := resolver.FromRequest(req)
	if ip != clientLoopbackIP {
		t.Fatalf(clientIPWantFmt, ip, clientLoopbackIP)
	}
}

func TestClientIPResolverFallbackToRealIP(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.TrustProxyHeaders = true
	cfg.TrustedProxyCIDRs = []string{trustedLoopbackCIDR}

	resolver := api.NewClientIPResolver(cfg)
	req := httptest.NewRequest(clientIPMethod, clientIPURL, nil)
	req.RemoteAddr = localhostWithPort
	req.Header.Set(headerRealIP, realIPHeaderValue)

	ip := resolver.FromRequest(req)
	if ip != realIPHeaderValue {
		t.Fatalf(clientIPWantFmt, ip, realIPHeaderValue)
	}
}

func TestClientIPResolverXFFOnlyTrustedNoXRealIPFallback(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.TrustProxyHeaders = true
	cfg.TrustedProxyCIDRs = []string{trustedLoopbackCIDR, trustedPrivateCIDR}

	resolver := api.NewClientIPResolver(cfg)
	req := httptest.NewRequest(clientIPMethod, clientIPURL, nil)
	req.RemoteAddr = localhostWithPort
	// XFF contains only trusted IPs; X-Real-IP could be attacker-spoofed — must not use it.
	req.Header.Set(headerForwardedFor, realClientIP)
	req.Header.Set(headerRealIP, "1.2.3.4")

	ip := resolver.FromRequest(req)
	if ip != clientLoopbackIP {
		t.Fatalf("when XFF has only trusted hops, must fall back to remoteAddr, not X-Real-IP: got %s, want %s", ip, clientLoopbackIP)
	}
}

func TestClientIPResolverHeaderPrecedence(t *testing.T) {
	resolver := api.NewClientIPResolver(&config.Config{
		TrustProxyHeaders: true,
		TrustedProxyCIDRs: []string{trustedLoopbackCIDR},
	})
	for _, tc := range []struct {
		forwarded, real []string
		want            string
	}{
		{nil, nil, clientLoopbackIP},
		{nil, []string{"", realIPHeaderValue}, clientLoopbackIP},
		{nil, []string{realIPHeaderValue, forwardedClientIP}, realIPHeaderValue},
		{[]string{"", forwardedClientIP}, []string{realIPHeaderValue}, realIPHeaderValue},
		{[]string{" , invalid, ", forwardedClientIP}, []string{realIPHeaderValue}, clientLoopbackIP},
		{[]string{forwardedClientIP, realClientIP}, []string{realIPHeaderValue}, forwardedClientIP},
	} {
		req := httptest.NewRequest(clientIPMethod, clientIPURL, nil)
		req.RemoteAddr = localhostWithPort
		for _, v := range tc.forwarded {
			req.Header.Add(headerForwardedFor, v)
		}
		for _, v := range tc.real {
			req.Header.Add(headerRealIP, v)
		}
		if got := resolver.FromRequest(req); got != tc.want {
			t.Errorf("headers %v resolved to %q, want %q", req.Header, got, tc.want)
		}
	}
}

func TestClientIPResolverProxyPrefixes(t *testing.T) {
	for _, tc := range []struct{ cidr, remote, want string }{
		{"::ffff:127.0.0.99/120", localhostWithPort, forwardedClientIP},
		{"::ffff:127.0.0.99/120", "[::ffff:127.0.1.1]:80", "127.0.1.1"},
		{"::ffff:0:0/96", localhostWithPort, forwardedClientIP},
		{"::ffff:0:0/95", localhostWithPort, clientLoopbackIP},
		{"::/0", localhostWithPort, clientLoopbackIP},
		{"::/0", "[2001:db8::1]:80", forwardedClientIP},
		{"127.0.0.0/08", localhostWithPort, forwardedClientIP},
	} {
		resolver := api.NewClientIPResolver(&config.Config{
			TrustProxyHeaders: true,
			TrustedProxyCIDRs: []string{tc.cidr},
		})
		req := httptest.NewRequest(clientIPMethod, clientIPURL, nil)
		req.RemoteAddr = tc.remote
		req.Header.Set(headerRealIP, forwardedClientIP)
		if got := resolver.FromRequest(req); got != tc.want {
			t.Errorf("proxy CIDR %q, remote %q resolved to %q, want %q", tc.cidr, tc.remote, got, tc.want)
		}
	}
}

func TestClientIPResolverAddressForms(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.TrustProxyHeaders = true
	cfg.TrustedProxyCIDRs = []string{trustedLoopbackCIDR, trustedPrivateCIDR, "2001:db8:1::/48"}
	resolver := api.NewClientIPResolver(cfg)
	for _, tc := range []struct {
		remote, forwarded, want string
	}{
		{" 192.0.2.1:80 ", forwardedClientIP, "192.0.2.1"},
		{"0.0.0.0", forwardedClientIP, "0.0.0.0"},
		{"1.2.3.4:443", forwardedClientIP, "1.2.3.4"},
		{"1.2.3.4:80:90", forwardedClientIP, "unknown"},
		{"255.255.255.255", forwardedClientIP, "255.255.255.255"},
		{"127.0.0.1:80]", forwardedClientIP, "unknown"},
		{"127.0.0.1:[80", forwardedClientIP, "unknown"},
		{"127.0.0.1:80:90", forwardedClientIP, "unknown"},
		{"127.0.0.1:http", forwardedClientIP, forwardedClientIP},
		{localhostWithPort, "unknown, 203.0.113.10, 10.1.1.1:443", forwardedClientIP},
		{"[192.0.2.1]", forwardedClientIP, "192.0.2.1"},
		{"192.0.02.1:80", forwardedClientIP, "unknown"},
		{"[::ffff:192.0.2.1]:80", forwardedClientIP, "192.0.2.1"},
		{"[::ffff:127.0.0.1]:80", "203.0.113.10:42, ::ffff:10.0.0.1", forwardedClientIP},
		{"[2001:db8:1::1]:80", "[2001:db8::A]:443, [2001:db8:1::2]", "2001:db8::a"},
		{localhostWithPort, "198.51.100.5, 2001:db8::12:34", "2001:db8::12:34"},
		{"[2001:DB8:1::A]:443", "2001:db8:1::2, ::ffff:10.1.1.1", "2001:db8:1::a"},
		{"[2001:db8:1::1]:80", "198.51.100.5, 2001:0DB8::A, ::ffff:10.1.1.1, 2001:db8:1::B", "2001:db8::a"},
		{localhostWithPort, "198.51.100.5, ::ffff:203.0.113.10, 2001:db8:1::2", forwardedClientIP},
		{localhostWithPort, "fe80::1%eth0", clientLoopbackIP},
		{"[fe80::1%eth0]:80", forwardedClientIP, "unknown"},
		{"invalid", forwardedClientIP, "unknown"},
	} {
		req := httptest.NewRequest(clientIPMethod, clientIPURL, nil)
		req.RemoteAddr = tc.remote
		req.Header.Set(headerForwardedFor, tc.forwarded)
		if got := resolver.FromRequest(req); got != tc.want {
			t.Errorf("remote %q, forwarded %q resolved to %q, want %q", tc.remote, tc.forwarded, got, tc.want)
		}
	}
}
