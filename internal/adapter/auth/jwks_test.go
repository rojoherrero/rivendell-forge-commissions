package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

func signTestJWT(t *testing.T, priv ed25519.PrivateKey, kid, issuer, audience string, sub uuid.UUID, exp time.Time) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, accessClaims{
		Email: "elrond@rivendell.elf",
		Roles: []string{"steward"},
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   sub.String(),
			Issuer:    issuer,
			Audience:  jwt.ClaimStrings{audience},
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	})
	tok.Header["kid"] = kid
	signed, err := tok.SignedString(priv)
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return signed
}

func TestJWKSVerifierAndKeyRotationRefresh(t *testing.T) {
	pub1, priv1, _ := ed25519.GenerateKey(rand.Reader)
	pub2, priv2, _ := ed25519.GenerateKey(rand.Reader)

	var currentKey atomic.Value
	currentKey.Store(pub1)
	var fetches atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetches.Add(1)
		k := currentKey.Load().(ed25519.PublicKey)
		_ = json.NewEncoder(w).Encode(jwksDocument{
			Keys: []jwkKey{{
				Kty: "OKP",
				Crv: "Ed25519",
				Kid: "forge-key-1",
				X:   base64.RawURLEncoding.EncodeToString(k),
			}},
		})
	}))
	defer srv.Close()

	now := time.Now().UTC()
	v := NewJWKSVerifier(JWKSVerifierConfig{
		JWKSURL:            srv.URL,
		CacheTTL:           5 * time.Minute,
		MinRefreshInterval: 10 * time.Second,
		HTTPTimeout:        2 * time.Second,
		Issuer:             "rivendell-forge-identity",
		Audience:           "rivendell-forge",
		Leeway:             30 * time.Second,
	})
	v.now = func() time.Time { return now }

	uid := uuid.New()
	tok1 := signTestJWT(t, priv1, "forge-key-1", "rivendell-forge-identity", "rivendell-forge", uid, now.Add(time.Hour))
	actor, err := v.VerifyAccessToken(context.Background(), tok1)
	if err != nil || actor.UserID != uid || fetches.Load() != 1 {
		t.Fatalf("verify tok1: actor=%+v err=%v fetches=%d", actor, err, fetches.Load())
	}

	// Rotate key under same kid and advance past MinRefreshInterval -> auto-refreshes!
	currentKey.Store(pub2)
	now = now.Add(20 * time.Second)
	tok2 := signTestJWT(t, priv2, "forge-key-1", "rivendell-forge-identity", "rivendell-forge", uid, now.Add(time.Hour))
	actor2, err := v.VerifyAccessToken(context.Background(), tok2)
	if err != nil || actor2.UserID != uid || fetches.Load() != 2 {
		t.Fatalf("verify rotated tok2: actor=%+v err=%v fetches=%d", actor2, err, fetches.Load())
	}

	// Expired or empty token fails
	expired := signTestJWT(t, priv2, "forge-key-1", "rivendell-forge-identity", "rivendell-forge", uid, now.Add(-time.Hour))
	if _, err := v.VerifyAccessToken(context.Background(), expired); err == nil {
		t.Fatal("expected error for expired token")
	}
	if _, err := v.VerifyAccessToken(context.Background(), ""); err == nil {
		t.Fatal("expected error for empty token")
	}

	// Forced refresh throttled immediately after previous refresh
	tokBadSig := signTestJWT(t, priv1, "forge-key-1", "rivendell-forge-identity", "rivendell-forge", uid, now.Add(time.Hour))
	if _, err := v.VerifyAccessToken(context.Background(), tokBadSig); err == nil {
		t.Fatal("expected error for throttled bad signature")
	}

	// Single-key lookup with empty kid
	if k, ok := v.lookupKey(""); !ok || len(k) == 0 {
		t.Fatal("expected single-key fallback for empty kid")
	}

	// Error paths: HTTP 500, bad JSON, empty keys
	status500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }))
	defer status500.Close()
	v500 := NewJWKSVerifier(JWKSVerifierConfig{JWKSURL: status500.URL, Issuer: "iss", Audience: "aud"})
	if _, err := v500.VerifyAccessToken(context.Background(), tok2); err == nil {
		t.Fatal("expected error on 500 JWKS")
	}

	emptySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"keys":[{"kty":"RSA"}]}`))
	}))
	defer emptySrv.Close()
	vEmpty := NewJWKSVerifier(JWKSVerifierConfig{JWKSURL: emptySrv.URL, Issuer: "iss", Audience: "aud"})
	if _, err := vEmpty.VerifyAccessToken(context.Background(), tok2); err == nil {
		t.Fatal("expected error on empty Ed25519 JWKS")
	}
}
