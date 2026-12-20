package security

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

type HeaderPolicy struct {
	PublicHTTPS   bool
	AllowCDNFonts bool
}

// SecurityHeaders attaches strict OWASP defense-in-depth HTTP headers to every response.
func SecurityHeaders(policy HeaderPolicy, next http.Handler) http.Handler {
	fontSrc := "'self'"
	if policy.AllowCDNFonts {
		fontSrc = "'self' https://cdn.jsdelivr.net"
	}
	csp := strings.Join([]string{
		"default-src 'self'",
		"script-src 'self'",
		"style-src 'self'",
		"img-src 'self' https://*.googleusercontent.com data:",
		"font-src " + fontSrc,
		"connect-src 'self'",
		"manifest-src 'self'",
		"worker-src 'self'",
		"object-src 'none'",
		"frame-ancestors 'none'",
		"base-uri 'self'",
		"form-action 'self' https://accounts.google.com",
	}, "; ")

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=(), interest-cohort=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if policy.PublicHTTPS {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

// VerifyCSRF validates Sec-Fetch-Site, Origin, and session-bound X-CSRF-Token on state-changing API calls.
func VerifyCSRF(r *http.Request, expectedOrigin, sessionCSRF string) bool {
	if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs != "" {
		if sfs != "same-origin" {
			return false
		}
	}

	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		if !strings.EqualFold(origin, expectedOrigin) {
			return false
		}
	}

	got := strings.TrimSpace(r.Header.Get("X-CSRF-Token"))
	if len(got) == 0 || len(sessionCSRF) == 0 || len(got) != len(sessionCSRF) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(sessionCSRF)) == 1
}
