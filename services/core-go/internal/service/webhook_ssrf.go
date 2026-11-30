package service

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const maxWebhookURLLength = 2048

var disallowedWebhookPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "This host on this network"
	netip.MustParsePrefix("10.0.0.0/8"),      // RFC 1918 private
	netip.MustParsePrefix("100.64.0.0/10"),   // RFC 6598 CGNAT / shared address space
	netip.MustParsePrefix("127.0.0.0/8"),     // IPv4 loopback
	netip.MustParsePrefix("169.254.0.0/16"),  // Link-local / cloud metadata
	netip.MustParsePrefix("172.16.0.0/12"),   // RFC 1918 private
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1
	netip.MustParsePrefix("192.168.0.0/16"),  // RFC 1918 private
	netip.MustParsePrefix("198.18.0.0/15"),   // Benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2
	netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3
	netip.MustParsePrefix("224.0.0.0/4"),     // Multicast
	netip.MustParsePrefix("240.0.0.0/4"),     // Reserved / broadcast
	netip.MustParsePrefix("::/128"),          // Unspecified
	netip.MustParsePrefix("::1/128"),         // IPv6 loopback
	netip.MustParsePrefix("64:ff9b::/96"),    // NAT64 well-known
	netip.MustParsePrefix("64:ff9b:1::/48"),  // NAT64 local-use
	netip.MustParsePrefix("100::/64"),        // Discard-only
	netip.MustParsePrefix("2001:db8::/32"),   // Documentation
	netip.MustParsePrefix("fc00::/7"),        // Unique local IPv6
	netip.MustParsePrefix("fe80::/10"),       // Link-local IPv6
	netip.MustParsePrefix("ff00::/8"),        // Multicast IPv6
}

// IsDisallowedIP reports whether addr falls in any loopback, private, CGNAT,
// link-local, multicast, or otherwise reserved non-public IP range.
func IsDisallowedIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return true
	}
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return true
	}
	for _, prefix := range disallowedWebhookPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// ValidateWebhookURL validates a webhook destination URL before storage or delivery.
func ValidateWebhookURL(rawURL string, allowLocal bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || len(trimmed) > maxWebhookURLLength {
		return nil, errors.New("webhook destination URL is empty or exceeds maximum length")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return nil, errors.New("invalid webhook destination URL")
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if host == "" {
		return nil, errors.New("invalid webhook host")
	}
	if !allowLocal {
		port := parsed.Port()
		if port != "" && port != "443" {
			return nil, errors.New("webhook URL must use default HTTPS port 443")
		}
		if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
			return nil, errors.New("webhook host is disallowed")
		}
		if addr, err := netip.ParseAddr(host); err == nil && IsDisallowedIP(addr) {
			return nil, errors.New("webhook host resolves to disallowed private/reserved IP")
		}
	}
	return parsed, nil
}

// NewSafeWebhookHTTPClient builds an HTTP client that eliminates DNS rebinding TOCTOU
// by resolving DNS once, rejecting disallowed IPs, and dialing the validated IP directly.
func NewSafeWebhookHTTPClient(allowLocal bool) *http.Client {
	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	}

	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("split webhook host/port: %w", err)
			}
			if allowLocal {
				return dialer.DialContext(ctx, network, addr)
			}
			if port != "443" {
				return nil, errors.New("webhook destination port must be 443")
			}

			var selected netip.Addr
			if literal, parseErr := netip.ParseAddr(host); parseErr == nil {
				if IsDisallowedIP(literal) {
					return nil, errors.New("webhook host resolves to disallowed private/reserved IP")
				}
				selected = literal.Unmap()
			} else {
				addrs, lookupErr := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
				if lookupErr != nil {
					return nil, fmt.Errorf("resolve webhook host: %w", lookupErr)
				}
				if len(addrs) == 0 {
					return nil, errors.New("webhook host resolved to no IP addresses")
				}
				for _, resolved := range addrs {
					if IsDisallowedIP(resolved) {
						return nil, errors.New("webhook host resolves to disallowed private/reserved IP")
					}
				}
				selected = addrs[0].Unmap()
			}

			return dialer.DialContext(ctx, network, net.JoinHostPort(selected.String(), port))
		},
	}

	return &http.Client{
		Timeout:   5 * time.Second,
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
