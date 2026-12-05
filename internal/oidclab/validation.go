package oidclab

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	offline       = "offline"
	introspection = "introspection"
	allowed       = "allowed"
	denied        = "denied"
	unavailable   = "unavailable"
)

type Decision struct {
	Outcome string `json:"outcome"`
	Reason  string `json:"reason"`
	HTTP    int    `json:"http_status,omitempty"`
}

type accessClaims struct {
	jwt.RegisteredClaims
	Type          string `json:"typ"`
	AuthorizedFor string `json:"azp"`
	Session       string `json:"sid"`
}

type verifier struct {
	issuer, subject string
	keys            map[string]*rsa.PublicKey
}

func (p provider) verifier(ctx context.Context, f fixture) (verifier, error) {
	var jwks struct {
		Keys []struct{ Kid, Kty, Alg, Use, N, E string }
	}
	status, err := p.call(ctx, http.MethodGet, oidcPath(f.realm)+"/certs", "", nil, &jwks)
	if err := requireHTTP(status, http.StatusOK, err); err != nil {
		return verifier{}, err
	}
	v := verifier{issuer: p.base + realmPath(f.realm), subject: f.userID, keys: make(map[string]*rsa.PublicKey)}
	for _, key := range jwks.Keys {
		if key.Kty != "RSA" || key.Alg != "RS256" || key.Use != "sig" || key.Kid == "" {
			continue
		}
		n, nErr := base64.RawURLEncoding.DecodeString(key.N)
		e, eErr := base64.RawURLEncoding.DecodeString(key.E)
		if nErr != nil || eErr != nil || len(n) < 256 || len(n) > 1024 || len(e) == 0 || len(e) > 4 {
			return verifier{}, errors.New("provider returned an invalid RS256 JWK")
		}
		exponent := new(big.Int).SetBytes(e).Int64()
		if exponent < 3 || exponent > 1<<31-1 || exponent%2 == 0 || v.keys[key.Kid] != nil {
			return verifier{}, errors.New("provider returned an invalid or repeated RS256 key")
		}
		v.keys[key.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(exponent)}
	}
	if len(v.keys) == 0 {
		return verifier{}, errors.New("provider published no RS256 signing key")
	}
	return v, nil
}

func (v verifier) verify(raw string, clock time.Time) (accessClaims, Decision) {
	var claims accessClaims
	token, err := jwt.ParseWithClaims(raw, &claims, v.key, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(v.issuer), jwt.WithAudience(resourceClientID),
		jwt.WithSubject(v.subject), jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithStrictDecoding(),
		jwt.WithTimeFunc(func() time.Time { return clock }))
	if err != nil || !token.Valid {
		reason := "local_signature_or_claims_invalid"
		switch {
		case errors.Is(err, jwt.ErrTokenInvalidAudience):
			reason = "local_audience_invalid"
		case errors.Is(err, jwt.ErrTokenInvalidIssuer):
			reason = "local_issuer_invalid"
		case errors.Is(err, jwt.ErrTokenInvalidSubject):
			reason = "local_subject_invalid"
		case errors.Is(err, jwt.ErrTokenRequiredClaimMissing):
			switch {
			case claims.Subject == "":
				reason = "local_subject_missing"
			case len(claims.Audience) == 0:
				reason = "local_audience_missing"
			case claims.Issuer == "":
				reason = "local_issuer_missing"
			case claims.ExpiresAt == nil:
				reason = "local_expiry_missing"
			default:
				reason = "local_required_claim_missing"
			}
		}
		return accessClaims{}, Decision{Outcome: denied, Reason: reason}
	}
	if claims.Type != "Bearer" || claims.AuthorizedFor != sessionClientID || claims.IssuedAt == nil {
		return accessClaims{}, Decision{Outcome: denied, Reason: "local_access_profile_invalid"}
	}
	return claims, Decision{Outcome: allowed, Reason: "signature_and_claims_valid"}
}

func (v verifier) key(token *jwt.Token) (any, error) {
	kid, _ := token.Header["kid"].(string)
	if key := v.keys[kid]; key != nil {
		return key, nil
	}
	return nil, errors.New("unknown signing key")
}

func tokenFingerprint(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:12])
}

func (p provider) introspect(ctx context.Context, f fixture, raw string) Decision {
	var response struct {
		Active *bool `json:"active"`
		jwt.RegisteredClaims
	}
	status, err := p.call(ctx, http.MethodPost, oidcPath(f.realm)+"/token/introspect", "", url.Values{
		"token": {raw}, "token_type_hint": {"access_token"},
		"client_id": {f.resource.id}, "client_secret": {f.resource.secret},
	}, &response)
	if err != nil || status != http.StatusOK || response.Active == nil {
		return Decision{Outcome: unavailable, Reason: "no_valid_introspection_response", HTTP: status}
	}
	if !*response.Active {
		return Decision{Outcome: denied, Reason: "provider_inactive", HTTP: status}
	}
	if response.Issuer != p.base+realmPath(f.realm) || response.Subject != f.userID || !slices.Contains(response.Audience, f.resource.id) ||
		response.ExpiresAt == nil || !time.Now().Before(response.ExpiresAt.Time) {
		return Decision{Outcome: unavailable, Reason: "active_response_lacks_required_claims", HTTP: status}
	}
	return Decision{Outcome: allowed, Reason: "provider_active", HTTP: status}
}

type RefreshObservation struct {
	At      time.Time `json:"recorded_at_utc"`
	Outcome string    `json:"outcome"`
	HTTP    int       `json:"http_status,omitempty"`
	Code    string    `json:"oauth_error,omitempty"`
}

func (p provider) refresh(ctx context.Context, f fixture, original string) RefreshObservation {
	response, status, err := p.token(ctx, f.realm, url.Values{
		"grant_type": {"refresh_token"}, "client_id": {f.session.id}, "client_secret": {f.session.secret}, "refresh_token": {original},
	})
	measurement := RefreshObservation{At: time.Now().UTC(), Outcome: unavailable, HTTP: status}
	if err == nil && status == http.StatusOK && response.Access != "" {
		measurement.Outcome = "issued"
	}
	if err == nil && status == http.StatusBadRequest && response.Error == "invalid_grant" {
		measurement.Outcome, measurement.Code = "rejected", "invalid_grant"
	}
	return measurement
}

type SessionObservation struct {
	At              time.Time `json:"recorded_at_utc"`
	Count           *int      `json:"online_sessions"`
	OriginalVisible *bool     `json:"original_session_visible"`
	HTTP            int       `json:"http_status,omitempty"`
}

func (p provider) sessions(ctx context.Context, admin string, f fixture, sid string) SessionObservation {
	var sessions []struct{ ID string }
	status, err := p.call(ctx, http.MethodGet, f.userPath()+"/sessions", admin, nil, &sessions)
	observation := SessionObservation{At: time.Now().UTC(), HTTP: status}
	if err == nil && status == http.StatusOK && sessions != nil {
		count := len(sessions)
		visible := slices.ContainsFunc(sessions, func(s struct{ ID string }) bool { return s.ID == sid })
		observation.Count, observation.OriginalVisible = &count, &visible
	}
	return observation
}
