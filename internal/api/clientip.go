package api

import (
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/saveenergy/openbyte/internal/config"
)

const unknownClientIP = "unknown"

type ClientIPResolver struct {
	trustProxyHeaders bool
	trustedProxyNets  []netip.Prefix
}

func NewClientIPResolver(cfg *config.Config) *ClientIPResolver {
	if cfg == nil {
		return &ClientIPResolver{}
	}
	trustedNetworks, invalidCIDRs := parseTrustedProxyCIDRs(cfg.TrustedProxyCIDRs)
	trustProxyHeaders := cfg.TrustProxyHeaders
	if trustProxyHeaders && len(invalidCIDRs) > 0 {
		// Fail closed on proxy trust when CIDR config is invalid.
		slog.Error("disabling trusted proxy headers due to invalid trusted CIDRs",
			"invalid_cidrs", strings.Join(invalidCIDRs, ","))
		trustProxyHeaders = false
	}
	return &ClientIPResolver{
		trustProxyHeaders: trustProxyHeaders,
		trustedProxyNets:  trustedNetworks,
	}
}

func (r *ClientIPResolver) FromRequest(req *http.Request) string {
	ip, literal := r.addrFromRequest(req)
	if literal != "" {
		return literal
	}
	if !ip.IsValid() {
		return unknownClientIP
	}
	return ip.String()
}

// Return the resolved address and, when available, its canonical IPv4 text.
func (r *ClientIPResolver) addrFromRequest(req *http.Request) (netip.Addr, string) {
	remoteIP, literal := parseClientAddress(req.RemoteAddr)
	if r == nil || !r.trustProxyHeaders || !r.isTrustedProxy(remoteIP) {
		return remoteIP, literal
	}

	// Read only the first value, as Header.Get does.
	if xff := req.Header["X-Forwarded-For"]; len(xff) > 0 && xff[0] != "" {
		if ip, text := r.rightmostUntrustedIP(xff[0]); ip.IsValid() {
			return ip, wholeHeaderIP(text, xff[0])
		}
		// A nonempty chain of trusted or invalid hops must never fall
		// back to a potentially spoofed X-Real-IP.
		return remoteIP, literal
	}
	if real := req.Header["X-Real-Ip"]; len(real) > 0 && real[0] != "" {
		if ip, text := parseClientAddress(real[0]); ip.IsValid() {
			return ip, wholeHeaderIP(text, real[0])
		}
	}
	return remoteIP, literal
}

// Reuse only a whole, validated IPv4 header value. A substring could
// keep an arbitrarily long proxy chain alive in a rate limit bucket.
func wholeHeaderIP(literal, header string) string {
	if literal == header {
		return literal
	}
	return ""
}

// rightmostUntrustedIP walks X-Forwarded-For entries from right to left,
// skipping trusted proxy IPs. The first non-trusted entry is the real client.
// This prevents spoofing via attacker-prepended XFF values.
func (r *ClientIPResolver) rightmostUntrustedIP(xff string) (netip.Addr, string) {
	// Parse from the right without strings.Split (avoids a slice alloc per request).
	remainder := xff
	for remainder != "" {
		idx := strings.LastIndexByte(remainder, ',')
		var part string
		if idx == -1 {
			part = remainder
			remainder = ""
		} else {
			part = remainder[idx+1:]
			remainder = remainder[:idx]
		}
		if ip, literal := parseClientAddress(part); ip.IsValid() && !r.isTrustedProxy(ip) {
			return ip, literal
		}
	}
	return netip.Addr{}, ""
}

func (r *ClientIPResolver) isTrustedProxy(ip netip.Addr) bool {
	for _, network := range r.trustedProxyNets {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

func parseTrustedProxyCIDRs(cidrs []string) ([]netip.Prefix, []string) {
	networks := make([]netip.Prefix, 0, len(cidrs))
	invalid := make([]string, 0)
	for _, entry := range cidrs {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		_, network, err := net.ParseCIDR(trimmed)
		if err != nil {
			slog.Warn("invalid trusted proxy CIDR", "cidr", trimmed, "error", err)
			invalid = append(invalid, trimmed)
			continue
		}
		// Keep the same CIDR syntax as config validation. Like IPNet.Contains,
		// treat a masked IPv4-mapped network as its IPv4 equivalent.
		addr, _ := netip.AddrFromSlice(network.IP)
		ones, _ := network.Mask.Size()
		if addr.Is4In6() {
			addr = addr.Unmap()
			ones -= 96
		}
		networks = append(networks, netip.PrefixFrom(addr, ones))
	}
	return networks, invalid
}

func parseClientIP(value string) netip.Addr {
	ip, _ := parseClientAddress(value)
	return ip
}

// Accept a socket address or a bare proxy hop. Keep unbracketed IPv6
// intact and let netip validate every address we accept.
func parseClientAddress(value string) (netip.Addr, string) {
	addr := strings.TrimSpace(value)
	if addr == "" {
		return netip.Addr{}, ""
	}
	if addr[0] == '[' {
		if addr[len(addr)-1] == ']' {
			addr = addr[1 : len(addr)-1]
		} else {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return netip.Addr{}, ""
			}
			addr = host
		}
	} else if host, port, found := strings.Cut(addr, ":"); !found {
		// Without a colon only dotted IPv4 is possible. Skip allocating
		// parse errors for common non-address tokens such as "unknown".
		if len(addr) < 7 || len(addr) > 15 || addr[0] < '0' || addr[0] > '9' {
			return netip.Addr{}, ""
		}
	} else if strings.IndexByte(port, ':') < 0 {
		// As in SplitHostPort, reject stray brackets in the port.
		if strings.IndexByte(port, '[') >= 0 || strings.IndexByte(port, ']') >= 0 {
			return netip.Addr{}, ""
		}
		addr = host
	}
	ip, err := netip.ParseAddr(addr)
	if err != nil || ip.Zone() != "" {
		return netip.Addr{}, ""
	}
	// ParseAddr accepts native IPv4 only in canonical dotted decimal.
	if ip.Is4() {
		return ip, addr
	}
	// Keep IPv4-mapped IPv6 on the same trust checks and per-IP limits as IPv4.
	return ip.Unmap(), ""
}
