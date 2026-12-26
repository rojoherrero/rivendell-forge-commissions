package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

func signTestJWT(t *testing.T, priv ed25519.PrivateKey, kid, issuer, audience string, sub string, exp time.Time) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, accessClaims{
		Email: "elrond@rivendell.elf",
		Roles: []string{"steward"},
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   sub,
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
			Keys: []jwkKey{
				{Kty: "OKP", Crv: "Ed25519", Kid: "bad-x", X: "!!!not-base64"},
				{
					Kty: "OKP",
					Crv: "Ed25519",
					Kid: "forge-key-1",
					X:   base64.RawURLEncoding.EncodeToString(k),
				},
			},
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
	tok1 := signTestJWT(t, priv1, "forge-key-1", "rivendell-forge-identity", "rivendell-forge", uid.String(), now.Add(time.Hour))
	actor, err := v.VerifyAccessToken(context.Background(), tok1)
	if err != nil || actor.UserID != uid || fetches.Load() != 1 {
		t.Fatalf("verify tok1: actor=%+v err=%v fetches=%d", actor, err, fetches.Load())
	}

	// Invalid subject UUID fails cleanly
	badSubTok := signTestJWT(t, priv1, "forge-key-1", "rivendell-forge-identity", "rivendell-forge", "not-a-uuid", now.Add(time.Hour))
	if _, err := v.VerifyAccessToken(context.Background(), badSubTok); err == nil {
		t.Fatal("expected error for non-UUID subject")
	}

	// Rotate key under same kid and advance past MinRefreshInterval -> auto-refreshes!
	currentKey.Store(pub2)
	now = now.Add(20 * time.Second)
	tok2 := signTestJWT(t, priv2, "forge-key-1", "rivendell-forge-identity", "rivendell-forge", uid.String(), now.Add(time.Hour))
	actor2, err := v.VerifyAccessToken(context.Background(), tok2)
	if err != nil || actor2.UserID != uid || fetches.Load() != 2 {
		t.Fatalf("verify rotated tok2: actor=%+v err=%v fetches=%d", actor2, err, fetches.Load())
	}

	// Expired or empty token fails
	expired := signTestJWT(t, priv2, "forge-key-1", "rivendell-forge-identity", "rivendell-forge", uid.String(), now.Add(-time.Hour))
	if _, err := v.VerifyAccessToken(context.Background(), expired); err == nil {
		t.Fatal("expected error for expired token")
	}
	if _, err := v.VerifyAccessToken(context.Background(), ""); err == nil {
		t.Fatal("expected error for empty token")
	}

	// Forced refresh throttled immediately after previous refresh
	tokBadSig := signTestJWT(t, priv1, "forge-key-1", "rivendell-forge-identity", "rivendell-forge", uid.String(), now.Add(time.Hour))
	if _, err := v.VerifyAccessToken(context.Background(), tokBadSig); err == nil {
		t.Fatal("expected error for throttled bad signature")
	}

	// Single-key lookup with empty kid
	if k, ok := v.lookupKey(""); !ok || len(k) == 0 {
		t.Fatal("expected single-key fallback for empty kid")
	}

	// Error paths: HTTP 500, bad JSON, empty keys, invalid URL
	status500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }))
	defer status500.Close()
	v500 := NewJWKSVerifier(JWKSVerifierConfig{JWKSURL: status500.URL, Issuer: "iss", Audience: "aud"})
	if _, err := v500.VerifyAccessToken(context.Background(), tok2); err == nil {
		t.Fatal("expected error on 500 JWKS")
	}

	badJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{not-json`))
	}))
	defer badJSON.Close()
	vBadJSON := NewJWKSVerifier(JWKSVerifierConfig{JWKSURL: badJSON.URL, Issuer: "iss", Audience: "aud"})
	if _, err := vBadJSON.VerifyAccessToken(context.Background(), tok2); err == nil {
		t.Fatal("expected error on invalid JSON JWKS")
	}

	emptySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"keys":[{"kty":"RSA"}]}`))
	}))
	defer emptySrv.Close()
	vEmpty := NewJWKSVerifier(JWKSVerifierConfig{JWKSURL: emptySrv.URL, Issuer: "iss", Audience: "aud"})
	if _, err := vEmpty.VerifyAccessToken(context.Background(), tok2); err == nil {
		t.Fatal("expected error on empty Ed25519 JWKS")
	}

	vBadURL := NewJWKSVerifier(JWKSVerifierConfig{JWKSURL: "://bad-url", Issuer: "iss", Audience: "aud"})
	if _, err := vBadURL.VerifyAccessToken(context.Background(), tok2); err == nil {
		t.Fatal("expected error on bad JWKS URL")
	}
}

func TestJWKSVerifierSingleFlightNoStampede(t *testing.T) {
	pub1, priv1, _ := ed25519.GenerateKey(rand.Reader)
	pub2, priv2, _ := ed25519.GenerateKey(rand.Reader)

	var currentKey atomic.Value
	currentKey.Store(pub1)
	var fetches atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(25 * time.Millisecond)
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

	var nowMu sync.Mutex
	now := time.Now().UTC()
	v := NewJWKSVerifier(JWKSVerifierConfig{
		JWKSURL:            srv.URL,
		CacheTTL:           5 * time.Minute,
		MinRefreshInterval: 10 * time.Second,
		HTTPTimeout:        2 * time.Second,
		Issuer:             "rivendell-forge-identity",
		Audience:           "rivendell-forge",
	})
	v.now = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}

	uid := uuid.New()
	tok1 := signTestJWT(t, priv1, "forge-key-1", "rivendell-forge-identity", "rivendell-forge", uid.String(), now.Add(time.Hour))

	// 1. Cold-cache concurrent stampede: 10 goroutines -> exactly 1 HTTP fetch
	var wg sync.WaitGroup
	errs := make(chan error, 10)
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := v.VerifyAccessToken(context.Background(), tok1)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("cold-cache concurrent verify failed: %v", err)
		}
	}
	if fetches.Load() != 1 {
		t.Fatalf("expected exactly 1 cold-cache fetch, got %d", fetches.Load())
	}

	// 2. Concurrent key rotation forced refresh: 10 goroutines -> exactly 1 refresh fetch and all 10 succeed!
	currentKey.Store(pub2)
	nowMu.Lock()
	now = now.Add(20 * time.Second)
	exp := now.Add(time.Hour)
	nowMu.Unlock()
	tok2 := signTestJWT(t, priv2, "forge-key-1", "rivendell-forge-identity", "rivendell-forge", uid.String(), exp)

	errs2 := make(chan error, 10)
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := v.VerifyAccessToken(context.Background(), tok2)
			errs2 <- err
		}()
	}
	wg.Wait()
	close(errs2)
	for err := range errs2 {
		if err != nil {
			t.Fatalf("rotation concurrent verify failed: %v", err)
		}
	}
	if fetches.Load() != 2 {
		t.Fatalf("expected exactly 2 total fetches (1 initial + 1 rotation), got %d", fetches.Load())
	}
}
