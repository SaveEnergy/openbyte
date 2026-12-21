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
	return r.requestIP(req).owned()
}

// A canonical address may point into a much larger forwarding header.
// Use text within the request and owned() when retaining it.
type requestIP struct {
	text    string
	partial bool
}

func (ip requestIP) owned() string {
	if ip.partial {
		return strings.Clone(ip.text)
	}
	return ip.text
}

func (r *ClientIPResolver) requestIP(req *http.Request) requestIP {
	ip, literal, partial := r.resolve(req)
	if literal != "" {
		return requestIP{text: literal, partial: partial}
	}
	if !ip.IsValid() {
		return requestIP{text: unknownClientIP}
	}
	return requestIP{text: ip.String()}
}

// Transfers need the parsed address and can defer formatting a partial
// header until a log entry is actually written.
func (r *ClientIPResolver) addrFromRequest(req *http.Request) (netip.Addr, string) {
	ip, literal, partial := r.resolve(req)
	if partial {
		literal = ""
	}
	return ip, literal
}

// resolve returns the address, optional canonical text and whether that
// text is a substring of a forwarding header. The parser only strips bytes
// from the input, so equal lengths mean the entire header was used.
func (r *ClientIPResolver) resolve(req *http.Request) (netip.Addr, string, bool) {
	remoteIP, literal := parseClientAddress(req.RemoteAddr)
	if r == nil || !r.trustProxyHeaders || !r.isTrustedProxy(remoteIP) {
		return remoteIP, literal, false
	}

	// Read only the first value, as Header.Get does.
	if xff := req.Header["X-Forwarded-For"]; len(xff) > 0 && xff[0] != "" {
		if ip, text := r.rightmostUntrustedIP(xff[0]); ip.IsValid() {
			return ip, text, len(text) != len(xff[0])
		}
		// A nonempty chain of trusted or invalid hops must never fall
		// back to a potentially spoofed X-Real-IP.
		return remoteIP, literal, false
	}
	if real := req.Header["X-Real-Ip"]; len(real) > 0 && real[0] != "" {
		if ip, text := parseClientAddress(real[0]); ip.IsValid() {
			return ip, text, len(text) != len(real[0])
		}
	}
	return remoteIP, literal, false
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
	if ip.Is4() || (!ip.Is4In6() && reusableIPv6(addr)) {
		return ip, addr
	}
	// Keep IPv4-mapped IPv6 on the same trust checks and per-IP limits as IPv4.
	return ip.Unmap(), ""
}

// reusableIPv6 is only called for a parsed, unzoned, native IPv6 address.
// Require lowercase hex and no leading zeros. Leave ambiguous zero runs
// and embedded dotted decimal to netip's canonical formatter.
func reusableIPv6(s string) bool {
	fields, zeros := 0, 0
	for i := range len(s) {
		c := s[i]
		if c == ':' {
			continue
		}
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
		if i == 0 || s[i-1] == ':' {
			fields++
			if c == '0' {
				if i+1 < len(s) && s[i+1] != ':' {
					return false
				}
				zeros++
			}
		}
	}
	// With at most one zero field, eight fields cannot be compressed.
	// Otherwise accept only a single implicit run of at least two zeros
	// with no other zeros that could extend it or compete with it.
	return (fields == 8 && zeros <= 1) || (fields <= 6 && zeros == 0)
}
