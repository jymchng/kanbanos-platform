package notification

import (
	"net/http"
	"net/netip"
	"testing"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func TestWebhookAddressAllowed(t *testing.T) {
	refused := []string{
		"0.0.0.0", "0.1.2.3", "10.0.0.1", "100.64.0.1", "100.127.255.255", "127.0.0.1", "127.9.9.9",
		"169.254.169.254", "172.16.0.1", "172.31.255.255", "192.0.0.1", "192.0.2.1", "192.88.99.1",
		"192.168.1.1", "198.18.0.1", "198.19.255.255", "198.51.100.1", "203.0.113.1",
		"224.0.0.1", "239.255.255.255", "240.0.0.1", "255.255.255.255",
		"::", "::1", "fe80::1", "fe80::1%eth0", "fec0::1", "fc00::1", "fd00:ec2::254", "ff02::1",
		"::127.0.0.1", "64:ff9b::7f00:1", "64:ff9b:1::1", "100::1", "2001::1", "2001:db8::1",
		"2002:7f00:1::", "3fff::1",
		"::ffff:127.0.0.1", "::ffff:127.0.0.1%eth0", "::ffff:10.0.0.1", "::ffff:169.254.169.254",
		"::ffff:192.168.1.1", "::ffff:100.64.0.1", "::ffff:0.0.0.0", "::ffff:224.0.0.1",
	}
	for _, ip := range refused {
		if webhookAddressAllowed(netip.MustParseAddr(ip), nil) {
			t.Errorf("%s must be refused", ip)
		}
	}
	for _, ip := range []string{
		"8.8.8.8", "9.255.255.255", "11.0.0.1", "100.63.255.255", "100.128.0.1", "172.15.0.1", "172.32.0.1",
		"192.167.0.1", "223.255.255.255", "2606:4700:4700::1111", "2a00:1450::1", "::ffff:8.8.8.8",
	} {
		if !webhookAddressAllowed(netip.MustParseAddr(ip), nil) {
			t.Errorf("%s is public and must be allowed", ip)
		}
	}
}

func TestWebhookAddressAllowlist(t *testing.T) {
	allowed, err := ParseAllowedCIDRs(" 10.1.0.0/16, fd00:1::/32 ,")
	if err != nil {
		t.Fatalf("ParseAllowedCIDRs: %v", err)
	}
	for ip, want := range map[string]bool{
		"10.1.2.3": true, "::ffff:10.1.2.3": true, "fd00:1::5": true, "8.8.8.8": true,
		"10.2.0.1": false, "127.0.0.1": false, "fd00:2::5": false,
	} {
		if got := webhookAddressAllowed(netip.MustParseAddr(ip), allowed); got != want {
			t.Errorf("allowed(%s) = %v, want %v", ip, got, want)
		}
	}
	if none, err := ParseAllowedCIDRs(""); err != nil || len(none) != 0 {
		t.Errorf("empty value = %v, %v; want no ranges", none, err)
	}
	for _, raw := range []string{"10.0.0.1", "internal", "10.0.0.0/8 10.1.0.0/16", "::ffff:10.0.0.0/104"} {
		if _, err := ParseAllowedCIDRs(raw); err == nil {
			t.Errorf("ParseAllowedCIDRs(%q) must fail", raw)
		}
	}
}

func TestWebhookClientIgnoresProxyEnvironment(t *testing.T) {
	if newWebhookClient(DefaultWebhookConfig()).Transport.(*http.Transport).Proxy != nil {
		t.Fatal("a proxy would connect on the worker's behalf, bypassing the address check")
	}
}

func TestValidateURL(t *testing.T) {
	for _, raw := range []string{"https://example.test/hook?x=1", "http://example.test:8080", "http://[2606:4700::1]/"} {
		if err := validateURL(raw); err != nil {
			t.Errorf("validateURL(%q) = %v", raw, err)
		}
	}
	for _, raw := range []string{
		"", "example.test/hook", "ftp://example.test", "file:///etc/passwd", "http://", "http:///path", "https://:443/",
		"http:example.test", "https://user:pw@example.test/", "https://user@example.test/", "http://exa mple.test", "http://a.test/\n",
	} {
		if err := validateURL(raw); !apperrors.Is(err, apperrors.CodeValidation) {
			t.Errorf("validateURL(%q) = %v, want a validation error", raw, err)
		}
	}
}
