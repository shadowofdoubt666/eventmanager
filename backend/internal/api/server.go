package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shadowofdoubt666/eventmanager/internal/auth"
	"github.com/shadowofdoubt666/eventmanager/internal/config"
	"github.com/shadowofdoubt666/eventmanager/internal/db"
	"github.com/shadowofdoubt666/eventmanager/internal/push"
	"github.com/shadowofdoubt666/eventmanager/internal/security"
	"github.com/shadowofdoubt666/eventmanager/internal/web"
)

const (
	sessionCookieName = "em_session"
	oauthCookieName   = "em_oauth"
	sessionTTL        = 30 * 24 * time.Hour
	maxJSONBodyBytes  = 16 * 1024
)

type Server struct {
	cfg           *config.Config
	store         *db.Store
	oidc          *auth.GoogleOIDC
	pushSvc       *push.Service
	webHandler    *web.Handler
	ipExtractor   *security.IPExtractor
	authIPLimit   *security.RateLimiter
	readIPLimit   *security.RateLimiter
	writeIPLimit  *security.RateLimiter
	readUserLim   *security.RateLimiter
	writeUserLim  *security.RateLimiter
	pushTestLim   *security.RateLimiter
	logger        *slog.Logger
	handler       http.Handler
}

type authContext struct {
	session    *db.Session
	user       *db.User
	token      string
	isAPIToken bool
}

type ctxKey string

const authCtxKey ctxKey = "auth"

func NewServer(
	cfg *config.Config,
	store *db.Store,
	oidcClient *auth.GoogleOIDC,
	pushSvc *push.Service,
	logger *slog.Logger,
) *Server {
	if logger == nil {
		logger = slog.Default()
	}

	s := &Server{
		cfg:          cfg,
		store:        store,
		oidc:         oidcClient,
		pushSvc:      pushSvc,
		webHandler:   web.NewHandler(cfg.BasePath),
		ipExtractor:  security.NewIPExtractor(cfg.TrustedProxies, cfg.TrustCFHeader),
		authIPLimit:  security.NewRateLimiter(10, 5, 10000),
		readIPLimit:  security.NewRateLimiter(120, 30, 10000),
		writeIPLimit: security.NewRateLimiter(60, 15, 10000),
		readUserLim:  security.NewRateLimiter(60, 20, 10000),
		writeUserLim: security.NewRateLimiter(30, 10, 10000),
		pushTestLim:  security.NewRateLimiter(2, 1, 10000), // 1 req / 30s
		logger:       logger,
	}

	mux := http.NewServeMux()

	// Health & PWA metadata
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /manifest.webmanifest", s.webHandler.ServeManifest)
	mux.HandleFunc("GET /sw.js", s.webHandler.ServeSW)

	// Google OIDC auth
	mux.HandleFunc("GET /auth/google/start", s.handleGoogleStart)
	mux.HandleFunc("GET /auth/google/callback", s.handleGoogleCallback)

	// Authenticated API
	mux.HandleFunc("GET /api/me", s.requireAuth(false, true, s.handleMe))
	mux.HandleFunc("PATCH /api/me/timezone", s.requireAuth(true, false, s.handleUpdateTimezone))
	mux.HandleFunc("POST /api/auth/logout", s.requireAuth(true, false, s.handleLogout))
	mux.HandleFunc("POST /api/auth/logout-all", s.requireAuth(true, false, s.handleLogoutAll))
	mux.HandleFunc("DELETE /api/me", s.requireAuth(true, false, s.handleDeleteAccount))

	mux.HandleFunc("GET /api/events", s.requireAuth(false, true, s.handleListEvents))
	mux.HandleFunc("POST /api/events", s.requireAuth(true, true, s.handleCreateEvent))
	mux.HandleFunc("PATCH /api/events/{id}", s.requireAuth(true, true, s.handleUpdateEvent))
	mux.HandleFunc("DELETE /api/events/past", s.requireAuth(true, true, s.handleDeletePastEvents))
	mux.HandleFunc("DELETE /api/events/{id}", s.requireAuth(true, true, s.handleDeleteEvent))

	mux.HandleFunc("POST /api/push/subscribe", s.requireAuth(true, false, s.handlePushSubscribe))
	mux.HandleFunc("POST /api/push/unsubscribe", s.requireAuth(true, false, s.handlePushUnsubscribe))
	mux.HandleFunc("POST /api/push/test", s.requireAuth(true, false, s.handlePushTest))

	// Reject any other /api/* cleanly as JSON 404
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})

	// Static SPA fallback
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.webHandler.ServeSPA(w, r)
	})

	var h http.Handler = mux
	h = s.stripBasePathMiddleware(h)
	h = security.SecurityHeaders(security.HeaderPolicy{
		PublicHTTPS:   cfg.PublicHTTPS,
		AllowCDNFonts: cfg.AllowCDNFonts,
	}, h)
	h = s.accessLogMiddleware(h)
	h = security.ConcurrencyLimit(128, h)

	s.handler = h
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func (s *Server) stripBasePathMiddleware(next http.Handler) http.Handler {
	if s.cfg.BasePath == "" {
		return next
	}
	prefix := s.cfg.BasePath
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == prefix {
			http.Redirect(w, r, prefix+"/", http.StatusPermanentRedirect)
			return
		}
		if strings.HasPrefix(r.URL.Path, prefix+"/") {
			r2 := r.Clone(r.Context())
			r2.URL.Path = strings.TrimPrefix(r.URL.Path, prefix)
			next.ServeHTTP(w, r2)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

func (s *Server) accessLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		sr := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sr, r)
		s.logger.Info("http",
			"method", r.Method,
			"path", r.URL.Path,
			"status", sr.status,
			"ip", s.ipExtractor.ClientIP(r),
			"ms", time.Since(start).Milliseconds(),
		)
	})
}

