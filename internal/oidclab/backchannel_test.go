package oidclab

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestCallbackBindsLogoutToOneEnrolledSession(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	issuer := "http://127.0.0.1:8080/realms/fixture"
	v := verifier{issuer: issuer, keys: map[string]*rsa.PublicKey{"fixture-key": &key.PublicKey}}
	target := sessionKey{issuer: issuer, subject: "target-subject", id: "target-session"}
	control := sessionKey{issuer: issuer, subject: "control-subject", id: "control-session"}
	rp := newRelyingParty(false)
	rp.enroll(v, target, control)
	now := time.Now().Truncate(time.Second)
	valid := logoutClaims{Type: "Logout", Session: target.id, Events: map[string]json.RawMessage{logoutEvent: json.RawMessage(`{}`)},
		RegisteredClaims: jwt.RegisteredClaims{Issuer: issuer, Subject: target.subject, Audience: jwt.ClaimStrings{sessionClientID},
			IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(2 * time.Minute)), ID: "fixture-event"}}
	post := func(claims logoutClaims, headerType string) int {
		t.Helper()
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		token.Header["kid"], token.Header["typ"] = "fixture-key", headerType
		raw, err := token.SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, callbackPath, strings.NewReader(url.Values{"logout_token": {raw}}.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		rp.ServeHTTP(response, request)
		if response.Body.Len() != 0 {
			t.Fatal("callback returned request data")
		}
		return response.Code
	}
	for _, test := range []struct {
		name, header string
		change       func(*logoutClaims)
	}{
		{"access type", "JWT", func(c *logoutClaims) { c.Type = "Bearer" }},
		{"wrong audience", "logout+jwt", func(c *logoutClaims) { c.Audience = jwt.ClaimStrings{resourceClientID} }},
		{"mismatched subject", "logout+jwt", func(c *logoutClaims) { c.Subject = control.subject }},
		{"wrong issuer", "logout+jwt", func(c *logoutClaims) { c.Issuer = issuer + "-other" }},
		{"missing session", "logout+jwt", func(c *logoutClaims) { c.Session = "" }},
		{"forbidden nonce", "logout+jwt", func(c *logoutClaims) { c.Nonce = json.RawMessage(`null`) }},
		{"missing event", "logout+jwt", func(c *logoutClaims) { c.Events = nil }},
		{"missing expiry", "logout+jwt", func(c *logoutClaims) { c.ExpiresAt = nil }},
	} {
		t.Run(test.name, func(t *testing.T) {
			claims := valid
			test.change(&claims)
			if post(claims, test.header) != http.StatusBadRequest || !rp.view.invalidatedAt(target).IsZero() || !rp.view.invalidatedAt(control).IsZero() {
				t.Fatal("invalid callback changed a session")
			}
		})
	}
	rp.persist = func(context.Context, sessionKey) (durableLogout, error) {
		return durableLogout{}, errors.New("fixture store unavailable")
	}
	if post(valid, "logout+jwt") != http.StatusServiceUnavailable || len(rp.seen) != 0 || !rp.view.invalidatedAt(target).IsZero() {
		t.Fatal("an uncommitted logout was acknowledged or consumed")
	}
	rp.persist = func(_ context.Context, key sessionKey) (durableLogout, error) {
		if key != target {
			t.Fatal("persistence received the wrong session")
		}
		return durableLogout{RecordedAt: now, CommitAck: time.Now().UTC()}, nil
	}
	if post(valid, "logout+jwt") != http.StatusOK {
		t.Fatal("valid session-bound callback was rejected")
	}
	first := rp.view.invalidatedAt(target)
	if first.IsZero() || !rp.view.invalidatedAt(control).IsZero() || len(rp.received) != 1 {
		t.Fatal("callback did not affect exactly the target session")
	}
	if receipt := <-rp.received; receipt.durable == nil || !receipt.durable.RecordedAt.Equal(now) || receipt.durable.CommitAck.After(receipt.evidence.AcceptedAt) {
		t.Fatal("callback acceptance did not record the successful commit first")
	}
	if post(valid, "logout+jwt") != http.StatusOK || rp.view.invalidatedAt(target) != first || len(rp.received) != 0 {
		t.Fatal("duplicate callback produced another invalidation")
	}
	conflict := valid
	conflict.Subject, conflict.Session = control.subject, control.id
	if post(conflict, "logout+jwt") != http.StatusBadRequest || !rp.view.invalidatedAt(control).IsZero() {
		t.Fatal("an accepted logout ID was reused for another enrolled session")
	}
}

func TestSessionViewOrdersEffectAndInvalidation(t *testing.T) {
	key := sessionKey{id: "fixture"}
	view := &sessionView{entries: map[sessionKey]time.Time{key: {}}}
	decision, finish := view.check(key)
	if decision.Outcome != allowed || finish == nil {
		t.Fatal("active session did not acquire the effect guard")
	}
	if view.mu.TryLock() {
		view.mu.Unlock()
		finish()
		t.Fatal("invalidation could enter while an allowed effect holds its guard")
	}
	finish()
	view.invalidate(key)
	decision, finish = view.check(key)
	if decision.Outcome != denied || finish != nil {
		t.Fatal("visible invalidation did not deny later requests")
	}
	decision, _ = view.check(sessionKey{id: "not-enrolled"})
	if decision.Outcome != unavailable {
		t.Fatal("missing local state was treated as confirmed invalidation")
	}
}

func TestListenerIsolatesRealmCallbackRoutes(t *testing.T) {
	if _, err := listenForLogout(true, "other-service"); err == nil {
		t.Fatal("accepted a callback host outside the Compose experiment names")
	}
	listener, err := listenForLogout(false, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.server.Close() })
	first, second := newRelyingParty(false), newRelyingParty(true)
	listener.mux.Handle(callbackPath+"/first", first)
	listener.mux.Handle(callbackPath+"/second", second)
	client := &http.Client{Timeout: time.Second}
	for _, route := range []struct {
		name string
		want int
	}{
		{"first", http.StatusBadRequest},
		{"unregistered", http.StatusNotFound},
		{"second", http.StatusBadRequest},
	} {
		response, err := client.Post(listener.origin+callbackPath+"/"+route.name, "text/plain", strings.NewReader("invalid form"))
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != route.want || !response.Close {
			t.Fatalf("route %s returned HTTP %d with close=%t", route.name, response.StatusCode, response.Close)
		}
	}
	for _, rp := range []*relyingParty{first, second} {
		attempts, rejections, _ := rp.counts()
		if attempts != 1 || rejections != 1 {
			t.Fatalf("realm recorded %d attempts and %d rejections", attempts, rejections)
		}
	}
}

func TestMissingCallbackLeavesUnsampledCheckpoints(t *testing.T) {
	applied := true
	r := BackchannelCase{Status: "inconclusive", CallbackState: "missing", Checkpoints: []Checkpoint{{
		Name: "after_admin_reply", Probes: map[string][]Probe{"target": {
			{Method: sessionOffline, Decision: Decision{Outcome: allowed}, Effect: &applied},
			{Method: introspection, Decision: Decision{Outcome: unavailable}},
		}},
	}}}
	if r.valid() || checkpointEffect(r.stage("after_callback_receipt"), "target") != "Unsampled" ||
		checkpointEffect(r.stage("after_invalidation_visible"), "target") != "Unsampled" ||
		checkpointEffect(r.stage("after_admin_reply"), "target") != "Committed" {
		t.Fatal("missing delivery was promoted to a denial or displaced known evidence")
	}
}
