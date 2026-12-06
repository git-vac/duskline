package oidclab

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	logoutEvent    = "http://schemas.openid.net/event/backchannel-logout"
	callbackPath   = "/backchannel-logout"
	sessionOffline = "session_offline"
)

type sessionKey struct{ issuer, subject, id string }

func keyForAccess(c accessClaims) sessionKey {
	return sessionKey{issuer: c.Issuer, subject: c.Subject, id: c.Session}
}

// sessionView is the resource server's local projection. An allowed read holds
// its lock through committing the synthetic effect, ordering the effect with logout.
type sessionView struct {
	mu      sync.RWMutex
	entries map[sessionKey]time.Time
}

func (v *sessionView) check(key sessionKey) (Decision, func()) {
	v.mu.RLock()
	at, exists := v.entries[key]
	if exists && at.IsZero() {
		return Decision{Outcome: allowed, Reason: "signature_and_local_session_valid"}, v.mu.RUnlock
	}
	v.mu.RUnlock()
	if exists {
		return Decision{Outcome: denied, Reason: "local_session_invalidated"}, nil
	}
	return Decision{Outcome: unavailable, Reason: "local_session_state_missing"}, nil
}

func (v *sessionView) invalidate(key sessionKey) time.Time {
	v.mu.Lock()
	defer v.mu.Unlock()
	if at, exists := v.entries[key]; exists {
		if !at.IsZero() {
			return at
		}
		now := time.Now()
		v.entries[key] = now
		return now
	}
	return time.Time{}
}

func (v *sessionView) invalidatedAt(key sessionKey) time.Time {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.entries[key]
}

type logoutClaims struct {
	jwt.RegisteredClaims
	Type    string                     `json:"typ"`
	Session string                     `json:"sid"`
	Events  map[string]json.RawMessage `json:"events"`
	Nonce   json.RawMessage            `json:"nonce,omitempty"`
}

func verifyLogout(v verifier, raw string, now time.Time) (logoutClaims, error) {
	var claims logoutClaims
	token, err := jwt.ParseWithClaims(raw, &claims, v.key, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(v.issuer),
		jwt.WithAudience(sessionClientID), jwt.WithIssuedAt(), jwt.WithExpirationRequired(), jwt.WithStrictDecoding(),
		jwt.WithTimeFunc(func() time.Time { return now }))
	if err != nil || token == nil || !token.Valid {
		return logoutClaims{}, errors.New("logout signature or registered claims invalid")
	}
	var marker map[string]json.RawMessage
	if token.Header["typ"] != "logout+jwt" || claims.Type != "Logout" || claims.ID == "" || claims.Subject == "" || claims.Session == "" ||
		claims.IssuedAt == nil || now.Sub(claims.IssuedAt.Time) > 2*time.Minute || claims.ExpiresAt.Time.Sub(claims.IssuedAt.Time) > 2*time.Minute ||
		len(claims.Audience) != 1 || len(claims.Nonce) != 0 || json.Unmarshal(claims.Events[logoutEvent], &marker) != nil || marker == nil {
		return logoutClaims{}, errors.New("logout claims did not match the pinned session-bound profile")
	}
	return claims, nil
}

type LogoutReceipt struct {
	At          time.Time `json:"received_at_utc"`
	AcceptedAt  time.Time `json:"rp_session_closed_at_utc"`
	Fingerprint string    `json:"logout_fingerprint_sha256_prefix"`
	Subject     string    `json:"subject_role"`
	HTTP        int       `json:"callback_http_status"`
}

type logoutDelivery struct {
	evidence    LogoutReceipt
	key         sessionKey
	raw         string
	monotonicAt time.Time
	durable     *durableLogout
}

type receiptResult struct {
	delivery  logoutDelivery
	duplicate bool
}

// relyingParty holds the enrolled online sessions and consumed notification IDs.
// The resource server only reads sessionView. A delayed handoff leaves that copy stale.
type relyingParty struct {
	mu           sync.Mutex
	verifier     verifier
	sessions     map[sessionKey]string
	closed       map[sessionKey]time.Time
	seen         map[string]sessionKey
	received     chan logoutDelivery
	view         *sessionView
	delay        bool
	attempts     int
	rejected     int
	rejectReason string
	persist      func(context.Context, sessionKey) (durableLogout, error)
}

var errLogoutPersistence = errors.New("verified logout could not be committed")

func newRelyingParty(delay bool) *relyingParty {
	return &relyingParty{closed: make(map[sessionKey]time.Time), seen: make(map[string]sessionKey), received: make(chan logoutDelivery, 2), delay: delay}
}

