package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func signTestJWT(t *testing.T, priv *rsa.PrivateKey, header, claims map[string]any) string {
	t.Helper()
	hBytes, _ := json.Marshal(header)
	cBytes, _ := json.Marshal(claims)
	input := base64.RawURLEncoding.EncodeToString(hBytes) + "." + base64.RawURLEncoding.EncodeToString(cBytes)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestGoogleOIDCFullFlowAndTamperRejection(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("gen rsa: %v", err)
	}
	kid := "test-kid-1"

	var issuedJWT string
	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		eBytes := big.NewInt(int64(priv.PublicKey.E)).Bytes()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]string{{
				"kty": "RSA",
				"kid": kid,
				"n":   base64.RawURLEncoding.EncodeToString(priv.PublicKey.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(eBytes),
			}},
		})
	}))
	defer jwksSrv.Close()

	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", 400)
			return
		}
		if r.Form.Get("code") != "good-code" || r.Form.Get("code_verifier") == "" {
			http.Error(w, "bad code", 400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": issuedJWT})
	}))
	defer tokenSrv.Close()

	secret := []byte("0123456789abcdef0123456789abcdef")
	oidc := NewGoogleOIDC("test-client-id", "test-client-secret", "https://example.com/auth/google/callback", secret)
	oidc.JWKSEndpoint = jwksSrv.URL
	oidc.TokenEndpoint = tokenSrv.URL

	authURL, sealed, err := oidc.StartAuth()
	if err != nil {
		t.Fatalf("StartAuth: %v", err)
	}
	parsedURL, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("parse authURL: %v", err)
	}
	if parsedURL.Query().Get("scope") != "openid email profile" {
		t.Fatalf("unexpected scope: %s", parsedURL.Query().Get("scope"))
	}
	if parsedURL.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("expected PKCE S256")
	}

	st, err := oidc.OpenState(sealed)
	if err != nil {
		t.Fatalf("OpenState: %v", err)
	}
	if _, err := oidc.OpenState(sealed + "tampered"); err == nil {
		t.Fatal("expected tampered state cookie to fail")
	}

	now := time.Now().Unix()
	issuedJWT = signTestJWT(t, priv,
		map[string]any{"alg": "RS256", "kid": kid, "typ": "JWT"},
		map[string]any{
			"iss":            "https://accounts.google.com",
			"aud":            "test-client-id",
			"sub":            "google-sub-123",
			"email":          "User@Example.com",
			"email_verified": true,
			"name":           "Alice",
			"picture":        "https://lh3.googleusercontent.com/a/avatar",
			"nonce":          st.Nonce,
			"iat":            now - 5,
			"exp":            now + 600,
		},
	)

	ident, err := oidc.ExchangeAndVerify(context.Background(), "good-code", st.Verifier, st.Nonce)
	if err != nil {
		t.Fatalf("ExchangeAndVerify: %v", err)
	}
	if ident.Sub != "google-sub-123" || ident.Email != "user@example.com" || ident.Name != "Alice" {
		t.Fatalf("unexpected identity: %+v", ident)
	}

	// Reject wrong nonce
	if _, err := oidc.VerifyIDToken(context.Background(), issuedJWT, "wrong-nonce"); err == nil {
		t.Fatal("expected wrong nonce to fail")
	}

	// Reject alg: none
	algNone := signTestJWT(t, priv,
		map[string]any{"alg": "none", "kid": kid},
		map[string]any{
			"iss": "https://accounts.google.com", "aud": "test-client-id",
			"sub": "1", "email": "a@b.com", "email_verified": true,
			"nonce": st.Nonce, "iat": now, "exp": now + 600,
		},
	)
	if _, err := oidc.VerifyIDToken(context.Background(), algNone, st.Nonce); err == nil {
		t.Fatal("expected alg=none to be rejected")
	}

	// Reject unverified email
	unverified := signTestJWT(t, priv,
		map[string]any{"alg": "RS256", "kid": kid},
		map[string]any{
			"iss": "https://accounts.google.com", "aud": "test-client-id",
			"sub": "1", "email": "a@b.com", "email_verified": false,
			"nonce": st.Nonce, "iat": now, "exp": now + 600,
		},
	)
	if _, err := oidc.VerifyIDToken(context.Background(), unverified, st.Nonce); err == nil {
		t.Fatal("expected email_verified=false to be rejected")
	}
}
