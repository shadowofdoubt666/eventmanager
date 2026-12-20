package security

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var (
	ErrInvalidPushEndpoint = errors.New("unsupported or unsafe push endpoint")
	ErrBlockedIPAddress    = errors.New("connection to private or restricted IP blocked")

	cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")
	benchPrefix = netip.MustParsePrefix("198.18.0.0/15")
	docV4A      = netip.MustParsePrefix("192.0.2.0/24")
	docV4B      = netip.MustParsePrefix("198.51.100.0/24")
	docV4C      = netip.MustParsePrefix("203.0.113.0/24")
	docV6       = netip.MustParsePrefix("2001:db8::/32")
)

// ValidatePushEndpoint enforces strict HTTPS + official Web Push provider hostname allowlisting.
func ValidatePushEndpoint(raw string) (*url.URL, error) {
	if len(raw) < 16 || len(raw) > 2048 {
		return nil, ErrInvalidPushEndpoint
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, ErrInvalidPushEndpoint
	}
	if u.Scheme != "https" || u.User != nil || u.Host == "" {
		return nil, ErrInvalidPushEndpoint
	}
	if port := u.Port(); port != "" && port != "443" {
		return nil, ErrInvalidPushEndpoint
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" || net.ParseIP(host) != nil {
		return nil, ErrInvalidPushEndpoint
	}
	if !isAllowedPushHost(host) {
		return nil, ErrInvalidPushEndpoint
	}
	return u, nil
}

func isAllowedPushHost(host string) bool {
	switch host {
	case "fcm.googleapis.com",
		"updates.push.services.mozilla.com",
		"updates-autopush.stage.mozaws.net",
		"android.googleapis.com",
		"push.apple.com":
		return true
	}
	if strings.HasSuffix(host, ".push.apple.com") && len(host) > len(".push.apple.com") {
		return true
	}
	if strings.HasSuffix(host, ".notify.windows.com") && len(host) > len(".notify.windows.com") {
		return true
	}
	return false
}

// IsPublicRoutableIP returns true only for globally routable unicast IPs.
func IsPublicRoutableIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	if addr.IsPrivate() ||
		addr.IsLoopback() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() ||
		addr.IsInterfaceLocalMulticast() {
		return false
	}
	if addr.Is4() {
		if cgnatPrefix.Contains(addr) ||
			benchPrefix.Contains(addr) ||
			docV4A.Contains(addr) ||
			docV4B.Contains(addr) ||
			docV4C.Contains(addr) {
			return false
		}
		b := addr.As4()
		// 0.0.0.0/8, 240.0.0.0/4 (reserved & broadcast)
		if b[0] == 0 || b[0] >= 240 {
			return false
		}
	} else {
		if docV6.Contains(addr) {
			return false
		}
	}
	return true
}

// NewSafePushHTTPClient returns an HTTP client immune to SSRF and DNS rebinding.
func NewSafePushHTTPClient() *http.Client {
	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	}

	transport := &http.Transport{
		Proxy: nil, // Never follow unexpected proxy env vars for push endpoints
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if port != "443" {
				return nil, fmt.Errorf("%w: port %s denied", ErrInvalidPushEndpoint, port)
			}
			hostLower := strings.ToLower(strings.TrimSuffix(host, "."))
			if !isAllowedPushHost(hostLower) {
				return nil, fmt.Errorf("%w: host %s denied", ErrInvalidPushEndpoint, hostLower)
			}

			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", hostLower)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, errors.New("dns resolution returned no addresses")
			}

			var safeV4, safeV6 []netip.Addr
			for _, ip := range ips {
				if !IsPublicRoutableIP(ip) {
					return nil, fmt.Errorf("%w: %s", ErrBlockedIPAddress, ip.String())
				}
				uip := ip.Unmap()
				if uip.Is4() {
					safeV4 = append(safeV4, uip)
				} else {
					safeV6 = append(safeV6, uip)
				}
			}
			safeIPs := append(safeV4, safeV6...)

			var lastErr error
			for _, ip := range safeIPs {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 8 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   4,
		ForceAttemptHTTP2:     true,
	}

	return &http.Client{
		Transport: transport,
		Timeout:   10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("redirects are disabled for web push requests")
		},
	}
}
