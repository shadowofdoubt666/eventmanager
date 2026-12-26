package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/shadowofdoubt666/eventmanager/internal/config"
	"github.com/shadowofdoubt666/eventmanager/internal/db"
	"github.com/shadowofdoubt666/eventmanager/internal/push"
)

type noopSender struct{}

func (noopSender) Send(context.Context, db.PushSubscription, []byte) (int, error) {
	return http.StatusCreated, nil
}

func newTestServer(t *testing.T) (*Server, *db.Store) {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "api.db"), 64)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	cfg := &config.Config{
		ListenAddr:        ":8080",
		BasePath:          "/eventmanager",
		PublicURL:         "https://example.com/eventmanager",
		PublicOrigin:      "https://example.com",
		PublicHTTPS:       true,
		SessionSecret:     []byte("0123456789abcdef0123456789abcdef"),
		AllowRegistration: true,
		MaxEventsPerUser:  300,
		MaxPushPerUser:    2,
		MaxSessPerUser:    5,
		MaxTotalUsers:     100,
		VAPIDPublicKey:    "test-pub",
		AllowCDNFonts:     true,
	}
	pushSvc := push.NewService(store, noopSender{}, cfg.BasePath, nil)
	srv := NewServer(cfg, store, nil, pushSvc, nil)
	return srv, store
}

func createAuthedUser(t *testing.T, store *db.Store, sub, email string) (token, csrf string) {
	t.Helper()
	ctx := context.Background()
	u, err := store.UpsertGoogleUser(ctx, sub, email, "Test", "", true, false, 100)
	if err != nil {
		t.Fatalf("upsert user: %v", err)
	}
	raw, sess, err := store.CreateSession(ctx, u.ID, "test-agent", time.Hour, 5)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	return raw, sess.CSRFToken
}

func TestSecurityHeadersHealthAndSubpath(t *testing.T) {
	srv, _ := newTestServer(t)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/eventmanager/healthz", nil)
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on subpath /eventmanager/healthz, got %d", rec.Code)
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing X-Frame-Options: DENY")
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing X-Content-Type-Options: nosniff")
	}
	if rec.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("missing CSP header")
	}
}

