package security

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"testing"
	"time"
)

func TestValidatePushEndpoint(t *testing.T) {
	valid := []string{
		"https://fcm.googleapis.com/fcm/send/c1234567890abcdef",
		"https://web.push.apple.com/QABCD1234567890",
		"https://updates.push.services.mozilla.com/wpush/v2/gAAAAAB",
		"https://wns2-bl2p.notify.windows.com/w/?token=abc123",
	}
	for _, u := range valid {
		if _, err := ValidatePushEndpoint(u); err != nil {
			t.Errorf("expected valid push endpoint %q, got err: %v", u, err)
		}
	}

	invalid := []string{
		"http://fcm.googleapis.com/fcm/send/abc",
		"https://fcm.googleapis.com:8443/fcm/send/abc",
		"https://127.0.0.1/admin",
		"https://192.168.1.10:8080/admin",
		"https://172.16.0.10/api",
		"https://169.254.169.254/latest/meta-data/",
		"https://evil.example.com/push",
		"https://fcm.googleapis.com.evil.com/push",
		"https://user:pass@fcm.googleapis.com/push",
	}
	for _, u := range invalid {
		if _, err := ValidatePushEndpoint(u); err == nil {
			t.Errorf("expected invalid push endpoint %q to be rejected", u)
		}
	}
}

func TestIsPublicRoutableIP(t *testing.T) {
	blocked := []string{
		"127.0.0.1",
		"10.0.0.1",
		"172.16.0.1",
		"172.20.0.10",
		"192.168.1.10",
		"169.254.169.254",
		"100.64.0.1",
		"198.18.0.1",
		"0.0.0.0",
		"255.255.255.255",
		"::1",
		"::ffff:127.0.0.1",
		"::ffff:192.168.1.1",
		"fe80::1",
		"fc00::1",
	}
	for _, raw := range blocked {
		ip := netip.MustParseAddr(raw)
		if IsPublicRoutableIP(ip) {
			t.Errorf("expected IP %s to be blocked", raw)
		}
	}

	allowed := []string{"1.1.1.1", "8.8.8.8", "142.250.72.238", "2606:4700:4700::1111"}
	for _, raw := range allowed {
		ip := netip.MustParseAddr(raw)
		if !IsPublicRoutableIP(ip) {
			t.Errorf("expected public IP %s to be allowed", raw)
		}
	}
}

func TestIPExtractorSpoofingProtection(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("172.20.0.5/32")}
	ext := NewIPExtractor(trusted, false)

	// Untrusted peer attempting to spoof X-Real-IP / X-Forwarded-For
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.9:54321"
	req.Header.Set("X-Real-IP", "1.2.3.4")
	req.Header.Set("X-Forwarded-For", "1.2.3.4")
	if got := ext.ClientIP(req); got != "203.0.113.9" {
		t.Fatalf("expected peer IP 203.0.113.9 on untrusted proxy, got %s", got)
	}

	// Trusted proxy setting X-Real-IP
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "172.20.0.5:44321"
	req2.Header.Set("X-Real-IP", "198.51.100.42")
	if got := ext.ClientIP(req2); got != "198.51.100.42" {
		t.Fatalf("expected X-Real-IP 198.51.100.42, got %s", got)
	}

	// Trusted proxy with X-Forwarded-For chain (attacker prepended spoofed IP on the left)
	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3.RemoteAddr = "172.20.0.5:44321"
	req3.Header.Set("X-Forwarded-For", "9.9.9.9, 198.51.100.77, 172.20.0.5")
	if got := ext.ClientIP(req3); got != "198.51.100.77" {
		t.Fatalf("expected rightmost untrusted XFF hop 198.51.100.77, got %s", got)
	}
}

func TestRateLimiterBurstRefillAndBoundedMemory(t *testing.T) {
	now := time.Unix(1700000000, 0)
	rl := NewRateLimiter(60, 3, 64)
	rl.now = func() time.Time { return now }

	for i := 0; i < 3; i++ {
		if !rl.Allow("1.2.3.4") {
			t.Fatalf("expected request %d within burst to be allowed", i)
		}
	}
	if rl.Allow("1.2.3.4") {
		t.Fatalf("expected 4th request to be rate-limited")
	}

	now = now.Add(1 * time.Second)
	if !rl.Allow("1.2.3.4") {
		t.Fatalf("expected token refill after 1s")
	}

	// Spray 250 unique IPs; table size must never exceed maxEntries (64)
	for i := 0; i < 250; i++ {
		rl.Allow("ip-" + strconv.Itoa(i))
	}
	if rl.Len() > 64 {
		t.Fatalf("expected bounded LRU length <= 64, got %d", rl.Len())
	}
}

func TestVerifyCSRF(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/events", nil)
	req.Header.Set("Origin", "https://example.com")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("X-CSRF-Token", "secret-token-123")
	if !VerifyCSRF(req, "https://example.com", "secret-token-123") {
		t.Fatal("expected valid CSRF request to pass")
	}

	reqBadOrigin := httptest.NewRequest(http.MethodPost, "/api/events", nil)
	reqBadOrigin.Header.Set("Origin", "https://evil.example.com")
	reqBadOrigin.Header.Set("X-CSRF-Token", "secret-token-123")
	if VerifyCSRF(reqBadOrigin, "https://example.com", "secret-token-123") {
		t.Fatal("expected mismatched Origin to fail")
	}

	reqCrossSite := httptest.NewRequest(http.MethodPost, "/api/events", nil)
	reqCrossSite.Header.Set("Sec-Fetch-Site", "cross-site")
	reqCrossSite.Header.Set("X-CSRF-Token", "secret-token-123")
	if VerifyCSRF(reqCrossSite, "https://example.com", "secret-token-123") {
		t.Fatal("expected cross-site Sec-Fetch-Site to fail")
	}

	reqBadToken := httptest.NewRequest(http.MethodPost, "/api/events", nil)
	reqBadToken.Header.Set("Origin", "https://example.com")
	reqBadToken.Header.Set("X-CSRF-Token", "wrong")
	if VerifyCSRF(reqBadToken, "https://example.com", "secret-token-123") {
		t.Fatal("expected wrong CSRF token to fail")
	}
}
