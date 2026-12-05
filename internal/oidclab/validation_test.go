package oidclab

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestOfflineChecksSignedFixtureClaims(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	issuer := "http://127.0.0.1:8080/realms/test"
	now := time.Date(2040, 1, 1, 12, 0, 0, 0, time.UTC)
	v := verifier{issuer: issuer, subject: "fixture", keys: map[string]*rsa.PublicKey{"fixture-key": &key.PublicKey}}
	claims := accessClaims{Type: "Bearer", AuthorizedFor: sessionClientID, Session: "session", RegisteredClaims: jwt.RegisteredClaims{
		Issuer: issuer, Subject: "fixture", Audience: jwt.ClaimStrings{resourceClientID}, IssuedAt: jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(time.Minute)),
	}}
	sign := func(claims accessClaims) string {
		t.Helper()
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		token.Header["kid"] = "fixture-key"
		encoded, err := token.SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return encoded
	}
	specimen := sign(claims)
	if _, result := v.verify(specimen, now); result.Outcome != allowed {
		t.Fatalf("valid fixture was rejected: %+v", result)
	}
	if _, result := v.verify(specimen, claims.ExpiresAt.Time); result.Outcome != denied {
		t.Fatalf("access was allowed at its expiry boundary: %+v", result)
	}
	claims.Audience = jwt.ClaimStrings{"other-resource"}
	if _, result := v.verify(sign(claims), now); result.Outcome != denied {
		t.Fatalf("access was allowed for a different audience: %+v", result)
	}
}

func TestIntrospectionSeparatesInactiveAndUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name, payload, expected string
		status                  int
	}{
		{"inactive", `{"active":false}`, denied, http.StatusOK},
		{"admin authentication error", `{"error":"response-secret-example"}`, unavailable, http.StatusUnauthorized},
		{"provider unavailable", `service down`, unavailable, http.StatusServiceUnavailable},
		{"invalid response", `{"active":"false","detail":"response-secret-example"}`, unavailable, http.StatusOK},
		{"active missing claims", `{"active":true}`, unavailable, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.payload)
			}))
			defer server.Close()
			p, err := newProvider(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			defer p.client.CloseIdleConnections()
			result := p.introspect(context.Background(), newFixture("test"), "opaque-fixture-token")
			data, err := json.Marshal(result)
			if err != nil || result.Outcome != tc.expected || result.HTTP != tc.status ||
				strings.Contains(string(data), "response-secret-example") || strings.Contains(string(data), "opaque-fixture-token") {
				t.Fatalf("wrong or unsanitized provider decision: %s (%v)", data, err)
			}
		})
	}
}

func TestProviderOriginStaysInsideLab(t *testing.T) {
	for _, origin := range []string{"https://example.invalid:443", "http://example.invalid:8080", "http://127.0.0.1:8080/realms/other"} {
		if _, err := newProvider(origin); err == nil {
			t.Fatalf("accepted origin outside the fixed lab routing: %s", origin)
		}
	}
}
