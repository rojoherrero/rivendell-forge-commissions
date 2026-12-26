package auth

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/app"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/observability"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

type JWKSVerifierConfig struct {
	JWKSURL            string
	CacheTTL           time.Duration
	MinRefreshInterval time.Duration
	HTTPTimeout        time.Duration
	Issuer             string
	Audience           string
	Leeway             time.Duration
}

type jwksDocument struct {
	Keys []jwkKey `json:"keys"`
}

type jwkKey struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	Kid string `json:"kid"`
	X   string `json:"x"`
}

type accessClaims struct {
	Email string   `json:"email"`
	Roles []string `json:"roles"`
	jwt.RegisteredClaims
}

// JWKSVerifier verifies Ed25519 access JWTs using Identity's JWKS endpoint with
// TTL caching and rate-limited refresh on unknown kid or signature mismatch.
type JWKSVerifier struct {
	cfg    JWKSVerifierConfig
	client *http.Client
	now    func() time.Time

	refreshMu   sync.Mutex
	mu          sync.RWMutex
	keys        map[string]ed25519.PublicKey
	fetchedAt   time.Time
	lastRefresh time.Time
	keysVersion uint64
}

func NewJWKSVerifier(cfg JWKSVerifierConfig) *JWKSVerifier {
	if cfg.CacheTTL <= 0 {
		cfg.CacheTTL = 5 * time.Minute
	}
	if cfg.MinRefreshInterval <= 0 {
		cfg.MinRefreshInterval = 15 * time.Second
	}
	if cfg.HTTPTimeout <= 0 {
		cfg.HTTPTimeout = 5 * time.Second
	}
	return &JWKSVerifier{
		cfg:    cfg,
		client: &http.Client{Timeout: cfg.HTTPTimeout},
		now:    time.Now,
		keys:   make(map[string]ed25519.PublicKey),
	}
}

func (v *JWKSVerifier) VerifyAccessToken(ctx context.Context, rawToken string) (app.Actor, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return app.Actor{}, fmt.Errorf("%w: missing bearer token", domain.ErrUnauthorized)
	}

	actor, seenVersion, err := v.parseWithCurrentKeys(ctx, rawToken)
	if err == nil {
		return actor, nil
	}
	if !errors.Is(err, jwt.ErrTokenSignatureInvalid) && !errors.Is(err, errKeyNotFound) {
		return app.Actor{}, fmt.Errorf("%w: %v", domain.ErrUnauthorized, err)
	}

	// Rate-limited forced refresh to handle identity key rotation under same/new kid.
	if refreshErr := v.refreshKeys(ctx, true, seenVersion); refreshErr != nil {
		return app.Actor{}, fmt.Errorf("%w: %v", domain.ErrUnauthorized, err)
	}
	actor, _, err = v.parseWithCurrentKeys(ctx, rawToken)
	if err != nil {
		return app.Actor{}, fmt.Errorf("%w: %v", domain.ErrUnauthorized, err)
	}
	return actor, nil
}

var errKeyNotFound = errors.New("signing key not found")

func (v *JWKSVerifier) parseWithCurrentKeys(ctx context.Context, rawToken string) (app.Actor, uint64, error) {
	if err := v.ensureFreshKeys(ctx); err != nil {
		return app.Actor{}, 0, err
	}

	var seenVersion uint64
	claims := &accessClaims{}
	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithIssuer(v.cfg.Issuer),
		jwt.WithAudience(v.cfg.Audience),
		jwt.WithLeeway(v.cfg.Leeway),
		jwt.WithExpirationRequired(),
	)

	token, err := parser.ParseWithClaims(rawToken, claims, func(tok *jwt.Token) (any, error) {
		kid, _ := tok.Header["kid"].(string)
		key, ver, ok := v.lookupKeyWithVersion(kid)
		seenVersion = ver
		if !ok {
			return nil, errKeyNotFound
		}
		return key, nil
	})
	if err != nil || !token.Valid {
		return app.Actor{}, seenVersion, err
	}

	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return app.Actor{}, seenVersion, fmt.Errorf("invalid subject uuid: %w", err)
	}
	roles := make([]domain.Role, 0, len(claims.Roles))
	for _, r := range claims.Roles {
		roles = append(roles, domain.Role(r))
	}
	return app.Actor{
		UserID: userID,
		Email:  claims.Email,
		Roles:  roles,
	}, seenVersion, nil
}

func (v *JWKSVerifier) ensureFreshKeys(ctx context.Context) error {
	v.mu.RLock()
	fresh := len(v.keys) > 0 && v.now().Sub(v.fetchedAt) < v.cfg.CacheTTL
	v.mu.RUnlock()
	if fresh {
		return nil
	}
	return v.refreshKeys(ctx, false, 0)
}

func (v *JWKSVerifier) lookupKey(kid string) (ed25519.PublicKey, bool) {
	k, _, ok := v.lookupKeyWithVersion(kid)
	return k, ok
}

func (v *JWKSVerifier) lookupKeyWithVersion(kid string) (ed25519.PublicKey, uint64, bool) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if kid != "" {
		k, ok := v.keys[kid]
		return k, v.keysVersion, ok
	}
	if len(v.keys) == 1 {
		for _, k := range v.keys {
			return k, v.keysVersion, true
		}
	}
	return nil, v.keysVersion, false
}

func (v *JWKSVerifier) refreshKeys(ctx context.Context, force bool, seenVersion uint64) error {
	v.refreshMu.Lock()
	defer v.refreshMu.Unlock()

	v.mu.Lock()
	if !force {
		if len(v.keys) > 0 && v.now().Sub(v.fetchedAt) < v.cfg.CacheTTL {
			v.mu.Unlock()
			return nil
		}
	} else {
		if v.keysVersion > seenVersion {
			v.mu.Unlock()
			return nil
		}
		if !v.lastRefresh.IsZero() && v.now().Sub(v.lastRefresh) < v.cfg.MinRefreshInterval {
			v.mu.Unlock()
			return errors.New("jwks refresh throttled")
		}
	}
	v.lastRefresh = v.now()
	v.mu.Unlock()

	tracer := otel.Tracer(observability.TracerName)
	spanCtx, span := tracer.Start(
		ctx,
		"GET jwks",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("url.full", v.cfg.JWKSURL)),
	)
	defer span.End()

	req, err := http.NewRequestWithContext(spanCtx, http.MethodGet, v.cfg.JWKSURL, nil)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return err
	}
	observability.InjectTraceHeaders(spanCtx, req.Header.Set)

	resp, err := v.client.Do(req)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return fmt.Errorf("fetch jwks: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("jwks returned status %d", resp.StatusCode)
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return err
	}

	var doc jwksDocument
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return fmt.Errorf("decode jwks: %w", err)
	}

	next := make(map[string]ed25519.PublicKey, len(doc.Keys))
	for _, k := range doc.Keys {
		if k.Kty != "OKP" || k.Crv != "Ed25519" || k.X == "" {
			continue
		}
		raw, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			continue
		}
		next[k.Kid] = ed25519.PublicKey(raw)
	}
	if len(next) == 0 {
		return errors.New("jwks contained no valid Ed25519 keys")
	}

	v.mu.Lock()
	v.keys = next
	v.fetchedAt = v.now()
	v.keysVersion++
	v.mu.Unlock()
	return nil
}
