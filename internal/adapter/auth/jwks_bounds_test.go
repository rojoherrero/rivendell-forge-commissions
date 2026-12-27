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

	"github.com/google/uuid"
)

func TestNewJWKSVerifierDefaultsAndBounds(t *testing.T) {
	// Zero values apply exact defaults
	vZero := NewJWKSVerifier(JWKSVerifierConfig{JWKSURL: "http://example/jwks"})
	if vZero.cfg.CacheTTL != 5*time.Minute {
		t.Fatalf("expected default CacheTTL=5m, got %v", vZero.cfg.CacheTTL)
	}
	if vZero.cfg.MinRefreshInterval != 15*time.Second {
		t.Fatalf("expected default MinRefreshInterval=15s, got %v", vZero.cfg.MinRefreshInterval)
	}
	if vZero.cfg.HTTPTimeout != 5*time.Second || vZero.client.Timeout != 5*time.Second {
		t.Fatalf("expected default HTTPTimeout=5s, got cfg=%v client=%v", vZero.cfg.HTTPTimeout, vZero.client.Timeout)
	}

	// Negative values also apply exact defaults
	vNeg := NewJWKSVerifier(JWKSVerifierConfig{
		JWKSURL:            "http://example/jwks",
		CacheTTL:           -time.Second,
		MinRefreshInterval: -time.Second,
		HTTPTimeout:        -time.Second,
	})
	if vNeg.cfg.CacheTTL != 5*time.Minute || vNeg.cfg.MinRefreshInterval != 15*time.Second || vNeg.cfg.HTTPTimeout != 5*time.Second {
		t.Fatalf("expected defaults for negative durations, got %+v", vNeg.cfg)
	}

	// Smallest positive values are preserved (<= 0 vs < 0 boundary)
	vPos := NewJWKSVerifier(JWKSVerifierConfig{
		JWKSURL:            "http://example/jwks",
		CacheTTL:           time.Nanosecond,
		MinRefreshInterval: time.Nanosecond,
		HTTPTimeout:        time.Nanosecond,
	})
	if vPos.cfg.CacheTTL != time.Nanosecond || vPos.cfg.MinRefreshInterval != time.Nanosecond || vPos.cfg.HTTPTimeout != time.Nanosecond {
		t.Fatalf("expected explicit positive durations preserved, got %+v", vPos.cfg)
	}
}

func TestJWKSVerifierCacheTTLThrottleAndKeyFiltering(t *testing.T) {
	pub1, priv1, _ := ed25519.GenerateKey(rand.Reader)
	pub2, priv2, _ := ed25519.GenerateKey(rand.Reader)

	var currentKey atomic.Value
	currentKey.Store(pub1)
	var fetches atomic.Int32

	validX := func(k ed25519.PublicKey) string { return base64.RawURLEncoding.EncodeToString(k) }
	shortX := base64.RawURLEncoding.EncodeToString([]byte("too-short-key"))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetches.Add(1)
		k := currentKey.Load().(ed25519.PublicKey)
		_ = json.NewEncoder(w).Encode(jwksDocument{
			Keys: []jwkKey{
				// Each invalid filter branch isolated with valid sibling fields:
				{Kty: "RSA", Crv: "Ed25519", Kid: "bad-kty", X: validX(k)},
				{Kty: "OKP", Crv: "X25519", Kid: "bad-crv", X: validX(k)},
				{Kty: "OKP", Crv: "Ed25519", Kid: "empty-x", X: ""},
				{Kty: "OKP", Crv: "Ed25519", Kid: "short-x", X: shortX},
				{Kty: "OKP", Crv: "Ed25519", Kid: "good-key", X: validX(k)},
			},
		})
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	v := NewJWKSVerifier(JWKSVerifierConfig{
		JWKSURL:            srv.URL,
		CacheTTL:           5 * time.Minute,
		MinRefreshInterval: 10 * time.Second,
		HTTPTimeout:        2 * time.Second,
		Issuer:             "iss",
		Audience:           "aud",
	})
	v.now = func() time.Time { return now }

	uid := uuid.New()
	tok1 := signTestJWT(t, priv1, "good-key", "iss", "aud", uid.String(), now.Add(24*time.Hour))

	// Cold fetch loads only good-key (all 4 malformed keys skipped)
	if _, err := v.VerifyAccessToken(context.Background(), tok1); err != nil {
		t.Fatalf("initial verify: %v", err)
	}
	if fetches.Load() != 1 {
		t.Fatalf("expected 1 fetch, got %d", fetches.Load())
	}
	for _, badKid := range []string{"bad-kty", "bad-crv", "empty-x", "short-x"} {
		if _, ok := v.lookupKey(badKid); ok {
			t.Fatalf("expected invalid JWK %q to be rejected", badKid)
		}
	}

	// Just before CacheTTL expires (TTL - 1ns): stays cached, zero extra fetch
	now = now.Add(5*time.Minute - time.Nanosecond)
	if _, err := v.VerifyAccessToken(context.Background(), tok1); err != nil {
		t.Fatalf("cached verify at TTL-1ns: %v", err)
	}
	if fetches.Load() != 1 {
		t.Fatalf("expected cache hit at TTL-1ns, got %d fetches", fetches.Load())
	}
	// Calling non-forced refreshKeys while still fresh is a no-op
	if err := v.refreshKeys(context.Background(), false, 0); err != nil || fetches.Load() != 1 {
		t.Fatalf("expected non-forced refreshKeys cache hit, fetches=%d err=%v", fetches.Load(), err)
	}

	// Exact CacheTTL boundary (fetchedAt + CacheTTL): expires and refetches!
	now = now.Add(time.Nanosecond)
	if _, err := v.VerifyAccessToken(context.Background(), tok1); err != nil {
		t.Fatalf("refetch verify at exact TTL: %v", err)
	}
	if fetches.Load() != 2 {
		t.Fatalf("expected refetch at exact TTL boundary, got %d fetches", fetches.Load())
	}

	// Forced refresh throttle boundary: at MinRefreshInterval - 1ns -> throttled
	currentKey.Store(pub2)
	tok2 := signTestJWT(t, priv2, "good-key", "iss", "aud", uid.String(), now.Add(24*time.Hour))
	now = now.Add(10*time.Second - time.Nanosecond)
	if _, err := v.VerifyAccessToken(context.Background(), tok2); err == nil {
		t.Fatal("expected forced refresh throttled at MinRefreshInterval - 1ns")
	}
	if fetches.Load() != 2 {
		t.Fatalf("expected no fetch while throttled, got %d", fetches.Load())
	}

	// Exact MinRefreshInterval boundary -> allowed and succeeds!
	now = now.Add(time.Nanosecond)
	if _, err := v.VerifyAccessToken(context.Background(), tok2); err != nil {
		t.Fatalf("expected forced refresh at exact MinRefreshInterval to succeed: %v", err)
	}
	if fetches.Load() != 3 {
		t.Fatalf("expected 3 fetches after boundary refresh, got %d", fetches.Load())
	}

	// Non-forced refreshKeys with empty cache refetches even if fetchedAt is recent
	v.mu.Lock()
	v.keys = map[string]ed25519.PublicKey{}
	v.mu.Unlock()
	if err := v.refreshKeys(context.Background(), false, 0); err != nil || fetches.Load() != 4 {
		t.Fatalf("expected refetch when keys empty, fetches=%d err=%v", fetches.Load(), err)
	}
}