func parseBearerToken(r *http.Request) (string, bool) {
	hdr := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(hdr) < 8 || !strings.EqualFold(hdr[:7], "Bearer ") {
		return "", false
	}
	tok := strings.TrimSpace(hdr[7:])
	if tok == "" {
		return "", false
	}
	return tok, true
}

func (s *Server) requireAuth(mutating, allowAPIToken bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ip := s.ipExtractor.ClientIP(r)

		if mutating {
			if !s.writeIPLimit.Allow(ip) {
				writeRateLimited(w)
				return
			}
		} else {
			if !s.readIPLimit.Allow(ip) {
				writeRateLimited(w)
				return
			}
		}

		if bearer, hasBearer := parseBearerToken(r); hasBearer {
			if !allowAPIToken {
				writeError(w, http.StatusForbidden, "bearer token not permitted on this endpoint")
				return
			}
			if len(s.cfg.APIToken) == 0 || subtle.ConstantTimeCompare([]byte(bearer), s.cfg.APIToken) != 1 {
				writeError(w, http.StatusUnauthorized, "invalid api token")
				return
			}
			user, err := s.store.GetUserByEmail(r.Context(), s.cfg.APITokenUserEmail)
			if err != nil {
				writeError(w, http.StatusUnauthorized, "api token user not found")
				return
			}
			if mutating {
				if !s.writeUserLim.Allow(user.ID) {
					writeRateLimited(w)
					return
				}
			} else {
				if !s.readUserLim.Allow(user.ID) {
					writeRateLimited(w)
					return
				}
			}
			ctx := context.WithValue(r.Context(), authCtxKey, &authContext{
				user:       user,
				isAPIToken: true,
			})
			next(w, r.WithContext(ctx))
			return
		}

		c, err := r.Cookie(sessionCookieName)
		if err != nil || strings.TrimSpace(c.Value) == "" {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}

		sess, user, err := s.store.GetSessionWithUser(r.Context(), c.Value)
		if err != nil {
			s.clearCookie(w, sessionCookieName)
			writeError(w, http.StatusUnauthorized, "session expired")
			return
		}

		if mutating {
			if !security.VerifyCSRF(r, s.cfg.PublicOrigin, sess.CSRFToken) {
				writeError(w, http.StatusForbidden, "csrf validation failed")
				return
			}
			if !s.writeUserLim.Allow(user.ID) {
				writeRateLimited(w)
				return
			}
		} else {
			if !s.readUserLim.Allow(user.ID) {
				writeRateLimited(w)
				return
			}
		}

		// Touch session at most once every 10 minutes to minimize write contention.
		if time.Now().Unix()-sess.LastSeenAt > 600 {
			s.store.TouchSession(r.Context(), sess.IDHash)
		}

		ctx := context.WithValue(r.Context(), authCtxKey, &authContext{
			session: sess,
			user:    user,
			token:   c.Value,
		})
		next(w, r.WithContext(ctx))
	}
}

