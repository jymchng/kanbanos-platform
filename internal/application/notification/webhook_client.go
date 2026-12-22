package notification

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// Webhook URLs are supplied by users while the worker sits inside the
// deployment network, so the delivery client refuses every destination that is
// not a public unicast address. The check runs on the address being dialled,
// after name resolution, so a DNS answer that changes between two lookups
// cannot get around it.

// errWebhookAddressRefused reports a destination outside the public internet
// and outside WebhookConfig.AllowedCIDRs. It does not name the resolved
// address: delivery records are readable through the API.
var errWebhookAddressRefused = errors.New("refused: the webhook host resolves to an internal or reserved address that is not in WEBHOOK_ALLOWED_CIDRS")

// refusedIPv4 lists the IPv4 ranges that are not public unicast (IANA
// special-purpose registry, multicast and the reserved class E block).
var refusedIPv4 = mustPrefixes(
	"0.0.0.0/8",       // "this network", unspecified
	"10.0.0.0/8",      // private
	"100.64.0.0/10",   // carrier-grade NAT
	"127.0.0.0/8",     // loopback
	"169.254.0.0/16",  // link-local, cloud metadata
	"172.16.0.0/12",   // private
	"192.0.0.0/24",    // IETF protocol assignments
	"192.0.2.0/24",    // documentation
	"192.88.99.0/24",  // 6to4 relay
	"192.168.0.0/16",  // private
	"198.18.0.0/15",   // benchmarking
	"198.51.100.0/24", // documentation
	"203.0.113.0/24",  // documentation
	"224.0.0.0/4",     // multicast
	"240.0.0.0/4",     // reserved, broadcast
)

// publicIPv6 is the only global unicast block IANA has allocated. Loopback,
// unspecified, link-local, unique-local, multicast, IPv4-compatible and NAT64
// addresses are all outside it.
var publicIPv6 = netip.MustParsePrefix("2000::/3")

// refusedIPv6 lists the ranges inside publicIPv6 that are not public hosts.
var refusedIPv6 = mustPrefixes(
	"2001::/23",     // IETF protocol assignments, includes Teredo
	"2001:db8::/32", // documentation
	"2002::/16",     // 6to4, embeds an IPv4 address
	"3fff::/20",     // documentation
)

func mustPrefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(cidrs))
	for i, c := range cidrs {
		out[i] = netip.MustParsePrefix(c)
	}
	return out
}

func anyContains(prefixes []netip.Prefix, ip netip.Addr) bool {
	for _, p := range prefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// webhookAddressAllowed decides whether a delivery may connect to ip.
// IPv4-mapped IPv6 addresses are judged as the IPv4 address they reach.
func webhookAddressAllowed(ip netip.Addr, allowed []netip.Prefix) bool {
	ip = ip.Unmap()
	if anyContains(allowed, ip) {
		return true
	}
	if ip.Is4() {
		return !anyContains(refusedIPv4, ip)
	}
	return publicIPv6.Contains(ip) && !anyContains(refusedIPv6, ip)
}

// newWebhookClient builds the delivery client. It connects directly, ignoring
// proxy environment variables (a proxy would resolve the name itself), and
// returns 3xx responses instead of following them.
func newWebhookClient(cfg WebhookConfig) *http.Client {
	dialer := &net.Dialer{
		Timeout:   cfg.HTTPTimeout,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			target, err := netip.ParseAddrPort(address)
			if err != nil || !webhookAddressAllowed(target.Addr(), cfg.AllowedCIDRs) {
				return errWebhookAddressRefused
			}
			return nil
		},
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = dialer.DialContext
	return &http.Client{
		Timeout:   cfg.HTTPTimeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// ParseAllowedCIDRs parses WEBHOOK_ALLOWED_CIDRS: comma-separated CIDR ranges
// that deliveries may reach although they are not public.
func ParseAllowedCIDRs(raw string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		p, err := netip.ParsePrefix(item)
		if err != nil {
			return nil, fmt.Errorf("invalid CIDR %q", item)
		}
		if p.Addr().Is4In6() {
			return nil, fmt.Errorf("invalid CIDR %q: write IPv4 ranges in IPv4 notation", item)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// validateURL checks the shape of a webhook URL. Where it leads is checked
// when a delivery connects.
func validateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return apperrors.Validation("webhook URL must be an http(s) URL with a host")
	}
	if u.User != nil {
		return apperrors.Validation("webhook URL must not contain credentials")
	}
	return nil
}