func TestEventsCRUDCSRFIDORAndPastClear(t *testing.T) {
	srv, store := newTestServer(t)
	tokA, csrfA := createAuthedUser(t, store, "sub-a", "a@example.com")
	tokB, csrfB := createAuthedUser(t, store, "sub-b", "b@example.com")

	// Unauthenticated request -> 401
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/events", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", rec.Code)
	}

	future := time.Now().Add(2 * time.Hour).Unix()
	past := time.Now().Add(-2 * time.Hour).Unix()

	// Missing CSRF token -> 403
	body := `{"title":"No CSRF","starts_at":` + jsonInt(future) + `,"reminder_offset_min":15}`
	reqNoCSRF := httptest.NewRequest(http.MethodPost, "/api/events", bytes.NewBufferString(body))
	reqNoCSRF.Header.Set("Content-Type", "application/json")
	reqNoCSRF.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tokA})
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, reqNoCSRF)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF token, got %d", rec.Code)
	}

	// Create future event as User A
	doAuthed := func(method, path, tok, csrf, payload string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(payload))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://example.com")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		if csrf != "" {
			r.Header.Set("X-CSRF-Token", csrf)
		}
		r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
		rr := httptest.NewRecorder()
		srv.ServeHTTP(rr, r)
		return rr
	}

	rr := doAuthed(http.MethodPost, "/api/events", tokA, csrfA, body)
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201 create event, got %d: %s", rr.Code, rr.Body.String())
	}
	var created struct {
		Event db.Event `json:"event"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &created)
	if created.Event.ID == "" {
		t.Fatal("expected non-empty event ID")
	}

	// Also create a past event as User A
	pastBody := `{"title":"Old Event","starts_at":` + jsonInt(past) + `,"reminder_offset_min":null}`
	if rr2 := doAuthed(http.MethodPost, "/api/events", tokA, csrfA, pastBody); rr2.Code != http.StatusCreated {
		t.Fatalf("expected 201 past event, got %d", rr2.Code)
	}

	// IDOR check: User B tries to edit and delete User A's event -> 404
	rrIDOR := doAuthed(http.MethodPatch, "/api/events/"+created.Event.ID, tokB, csrfB, `{"title":"Hijack","starts_at":`+jsonInt(future)+`,"reminder_offset_min":null}`)
	if rrIDOR.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on cross-user PATCH, got %d", rrIDOR.Code)
	}
	rrIDORDel := doAuthed(http.MethodDelete, "/api/events/"+created.Event.ID, tokB, csrfB, "")
	if rrIDORDel.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on cross-user DELETE, got %d", rrIDORDel.Code)
	}

	// Clear past events as User A
	rrClear := doAuthed(http.MethodDelete, "/api/events/past", tokA, csrfA, "")
	if rrClear.Code != http.StatusOK {
		t.Fatalf("expected 200 on clear past, got %d", rrClear.Code)
	}
	rrList := doAuthed(http.MethodGet, "/api/events", tokA, "", "")
	var listed struct {
		Events []db.Event `json:"events"`
	}
	_ = json.Unmarshal(rrList.Body.Bytes(), &listed)
	if len(listed.Events) != 1 || listed.Events[0].ID != created.Event.ID {
		t.Fatalf("expected only future event remaining, got %+v", listed.Events)
	}

	// Push subscribe SSRF rejection vs valid endpoint
	rrSSRF := doAuthed(http.MethodPost, "/api/push/subscribe", tokA, csrfA, `{"endpoint":"https://192.168.1.10/admin","keys":{"p256dh":"12345678901234567890","auth":"1234567890"}}`)
	if rrSSRF.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on SSRF push endpoint, got %d", rrSSRF.Code)
	}
	rrSub := doAuthed(http.MethodPost, "/api/push/subscribe", tokA, csrfA, `{"endpoint":"https://fcm.googleapis.com/fcm/send/device1","keys":{"p256dh":"12345678901234567890","auth":"1234567890"}}`)
	if rrSub.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid push endpoint, got %d: %s", rrSub.Code, rrSub.Body.String())
	}

	// Delete account cascades and invalidates session
	rrDelAcc := doAuthed(http.MethodDelete, "/api/me", tokA, csrfA, `{"confirm":true}`)
	if rrDelAcc.Code != http.StatusOK {
		t.Fatalf("expected 200 on delete account, got %d", rrDelAcc.Code)
	}
	rrAfter := doAuthed(http.MethodGet, "/api/me", tokA, "", "")
	if rrAfter.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after account deletion, got %d", rrAfter.Code)
	}
}

func TestAPITokenAuthAndRestrictions(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "token.db"), 64)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	tokenVal := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cfg := &config.Config{
		ListenAddr:        ":8080",
		BasePath:          "/eventmanager",
		PublicURL:         "https://example.com/eventmanager",
		PublicOrigin:      "https://example.com",
		PublicHTTPS:       true,
		SessionSecret:     []byte("fedcba9876543210fedcba9876543210"),
		AllowRegistration: true,
		MaxEventsPerUser:  300,
		MaxPushPerUser:    2,
		MaxSessPerUser:    5,
		MaxTotalUsers:     100,
		APIToken:          []byte(tokenVal),
		APITokenUserEmail: "owner@example.com",
	}
	srv := NewServer(cfg, store, nil, push.NewService(store, noopSender{}, cfg.BasePath, nil), nil)

	doBearer := func(method, path, tok, payload string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(payload))
		if payload != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if tok != "" {
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		rr := httptest.NewRecorder()
		srv.ServeHTTP(rr, r)
		return rr
	}

	// Valid token before user exists -> 401
	if rr := doBearer(http.MethodGet, "/api/events", tokenVal, ""); rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 before user exists, got %d", rr.Code)
	}

	// Create user matching APITokenUserEmail
	_, _ = createAuthedUser(t, store, "sub-owner", "owner@example.com")

	// Wrong token -> 401
	if rr := doBearer(http.MethodGet, "/api/events", "wrong-token-value-12345678901234567890", ""); rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong token, got %d", rr.Code)
	}

	// Valid token GET /api/me
	if rr := doBearer(http.MethodGet, "/api/me", tokenVal, ""); rr.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/me with bearer, got %d: %s", rr.Code, rr.Body.String())
	}

	// Valid token CRUD on events without cookies/CSRF
	future := time.Now().Add(3 * time.Hour).Unix()
	rrCreate := doBearer(http.MethodPost, "/api/events", tokenVal, `{"title":"Concert","starts_at":`+jsonInt(future)+`,"reminder_offset_min":60}`)
	if rrCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 create event via bearer, got %d: %s", rrCreate.Code, rrCreate.Body.String())
	}
	var created struct {
		Event db.Event `json:"event"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &created)

	rrPatch := doBearer(http.MethodPatch, "/api/events/"+created.Event.ID, tokenVal, `{"title":"Concert Updated","starts_at":`+jsonInt(future+3600)+`,"reminder_offset_min":43200}`)
	if rrPatch.Code != http.StatusOK {
		t.Fatalf("expected 200 patch event via bearer with 43200 offset, got %d: %s", rrPatch.Code, rrPatch.Body.String())
	}

	rrDel := doBearer(http.MethodDelete, "/api/events/"+created.Event.ID, tokenVal, "")
	if rrDel.Code != http.StatusOK {
		t.Fatalf("expected 200 delete event via bearer, got %d", rrDel.Code)
	}

	// Restricted endpoints must reject Bearer with 403
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodDelete, "/api/me", `{"confirm":true}`},
		{http.MethodPost, "/api/auth/logout", ""},
		{http.MethodPost, "/api/push/subscribe", `{"endpoint":"https://fcm.googleapis.com/fcm/send/x","keys":{"p256dh":"12345678901234567890","auth":"1234567890"}}`},
	} {
		if rr := doBearer(tc.method, tc.path, tokenVal, tc.body); rr.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for bearer on %s %s, got %d", tc.method, tc.path, rr.Code)
		}
	}
}

func jsonInt(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