func (r *relyingParty) enroll(v verifier, target, control sessionKey) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.verifier = v
	r.sessions = map[sessionKey]string{target: "target", control: "control"}
	r.view = &sessionView{entries: map[sessionKey]time.Time{target: {}, control: {}}}
}

func (r *relyingParty) accept(ctx context.Context, raw string, now time.Time) (receiptResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	claims, err := verifyLogout(r.verifier, raw, now)
	if err != nil {
		return receiptResult{}, err
	}
	key := sessionKey{issuer: claims.Issuer, subject: claims.Subject, id: claims.Session}
	role, exists := r.sessions[key]
	if !exists {
		return receiptResult{}, errors.New("logout did not match an enrolled subject and session")
	}
	if seen, duplicate := r.seen[claims.ID]; duplicate {
		if seen != key {
			return receiptResult{}, errors.New("logout ID was already bound to another session")
		}
		return receiptResult{duplicate: true}, nil
	}
	if _, closed := r.closed[key]; closed {
		r.seen[claims.ID] = key
		return receiptResult{duplicate: true}, nil
	}
	var durable *durableLogout
	if r.persist != nil {
		verified := time.Now().UTC()
		record, err := r.persist(ctx, key)
		if err != nil {
			return receiptResult{}, errLogoutPersistence
		}
		record.VerifiedAt = verified
		durable = &record
	}
	r.seen[claims.ID] = key
	closed := time.Now()
	r.closed[key] = closed
	if !r.delay {
		r.view.invalidate(key)
	}
	return receiptResult{delivery: logoutDelivery{evidence: LogoutReceipt{At: now.UTC(), AcceptedAt: closed.UTC(), Fingerprint: tokenFingerprint(raw),
		Subject: role, HTTP: http.StatusOK}, key: key, raw: raw, monotonicAt: now, durable: durable}}, nil
}

func (r *relyingParty) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	received := time.Now()
	w.Header().Set("Cache-Control", "no-store")
	if req.Method != http.MethodPost {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	r.mu.Lock()
	r.attempts++
	r.mu.Unlock()
	media, _, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	req.Body = http.MaxBytesReader(w, req.Body, 32<<10)
	if err != nil || media != "application/x-www-form-urlencoded" || req.ParseForm() != nil || len(req.PostForm["logout_token"]) != 1 {
		r.reject(w, http.StatusBadRequest, "malformed logout form")
		return
	}
	ctx, cancel := context.WithTimeout(req.Context(), requestTimeout)
	defer cancel()
	accepted, err := r.accept(ctx, req.PostForm.Get("logout_token"), received)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errLogoutPersistence) {
			status = http.StatusServiceUnavailable
		}
		r.reject(w, status, err.Error())
		return
	}
	w.WriteHeader(http.StatusOK)
	if !accepted.duplicate {
		r.received <- accepted.delivery
	}
}

func (r *relyingParty) reject(w http.ResponseWriter, status int, reason string) {
	r.mu.Lock()
	r.rejected++
	r.rejectReason = reason
	r.mu.Unlock()
	w.WriteHeader(status)
}

func (r *relyingParty) counts() (int, int, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.attempts, r.rejected, r.rejectReason
}

type logoutListener struct {
	server *http.Server
	mux    *http.ServeMux
	origin string
	ready  time.Time
}

var callbackHostName = regexp.MustCompile(`^duskline-rp-[a-z0-9][a-z0-9-]{0,39}$`)

func listenForLogout(compose bool, callbackHost string) (logoutListener, error) {
	bind := "127.0.0.1:0"
	if compose {
		if !callbackHostName.MatchString(callbackHost) {
			return logoutListener{}, errors.New("set a unique duskline-rp-* callback container name on the Compose network")
		}
		bind = "0.0.0.0:8081"
	}
	listener, err := net.Listen("tcp", bind)
	if err != nil {
		return logoutListener{}, errors.New("could not bind local relying-party callback listener")
	}
	address := listener.Addr().String()
	if compose {
		address = callbackHost + ":8081"
	}
	mux := http.NewServeMux()
	server := &http.Server{Handler: mux, ReadHeaderTimeout: time.Second, ReadTimeout: 2 * time.Second, WriteTimeout: 3 * time.Second}
	// Each logout uses a separate connection to the short-lived listener.
	server.SetKeepAlivesEnabled(false)
	go func() { _ = server.Serve(listener) }()
	return logoutListener{server: server, mux: mux, origin: "http://" + address, ready: time.Now().UTC()}, nil
}
