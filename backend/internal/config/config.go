package config

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	ListenAddr       string
	BasePath         string // "" or "/eventmanager" (no trailing slash)
	PublicURL        string // e.g. "https://example.com/eventmanager" (no trailing slash)
	PublicOrigin     string // e.g. "https://example.com"
	PublicHTTPS      bool
	TrustedProxies   []netip.Prefix
	TrustCFHeader    bool
	DBPath           string
	DBMaxSizeMB      int
	SessionSecret    []byte
	GoogleClientID   string
	GoogleSecret     string
	AllowRegistration bool
	AdminEmails      map[string]struct{}
	VAPIDPublicKey   string
	VAPIDPrivateKey  string
	VAPIDSubject     string
	MaxEventsPerUser int
	MaxPushPerUser   int
	MaxSessPerUser   int
	MaxTotalUsers     int
	AllowCDNFonts     bool
	APIToken          []byte
	APITokenUserEmail string
}

func Load() (*Config, error) {
	cfg := &Config{
		ListenAddr:        envOr("APP_LISTEN_ADDR", ":8080"),
		DBPath:            envOr("DB_PATH", "/data/events.db"),
		DBMaxSizeMB:       envInt("DB_MAX_SIZE_MB", 256, 16, 4096),
		GoogleClientID:    strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_ID")),
		GoogleSecret:      strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_SECRET")),
		AllowRegistration: envBool("ALLOW_REGISTRATION", true),
		AdminEmails:       make(map[string]struct{}),
		VAPIDPublicKey:    strings.TrimSpace(os.Getenv("VAPID_PUBLIC_KEY")),
		VAPIDPrivateKey:   strings.TrimSpace(os.Getenv("VAPID_PRIVATE_KEY")),
		VAPIDSubject:      strings.TrimSpace(os.Getenv("VAPID_SUBJECT")),
		MaxEventsPerUser:  envInt("MAX_EVENTS_PER_USER", 300, 1, 10000),
		MaxPushPerUser:    envInt("MAX_PUSH_SUBS_PER_USER", 5, 1, 50),
		MaxSessPerUser:    envInt("MAX_SESSIONS_PER_USER", 10, 1, 100),
		MaxTotalUsers:     envInt("MAX_TOTAL_USERS", 5000, 1, 1000000),
		TrustCFHeader:     envBool("TRUST_CF_HEADER", false),
		AllowCDNFonts:     envBool("ALLOW_CDN_FONTS", true),
	}

	rawBase := strings.TrimSpace(os.Getenv("APP_BASE_PATH"))
	if rawBase != "" && rawBase != "/" {
		rawBase = "/" + strings.Trim(rawBase, "/")
		if strings.ContainsAny(rawBase, " \t\r\n?#'\"<>") {
			return nil, fmt.Errorf("invalid APP_BASE_PATH: %q", rawBase)
		}
		cfg.BasePath = rawBase
	}

	rawPub := strings.TrimRight(strings.TrimSpace(envOr("APP_PUBLIC_URL", "http://localhost:8080")), "/")
	u, err := url.Parse(rawPub)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid APP_PUBLIC_URL: %q", rawPub)
	}
	cfg.PublicURL = rawPub
	cfg.PublicOrigin = u.Scheme + "://" + u.Host
	cfg.PublicHTTPS = u.Scheme == "https"

	proxiesRaw := strings.TrimSpace(os.Getenv("TRUSTED_PROXIES"))
	if proxiesRaw != "" {
		for _, item := range strings.Split(proxiesRaw, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			if !strings.Contains(item, "/") {
				addr, err := netip.ParseAddr(item)
				if err != nil {
					return nil, fmt.Errorf("invalid TRUSTED_PROXIES entry %q: %w", item, err)
				}
				bits := 32
				if addr.Is6() {
					bits = 128
				}
				cfg.TrustedProxies = append(cfg.TrustedProxies, netip.PrefixFrom(addr, bits))
			} else {
				pfx, err := netip.ParsePrefix(item)
				if err != nil {
					return nil, fmt.Errorf("invalid TRUSTED_PROXIES CIDR %q: %w", item, err)
				}
				cfg.TrustedProxies = append(cfg.TrustedProxies, pfx.Masked())
			}
		}
	}

	for _, e := range strings.Split(os.Getenv("ADMIN_EMAILS"), ",") {
		e = strings.ToLower(strings.TrimSpace(e))
		if e != "" {
			cfg.AdminEmails[e] = struct{}{}
		}
	}

	secretRaw := strings.TrimSpace(os.Getenv("SESSION_SECRET"))
	if secretRaw == "" {
		buf := make([]byte, 32)
		if _, err := rand.Read(buf); err != nil {
			return nil, fmt.Errorf("generate ephemeral session secret: %w", err)
		}
		cfg.SessionSecret = buf
	} else {
		if decoded, err := hex.DecodeString(secretRaw); err == nil && len(decoded) >= 32 {
			cfg.SessionSecret = decoded
		} else if len(secretRaw) >= 32 {
			cfg.SessionSecret = []byte(secretRaw)
		} else {
			return nil, fmt.Errorf("SESSION_SECRET must be at least 32 bytes (64 hex chars)")
		}
	}

	apiTokenRaw := strings.TrimSpace(os.Getenv("API_TOKEN"))
	apiTokenEmail := strings.ToLower(strings.TrimSpace(os.Getenv("API_TOKEN_USER_EMAIL")))
	if apiTokenRaw != "" {
		if len(apiTokenRaw) < 32 {
			return nil, fmt.Errorf("API_TOKEN must be at least 32 characters")
		}
		if secretRaw != "" && subtle.ConstantTimeCompare([]byte(apiTokenRaw), []byte(secretRaw)) == 1 {
			return nil, fmt.Errorf("API_TOKEN must be distinct from SESSION_SECRET")
		}
		if apiTokenEmail == "" {
			return nil, fmt.Errorf("API_TOKEN_USER_EMAIL is required when API_TOKEN is set")
		}
		cfg.APIToken = []byte(apiTokenRaw)
		cfg.APITokenUserEmail = apiTokenEmail
	}

	return cfg, nil
}

func (c *Config) CookiePath() string {
	if c.BasePath == "" {
		return "/"
	}
	return c.BasePath + "/"
}

func (c *Config) GoogleRedirectURI() string {
	return c.PublicURL + "/auth/google/callback"
}

func (c *Config) IsGoogleConfigured() bool {
	return c.GoogleClientID != "" && c.GoogleSecret != ""
}

func (c *Config) IsVAPIDConfigured() bool {
	return c.VAPIDPublicKey != "" && c.VAPIDPrivateKey != "" && c.VAPIDSubject != ""
}

func (c *Config) IsAdminEmail(email string) bool {
	_, ok := c.AdminEmails[strings.ToLower(strings.TrimSpace(email))]
	return ok
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func envInt(key string, fallback, minVal, maxVal int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	if n < minVal {
		return minVal
	}
	if n > maxVal {
		return maxVal
	}
	return n
}