func getAuth(r *http.Request) *authContext {
	return r.Context().Value(authCtxKey).(*authContext)
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if err := s.store.Ping(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "degraded"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleGoogleStart(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.authIPLimit.Allow(s.ipExtractor.ClientIP(r)) {
		writeRateLimited(w)
		return
	}
	if s.oidc == nil || !s.cfg.IsGoogleConfigured() {
		http.Redirect(w, r, s.appRoot()+"?auth_error=not_configured", http.StatusSeeOther)
		return
	}

	authURL, sealedState, err := s.oidc.StartAuth()
	if err != nil {
		s.logger.Error("oauth start failed", "err", err)
		http.Redirect(w, r, s.appRoot()+"?auth_error=oauth_failed", http.StatusSeeOther)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     oauthCookieName,
		Value:    sealedState,
		Path:     s.cfg.CookiePath(),
		MaxAge:   600,
		HttpOnly: true,
		Secure:   s.cfg.PublicHTTPS,
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, authURL, http.StatusFound)
}

func (s *Server) handleGoogleCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.authIPLimit.Allow(s.ipExtractor.ClientIP(r)) {
		writeRateLimited(w)
		return
	}
	defer s.clearCookie(w, oauthCookieName)

	if s.oidc == nil || !s.cfg.IsGoogleConfigured() {
		http.Redirect(w, r, s.appRoot()+"?auth_error=not_configured", http.StatusSeeOther)
		return
	}

	if r.URL.Query().Get("error") != "" {
		http.Redirect(w, r, s.appRoot()+"?auth_error=cancelled", http.StatusSeeOther)
		return
	}

	code := strings.TrimSpace(r.URL.Query().Get("code"))
	gotState := strings.TrimSpace(r.URL.Query().Get("state"))
	if code == "" || gotState == "" {
		http.Redirect(w, r, s.appRoot()+"?auth_error=invalid_state", http.StatusSeeOther)
		return
	}

	c, err := r.Cookie(oauthCookieName)
	if err != nil {
		http.Redirect(w, r, s.appRoot()+"?auth_error=invalid_state", http.StatusSeeOther)
		return
	}
	st, err := s.oidc.OpenState(c.Value)
	if err != nil || subtle.ConstantTimeCompare([]byte(gotState), []byte(st.State)) != 1 {
		http.Redirect(w, r, s.appRoot()+"?auth_error=invalid_state", http.StatusSeeOther)
		return
	}

	ident, err := s.oidc.ExchangeAndVerify(r.Context(), code, st.Verifier, st.Nonce)
	if err != nil {
		s.logger.Warn("google oidc verification failed", "err", err)
		http.Redirect(w, r, s.appRoot()+"?auth_error=oauth_failed", http.StatusSeeOther)
		return
	}

	user, err := s.store.UpsertGoogleUser(
		r.Context(),
		ident.Sub, ident.Email, ident.Name, ident.AvatarURL,
		s.cfg.AllowRegistration,
		s.cfg.IsAdminEmail(ident.Email),
		s.cfg.MaxTotalUsers,
	)
	if err != nil {
		if errors.Is(err, db.ErrRegistrationClosed) {
			http.Redirect(w, r, s.appRoot()+"?auth_error=registration_closed", http.StatusSeeOther)
			return
		}
		if errors.Is(err, db.ErrUserLimitReached) {
			http.Redirect(w, r, s.appRoot()+"?auth_error=capacity_reached", http.StatusSeeOther)
			return
		}
		s.logger.Error("upsert google user failed", "err", err)
		http.Redirect(w, r, s.appRoot()+"?auth_error=server_error", http.StatusSeeOther)
		return
	}

	rawToken, _, err := s.store.CreateSession(r.Context(), user.ID, r.UserAgent(), sessionTTL, s.cfg.MaxSessPerUser)
	if err != nil {
		s.logger.Error("create session failed", "err", err)
		http.Redirect(w, r, s.appRoot()+"?auth_error=server_error", http.StatusSeeOther)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    rawToken,
		Path:     s.cfg.CookiePath(),
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		Secure:   s.cfg.PublicHTTPS,
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, s.appRoot(), http.StatusSeeOther)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	ac := getAuth(r)
	quotas, err := s.store.CountUserResources(r.Context(), ac.user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load account")
		return
	}
	csrfToken := ""
	if ac.session != nil {
		csrfToken = ac.session.CSRFToken
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":             ac.user,
		"csrf_token":       csrfToken,
		"vapid_public_key": s.cfg.VAPIDPublicKey,
		"push_enabled":     s.pushSvc != nil && s.pushSvc.Enabled(),
		"quotas": map[string]int{
			"events_count": quotas.EventsCount,
			"events_limit": s.cfg.MaxEventsPerUser,
			"push_count":   quotas.PushCount,
			"push_limit":   s.cfg.MaxPushPerUser,
		},
	})
}

