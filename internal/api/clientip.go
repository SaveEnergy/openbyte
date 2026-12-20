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

// Only return a reusable literal from the socket. Forwarded header
// substrings could retain the entire header in a rate limit bucket.
func (r *ClientIPResolver) addrFromRequest(req *http.Request) (netip.Addr, string) {
	remoteIP, literal := parseClientAddress(req.RemoteAddr)
	if r == nil || !r.trustProxyHeaders || !r.isTrustedProxy(remoteIP) {
		return remoteIP, literal
	}

	// Read the first value under the canonical key, as Header.Get does.
	// This avoids normalizing the keys on every trusted request.
	if xff := req.Header["X-Forwarded-For"]; len(xff) > 0 && xff[0] != "" {
		if clientIP := r.rightmostUntrustedIP(xff[0]); clientIP.IsValid() {
			return clientIP, ""
		}
		// A nonempty chain with only trusted or invalid hops must never
		// fall back to a potentially spoofed X-Real-IP.
		return remoteIP, literal
	}
	if real := req.Header["X-Real-Ip"]; len(real) > 0 && real[0] != "" {
		if clientIP := parseClientIP(real[0]); clientIP.IsValid() {
			return clientIP, ""
		}
	}
	return remoteIP, literal
}

// rightmostUntrustedIP walks X-Forwarded-For entries from right to left,
// skipping trusted proxy IPs. The first non-trusted entry is the real client.
// This prevents spoofing via attacker-prepended XFF values.
func (r *ClientIPResolver) rightmostUntrustedIP(xff string) netip.Addr {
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
		if ip := parseClientIP(part); ip.IsValid() && !r.isTrustedProxy(ip) {
			return ip
		}
	}
	return netip.Addr{}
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

// Accept a socket address or a bare proxy hop. Skip SplitHostPort for
// bare IPs, including unbracketed IPv6, to avoid allocating a parse error.
func parseClientAddress(value string) (netip.Addr, string) {
	addr := strings.TrimSpace(value)
	if addr == "" {
		return netip.Addr{}, ""
	}
	if strings.HasPrefix(addr, "[") && strings.HasSuffix(addr, "]") {
		addr = addr[1 : len(addr)-1]
	} else if strings.HasPrefix(addr, "[") || strings.Count(addr, ":") == 1 {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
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
