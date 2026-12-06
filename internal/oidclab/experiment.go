package oidclab

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const RunPrefix = "oidc-"

const (
	postLogoutCadence = 500 * time.Millisecond
	postLogoutSamples = 4
	postLogoutBudget  = 8 * time.Second
)

type Experiment struct {
	Writer, Reader *pgxpool.Pool
	Config         Config
}

type TokenMetadata struct {
	AccessFingerprint  string    `json:"access_fingerprint_sha256_prefix"`
	RefreshFingerprint string    `json:"refresh_fingerprint_sha256_prefix"`
	IssuedAt           time.Time `json:"access_issued_at_provider_utc"`
	ExpiresAt          time.Time `json:"access_expires_at_provider_utc"`
}

type Action struct {
	RequestAt time.Time `json:"request_at_utc"`
	ReplyAt   time.Time `json:"reply_at_utc"`
	HTTP      int       `json:"http_status,omitempty"`
}

type Probe struct {
	Method       string         `json:"method"`
	Fingerprint  string         `json:"access_fingerprint_sha256_prefix"`
	Started      time.Time      `json:"started_at_utc"`
	DecisionAt   time.Time      `json:"decision_recorded_at_utc"`
	AfterReplyMS *int64         `json:"started_after_logout_reply_ms,omitempty"`
	Decision     Decision       `json:"decision"`
	Before       *ResourceState `json:"observer_before,omitempty"`
	After        *ResourceState `json:"observer_after,omitempty"`
	Effect       *bool          `json:"observed_effect"`
	Problem      string         `json:"problem,omitempty"`
}

type Round struct {
	ID              int     `json:"probe_id"`
	PlannedOffsetMS *int64  `json:"planned_offset_ms,omitempty"`
	Probes          []Probe `json:"probes"`
}

type Report struct {
	SchemaVersion  int                      `json:"schema_version"`
	Scenario       string                   `json:"scenario"`
	RunID          string                   `json:"run_id"`
	Realm          string                   `json:"realm"`
	Provider       string                   `json:"provider"`
	Status         string                   `json:"status"`
	Problem        string                   `json:"problem,omitempty"`
	MasterReady    *time.Time               `json:"master_discovery_ready_utc,omitempty"`
	VersionChecked *time.Time               `json:"provider_version_confirmed_utc,omitempty"`
	RealmReady     *time.Time               `json:"realm_discovery_and_jwks_ready_utc,omitempty"`
	Token          *TokenMetadata           `json:"token_metadata,omitempty"`
	SessionBefore  *SessionObservation      `json:"session_before,omitempty"`
	SessionAfter   *SessionObservation      `json:"session_after,omitempty"`
	RefreshBefore  *RefreshObservation      `json:"refresh_before,omitempty"`
	RefreshAfter   *RefreshObservation      `json:"refresh_after,omitempty"`
	Before         *Round                   `json:"before_logout,omitempty"`
	Logout         *Action                  `json:"admin_logout,omitempty"`
	After          []Round                  `json:"after_logout,omitempty"`
	Summary        map[string]string        `json:"access_observations,omitempty"`
	Final          map[string]ResourceState `json:"final_observer,omitempty"`
	Cleanup        string                   `json:"realm_cleanup,omitempty"`
}