func (s *Server) handleUpdateTimezone(w http.ResponseWriter, r *http.Request) {
	ac := getAuth(r)
	var body struct {
		Timezone string `json:"timezone"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	tz := strings.TrimSpace(body.Timezone)
	if tz == "" || len(tz) > 64 {
		writeError(w, http.StatusBadRequest, "invalid timezone")
		return
	}
	if _, err := time.LoadLocation(tz); err != nil {
		writeError(w, http.StatusBadRequest, "unknown IANA timezone")
		return
	}
	if err := s.store.UpdateUserTimezone(r.Context(), ac.user.ID, tz); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update timezone")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"timezone": tz})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	ac := getAuth(r)
	_ = s.store.DeleteSession(r.Context(), ac.token)
	s.clearCookie(w, sessionCookieName)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogoutAll(w http.ResponseWriter, r *http.Request) {
	ac := getAuth(r)
	_ = s.store.DeleteAllUserSessions(r.Context(), ac.user.ID)
	s.clearCookie(w, sessionCookieName)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	ac := getAuth(r)
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if err := decodeJSON(w, r, &body); err != nil || !body.Confirm {
		writeError(w, http.StatusBadRequest, "explicit confirmation required")
		return
	}
	if err := s.store.DeleteUser(r.Context(), ac.user.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete account")
		return
	}
	s.clearCookie(w, sessionCookieName)
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request) {
	ac := getAuth(r)
	_, _ = s.store.AdvanceDueRecurringEvents(r.Context(), time.Now().Unix())
	events, err := s.store.ListEvents(r.Context(), ac.user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load events")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

type eventPayload struct {
	Title             string `json:"title"`
	StartsAt          int64  `json:"starts_at"`
	ReminderOffsetMin *int   `json:"reminder_offset_min"`
	Recurrence        string `json:"recurrence"`
}

func validateEventPayload(p *eventPayload) (string, string, error) {
	title := strings.TrimSpace(p.Title)
	nRunes := utf8.RuneCountInString(title)
	if nRunes < 1 || nRunes > 140 {
		return "", "", errors.New("title must be 1 to 140 characters")
	}
	// Accept timestamps between year 2000 and year 2200.
	if p.StartsAt < 946684800 || p.StartsAt > 7258118400 {
		return "", "", errors.New("starts_at is out of supported range")
	}
	if p.ReminderOffsetMin != nil {
		switch *p.ReminderOffsetMin {
		case 0, 15, 60, 1440, 43200:
		default:
			return "", "", errors.New("reminder_offset_min must be null, 0, 15, 60, 1440, or 43200")
		}
	}
	recurrence := strings.TrimSpace(strings.ToLower(p.Recurrence))
	if recurrence == "" {
		recurrence = db.RecurrenceNone
	}
	if !db.ValidRecurrence(recurrence) {
		return "", "", errors.New("recurrence must be none, daily, weekly, monthly, or yearly")
	}
	return title, recurrence, nil
}

func (s *Server) handleCreateEvent(w http.ResponseWriter, r *http.Request) {
	ac := getAuth(r)
	var body eventPayload
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	title, recurrence, err := validateEventPayload(&body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ev, err := s.store.CreateEvent(r.Context(), ac.user.ID, title, body.StartsAt, body.ReminderOffsetMin, recurrence, s.cfg.MaxEventsPerUser)
	if errors.Is(err, db.ErrEventQuotaExceeded) {
		writeError(w, http.StatusForbidden, "event limit reached")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create event")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"event": ev})
}

func (s *Server) handleUpdateEvent(w http.ResponseWriter, r *http.Request) {
	ac := getAuth(r)
	id := strings.TrimSpace(r.PathValue("id"))
	if len(id) < 8 || len(id) > 64 {
		writeError(w, http.StatusBadRequest, "invalid event id")
		return
	}
	var body eventPayload
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	title, recurrence, err := validateEventPayload(&body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ev, err := s.store.UpdateEvent(r.Context(), ac.user.ID, id, title, body.StartsAt, body.ReminderOffsetMin, recurrence)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "event not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update event")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"event": ev})
}

func (s *Server) handleDeleteEvent(w http.ResponseWriter, r *http.Request) {
	ac := getAuth(r)
	id := strings.TrimSpace(r.PathValue("id"))
	if len(id) < 8 || len(id) > 64 {
		writeError(w, http.StatusBadRequest, "invalid event id")
		return
	}
	err := s.store.DeleteEvent(r.Context(), ac.user.ID, id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "event not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete event")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleDeletePastEvents(w http.ResponseWriter, r *http.Request) {
	ac := getAuth(r)
	n, err := s.store.DeletePastEvents(r.Context(), ac.user.ID, time.Now().Unix())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to clear past events")
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"deleted": n})
}

func (s *Server) handlePushSubscribe(w http.ResponseWriter, r *http.Request) {
	ac := getAuth(r)
	if s.pushSvc == nil || !s.pushSvc.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "web push is not configured")
		return
	}

	var body struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	endpoint := strings.TrimSpace(body.Endpoint)
	if _, err := security.ValidatePushEndpoint(endpoint); err != nil {
		writeError(w, http.StatusBadRequest, "unsupported push endpoint")
		return
	}
	p256dh := strings.TrimSpace(body.Keys.P256dh)
	authKey := strings.TrimSpace(body.Keys.Auth)
	if len(p256dh) < 16 || len(p256dh) > 256 || len(authKey) < 8 || len(authKey) > 128 {
		writeError(w, http.StatusBadRequest, "invalid push keys")
		return
	}

	_, err := s.store.UpsertPushSubscription(
		r.Context(), ac.user.ID, endpoint, p256dh, authKey, r.UserAgent(), s.cfg.MaxPushPerUser,
	)
	if errors.Is(err, db.ErrPushQuotaExceeded) {
		writeError(w, http.StatusForbidden, "device notification limit reached")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save push subscription")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"subscribed": true})
}

func (s *Server) handlePushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	ac := getAuth(r)
	var body struct {
		Endpoint string `json:"endpoint"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	endpoint := strings.TrimSpace(body.Endpoint)
	if endpoint == "" || len(endpoint) > 2048 {
		writeError(w, http.StatusBadRequest, "invalid endpoint")
		return
	}
	if err := s.store.DeletePushSubscription(r.Context(), ac.user.ID, endpoint); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to remove subscription")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"subscribed": false})
}

func (s *Server) handlePushTest(w http.ResponseWriter, r *http.Request) {
	ac := getAuth(r)
	if !s.pushTestLim.Allow(ac.user.ID) {
		writeRateLimited(w)
		return
	}
	delivered, err := s.pushSvc.SendTest(r.Context(), ac.user.ID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "no active device subscriptions")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "push delivery unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"delivered": delivered})
}

func (s *Server) appRoot() string {
	if s.cfg.BasePath == "" {
		return "/"
	}
	return s.cfg.BasePath + "/"
}

func (s *Server) clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     s.cfg.CookiePath(),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.cfg.PublicHTTPS,
		SameSite: http.SameSiteLaxMode,
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if ct != "" && !strings.HasPrefix(ct, "application/json") {
		return errors.New("content-type must be application/json")
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return errors.New("invalid JSON payload")
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("unexpected trailing JSON data")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeRateLimited(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "10")
	writeError(w, http.StatusTooManyRequests, "too many requests")
}