func (e Experiment) Run(ctx context.Context) (report Report) {
	run := RunPrefix + strings.ToLower(rand.Text())
	f := newFixture(run)
	report = Report{SchemaVersion: 1, Scenario: "keycloak_logout", RunID: run, Realm: f.realm,
		Provider: "Keycloak " + Version, Status: "inconclusive"}
	p, err := newProvider(e.Config.URL)
	if err != nil {
		return report.fail("configure local provider", err)
	}
	defer p.client.CloseIdleConnections()
	if e.Config.AdminUsername == "" || e.Config.AdminPassword == "" {
		return report.fail("configure local provider", errors.New("set both local bootstrap-admin environment variables"))
	}
	if err := p.waitReady(ctx); err != nil {
		return report.fail("wait for local Keycloak", err)
	}
	report.MasterReady = utcNow()
	admin, err := p.loginAdmin(ctx, e.Config)
	if err != nil {
		return report.fail("authenticate the disposable provider administrator", err)
	}
	if err := p.verifyVersion(ctx, admin); err != nil {
		return report.fail("verify pinned Keycloak version", err)
	}
	report.VersionChecked = utcNow()
	if err := p.create(ctx, admin, f); err != nil {
		return report.fail("create disposable realm", err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
		defer cancel()
		status, err := p.call(cleanup, http.MethodDelete, adminPath(f.realm), admin, nil, nil)
		report.Cleanup = "unavailable"
		if err == nil && status == http.StatusNoContent {
			report.Cleanup = "deleted"
		}
	}()
	f.userID, err = p.userID(ctx, admin, f)
	if err != nil {
		return report.fail("identify fixture user", err)
	}
	if err := p.discovery(ctx, f.realm); err != nil {
		return report.fail("read fixture OIDC discovery", err)
	}
	verifier, err := p.verifier(ctx, f)
	if err != nil {
		return report.fail("load offline signing keys", err)
	}
	report.RealmReady = utcNow()
	if err := prepareResource(ctx, e.Writer, run); err != nil {
		return report.fail("prepare synthetic PostgreSQL resource", errors.New("database preparation failed"))
	}
	tokens, err := p.loginUser(ctx, f)
	if err != nil {
		return report.fail("issue fixture tokens", err)
	}
	claims, valid := verifier.verify(tokens.Access, time.Now())
	if valid.Outcome != allowed {
		return report.fail("verify initial signed access token", errors.New(valid.Reason))
	}
	if claims.Session == "" {
		return report.fail("verify session claim", errors.New("signed access token did not identify its online session"))
	}
	report.Token = &TokenMetadata{AccessFingerprint: tokenFingerprint(tokens.Access), RefreshFingerprint: tokenFingerprint(tokens.Refresh),
		IssuedAt: claims.IssuedAt.UTC(), ExpiresAt: claims.ExpiresAt.UTC()}
	refreshBefore := p.refresh(ctx, f, tokens.Refresh)
	sessionBefore := p.sessions(ctx, admin, f, claims.Session)
	report.RefreshBefore, report.SessionBefore = &refreshBefore, &sessionBefore
	access := func(ctx context.Context, method string, clock time.Time) Decision {
		if method == introspection {
			return p.introspect(ctx, f, tokens.Access)
		}
		_, decision := verifier.verify(tokens.Access, clock)
		return decision
	}
	before := e.round(ctx, run, 0, tokens.Access, time.Time{}, nil, access)
	report.Before = &before
	if !baselineObserved(report) {
		return report.fail("establish both access, refresh, and original-session controls", nil)
	}

	requested := time.Now()
	status, err := p.call(ctx, http.MethodPost, f.userPath()+"/logout", admin, nil, nil)
	ack := time.Now()
	report.Logout = &Action{RequestAt: requested.UTC(), ReplyAt: ack.UTC(), HTTP: status}
	if err := requireHTTP(status, http.StatusNoContent, err); err != nil {
		return report.fail("acknowledge the Keycloak admin user logout", err)
	}
	post, cancel := context.WithDeadline(ctx, ack.Add(postLogoutBudget))
	defer cancel()
	for i := range postLogoutSamples {
		planned := time.Duration(i) * postLogoutCadence
		if err := waitUntil(post, ack.Add(planned)); err != nil {
			break
		}
		ms := planned.Milliseconds()
		report.After = append(report.After, e.round(post, run, i+1, tokens.Access, ack, &ms, access))
	}
	sessionAfter := p.sessions(ctx, admin, f, claims.Session)
	refreshAfter := p.refresh(ctx, f, tokens.Refresh)
	report.SessionAfter, report.RefreshAfter = &sessionAfter, &refreshAfter
	final, err := Inspect(ctx, e.Reader, run)
	if err == nil {
		report.Final = final
	}
	report.Summary = summarizeAccess(report.After)
	if !postLogoutObserved(report) {
		return report.fail("complete bounded post-logout observations before natural token expiry", nil)
	}
	report.Status = "complete"
	return report
}

func utcNow() *time.Time { now := time.Now().UTC(); return &now }

func (r Report) fail(stage string, err error) Report {
	r.Problem = stage + ": one or more controls were unavailable or inconclusive"
	if err != nil {
		r.Problem = fmt.Sprintf("%s: %v", stage, err)
	}
	return r
}

func waitUntil(ctx context.Context, target time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if delay := time.Until(target); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return ctx.Err()
}

func (e Experiment) round(ctx context.Context, run string, id int, token string, since time.Time, planned *int64,
	validate func(context.Context, string, time.Time) Decision) Round {
	round := Round{ID: id, PlannedOffsetMS: planned}
	for _, method := range []string{offline, introspection} {
		round.Probes = append(round.Probes, e.probe(ctx, run, id, token, method, since,
			func(ctx context.Context, now time.Time) (Decision, func()) { return validate(ctx, method, now), nil }))
	}
	return round
}

func (e Experiment) probe(ctx context.Context, run string, id int, token, method string, since time.Time,
	validate func(context.Context, time.Time) (Decision, func())) Probe {
	return e.observeProbe(ctx, run, id, token, method, since, func(now time.Time) (Decision, time.Time, string) {
		decision, release := validate(ctx, now)
		decided, problem := time.Now().UTC(), ""
		if decision.Outcome == allowed {
			if err := apply(ctx, e.Writer, run, method, id); err != nil {
				problem = "resource write did not acknowledge a new effect"
			}
		}
		if release != nil {
			release()
		}
		return decision, decided, problem
	})
}

func (e Experiment) observeProbe(ctx context.Context, run string, id int, token, method string, since time.Time,
	request func(time.Time) (Decision, time.Time, string)) Probe {
	probe := Probe{Method: method, Fingerprint: tokenFingerprint(token), Decision: Decision{Outcome: unavailable, Reason: "observer_before_missing"}}
	start, err := Inspect(ctx, e.Reader, run)
	before, exists := start[method]
	if err != nil || !exists {
		probe.Problem = "could not read independent state before request"
		return probe
	}
	probe.Before = &before
	now := time.Now()
	probe.Started = now.UTC()
	if !since.IsZero() {
		offset := now.Sub(since).Milliseconds()
		probe.AfterReplyMS = &offset
	}
	probe.Decision, probe.DecisionAt, probe.Problem = request(now)
	states, err := Inspect(ctx, e.Reader, run)
	after, exists := states[method]
	if err != nil || !exists {
		probe.Problem = "could not read independent state after request"
		return probe
	}
	probe.After = &after
	switch {
	case !slices.Contains(before.Effects, id) && after.Counter == before.Counter+1 &&
		slices.Equal(append(slices.Clone(before.Effects), id), after.Effects):
		effect := true
		probe.Effect = &effect
	case !slices.Contains(before.Effects, id) && after.Counter == before.Counter && slices.Equal(before.Effects, after.Effects):
		effect := false
		probe.Effect = &effect
	default:
		probe.Problem = "counter and effect ledger did not reconcile"
	}
	return probe
}

func baselineObserved(r Report) bool {
	if r.Before == nil || len(r.Before.Probes) != 2 || r.SessionBefore.Count == nil || *r.SessionBefore.Count != 1 ||
		!(*r.SessionBefore.OriginalVisible) || r.RefreshBefore.Outcome != "issued" {
		return false
	}
	for _, probe := range r.Before.Probes {
		if probe.Decision.Outcome != allowed || probe.Effect == nil || !*probe.Effect || probe.Problem != "" {
			return false
		}
	}
	return true
}

func postLogoutObserved(r Report) bool {
	if len(r.After) != postLogoutSamples || r.SessionAfter.Count == nil || r.RefreshAfter.Outcome == unavailable || len(r.Final) != 2 {
		return false
	}
	for _, round := range r.After {
		if len(round.Probes) != 2 {
			return false
		}
		for _, probe := range round.Probes {
			if probe.Decision.Outcome == unavailable || probe.Effect == nil || probe.Problem != "" ||
				*probe.Effect != (probe.Decision.Outcome == allowed) || !probe.DecisionAt.Before(r.Token.ExpiresAt) {
				return false
			}
		}
	}
	for _, probe := range r.After[len(r.After)-1].Probes {
		final := r.Final[probe.Method]
		if probe.After == nil || final.Counter != probe.After.Counter || !slices.Equal(final.Effects, probe.After.Effects) {
			return false
		}
	}
	return true
}
