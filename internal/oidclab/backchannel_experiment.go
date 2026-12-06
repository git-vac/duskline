package oidclab

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	controlName    = "unrelated-engineer"
	handoffDelay   = 500 * time.Millisecond
	callbackBudget = 8 * time.Second
)

type BackchannelComparison struct {
	SchemaVersion int               `json:"schema_version"`
	Scenario      string            `json:"scenario"`
	Provider      string            `json:"provider"`
	Cases         []BackchannelCase `json:"cases"`
}

type BackchannelCase struct {
	Variant        string                   `json:"variant"`
	Realm          string                   `json:"realm"`
	Status         string                   `json:"status"`
	Problem        string                   `json:"problem,omitempty"`
	MasterReady    *time.Time               `json:"master_discovery_ready_utc,omitempty"`
	ListenerReady  *time.Time               `json:"rp_listener_ready_utc,omitempty"`
	RealmReady     *time.Time               `json:"realm_and_jwks_ready_utc,omitempty"`
	Subjects       map[string]SubjectResult `json:"subjects,omitempty"`
	Logout         *Action                  `json:"admin_logout,omitempty"`
	Callback       *LogoutReceipt           `json:"callback,omitempty"`
	CallbackState  string                   `json:"callback_state"`
	HTTPAttempts   int                      `json:"callback_http_attempts"`
	HTTPRejections int                      `json:"callback_http_rejections"`
	RejectReason   string                   `json:"last_callback_rejection,omitempty"`
	VisibleAt      *time.Time               `json:"resource_invalidation_visible_utc,omitempty"`
	DelayMS        int64                    `json:"simulated_handoff_delay_ms"`
	ElapsedMS      *int64                   `json:"receipt_to_visibility_ms,omitempty"`
	Replay         string                   `json:"replay_result,omitempty"`
	Checkpoints    []Checkpoint             `json:"checkpoints,omitempty"`
	Cleanup        string                   `json:"realm_cleanup,omitempty"`
}

type SubjectResult struct {
	RunID         string                   `json:"run_id"`
	Fingerprint   string                   `json:"access_fingerprint_sha256_prefix"`
	ExpiresAt     time.Time                `json:"access_expires_at_provider_utc"`
	SessionBefore SessionObservation       `json:"session_before"`
	SessionAfter  *SessionObservation      `json:"session_after,omitempty"`
	Final         map[string]ResourceState `json:"final_observer,omitempty"`
}

type Checkpoint struct {
	Name   string             `json:"name"`
	ID     int                `json:"probe_id"`
	Probes map[string][]Probe `json:"probes_by_subject"`
}

type enrolledSubject struct {
	role, run, access string
	fixture           fixture
	verifier          verifier
	key               sessionKey
}

func (e Experiment) Backchannel(ctx context.Context) BackchannelComparison {
	comparison := BackchannelComparison{SchemaVersion: 1, Scenario: "keycloak_backchannel_logout", Provider: "Keycloak " + Version}
	p, err := newProvider(e.Config.URL)
	if err != nil {
		comparison.Cases = []BackchannelCase{{Status: "inconclusive", CallbackState: "unsampled", Problem: err.Error()}}
		return comparison
	}
	defer p.client.CloseIdleConnections()
	listener, err := listenForLogout(p.base == "http://keycloak:8080", e.Config.CallbackHost)
	if err != nil {
		comparison.Cases = []BackchannelCase{{Status: "inconclusive", CallbackState: "unsampled", Problem: err.Error()}}
		return comparison
	}
	defer listener.server.Close()
	for _, variant := range []string{"immediate", "delayed"} {
		comparison.Cases = append(comparison.Cases, e.backchannelCase(ctx, p, listener, variant))
	}
	return comparison
}

func (r BackchannelComparison) Complete() bool {
	return len(r.Cases) == 2 && r.Cases[0].Status == "complete" && r.Cases[1].Status == "complete" &&
		r.Cases[0].Cleanup == "deleted" && r.Cases[1].Cleanup == "deleted"
}

func (e Experiment) backchannelCase(ctx context.Context, p provider, listener logoutListener, variant string) (result BackchannelCase) {
	root := RunPrefix + "backchannel-" + strings.ToLower(rand.Text())
	f := newFixture(root)
	result = BackchannelCase{Variant: variant, Realm: f.realm, Status: "inconclusive", CallbackState: "unsampled"}
	delayed := variant == "delayed"
	if delayed {
		result.DelayMS = handoffDelay.Milliseconds()
	}
	if e.Config.AdminUsername == "" || e.Config.AdminPassword == "" {
		return result.fail("set the disposable bootstrap administrator environment variables", nil)
	}
	if err := p.waitReady(ctx); err != nil {
		return result.fail("wait for Keycloak discovery", err)
	}
	result.MasterReady = utcNow()
	admin, err := p.loginAdmin(ctx, e.Config)
	if err != nil {
		return result.fail("authenticate the local administrator", err)
	}
	if err := p.verifyVersion(ctx, admin); err != nil {
		return result.fail("verify pinned Keycloak version", err)
	}
	rp := newRelyingParty(delayed)
	path := callbackPath + "/" + root
	listener.mux.Handle(path, rp)
	result.ListenerReady = &listener.ready
	f.callbackURL, f.controlPassword = listener.origin+path, rand.Text()
	if err := p.create(ctx, admin, f); err != nil {
		return result.fail("register the callback in a disposable realm", err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
		defer cancel()
		status, err := p.call(cleanup, http.MethodDelete, adminPath(f.realm), admin, nil, nil)
		result.Cleanup = "unavailable"
		if err == nil && status == http.StatusNoContent {
			result.Cleanup = "deleted"
		}
	}()
	if err := p.discovery(ctx, f.realm); err != nil {
		return result.fail("verify fixture discovery", err)
	}
	subjects, metadata, err := e.enrollPair(ctx, p, admin, f, root)
	if err != nil {
		return result.fail("enroll fixture sessions", err)
	}
	if err := e.setupSessionLedgers(ctx, subjects); err != nil {
		return result.fail("prepare independent resource counters", err)
	}
	result.RealmReady = utcNow()
	result.Subjects = metadata
	rp.enroll(subjects[0].verifier, subjects[0].key, subjects[1].key)
	before := e.checkpoint(ctx, "before_logout", 0, subjects, p, rp.view, time.Time{}, true)
	result.Checkpoints = append(result.Checkpoints, before)
	if !matchesCheckpoint(before, "target", offline, allowed, true) || !matchesCheckpoint(before, "target", introspection, allowed, true) ||
		!matchesCheckpoint(before, "target", sessionOffline, allowed, true) || !allAllowed(before.Probes["control"]) {
		return result.fail("establish all three access baselines", nil)
	}

	result = e.observeLogout(ctx, result, p, admin, rp, subjects)
	for _, subject := range subjects {
		meta := result.Subjects[subject.role]
		observed := p.sessions(ctx, admin, subject.fixture, subject.key.id)
		meta.SessionAfter = &observed
		meta.Final, _ = Inspect(ctx, e.Reader, subject.run)
		result.Subjects[subject.role] = meta
	}
	if result.Problem == "" {
		if result.valid() {
			result.Status = "complete"
		} else {
			result = result.fail("reconcile the observed logout and resource effects", nil)
		}
	}
	return result
}

func (e Experiment) enrollPair(ctx context.Context, p provider, admin string, f fixture, run string) ([]enrolledSubject, map[string]SubjectResult, error) {
	control := f
	control.loginName, control.password = controlName, f.controlPassword
	targetSubject, targetMeta, err := e.enrollSubject(ctx, p, admin, f, run, "target")
	if err != nil {
		return nil, nil, fmt.Errorf("enroll target online session: %w", err)
	}
	controlSubject, controlMeta, err := e.enrollSubject(ctx, p, admin, control, run, "control")
	if err != nil {
		return nil, nil, fmt.Errorf("enroll unrelated online session: %w", err)
	}
	if targetSubject.key.subject == controlSubject.key.subject || targetSubject.key.id == controlSubject.key.id {
		return nil, nil, fmt.Errorf("expected two independent subjects and sessions")
	}
	return []enrolledSubject{targetSubject, controlSubject}, map[string]SubjectResult{"target": targetMeta, "control": controlMeta}, nil
}

func (e Experiment) enrollSubject(ctx context.Context, p provider, admin string, f fixture, run, role string) (enrolledSubject, SubjectResult, error) {
	var err error
	f.userID, err = p.userID(ctx, admin, f)
	if err != nil {
		return enrolledSubject{}, SubjectResult{}, err
	}
	v, err := p.verifier(ctx, f)
	if err != nil {
		return enrolledSubject{}, SubjectResult{}, err
	}
	tokens, err := p.loginUser(ctx, f)
	if err != nil {
		return enrolledSubject{}, SubjectResult{}, err
	}
	claims, decision := v.verify(tokens.Access, time.Now())
	if decision.Outcome != allowed || claims.Session == "" {
		return enrolledSubject{}, SubjectResult{}, fmt.Errorf("signed access token did not bind to an online session")
	}
	observed := p.sessions(ctx, admin, f, claims.Session)
	if observed.Count == nil || *observed.Count != 1 || observed.OriginalVisible == nil || !*observed.OriginalVisible {
		return enrolledSubject{}, SubjectResult{}, fmt.Errorf("administrator could not find the original online session")
	}
	run += "-" + role
	return enrolledSubject{role: role, run: run, access: tokens.Access, fixture: f, verifier: v, key: keyForAccess(claims)},
		SubjectResult{RunID: run, Fingerprint: tokenFingerprint(tokens.Access), ExpiresAt: claims.ExpiresAt.UTC(), SessionBefore: observed}, nil
}

func (e Experiment) setupSessionLedgers(ctx context.Context, subjects []enrolledSubject) error {
	for _, subject := range subjects {
		if err := setupResource(ctx, e.Writer, subject.run, []string{offline, introspection, sessionOffline}); err != nil {
			return fmt.Errorf("could not prepare independent resource counters")
		}
	}
	return nil
}

type adminReply struct {
	action Action
	ack    time.Time
	err    error
}

func (e Experiment) observeLogout(ctx context.Context, r BackchannelCase, p provider, admin string, rp *relyingParty, subjects []enrolledSubject) BackchannelCase {
	post, cancel := context.WithTimeout(ctx, callbackBudget)
	defer cancel()
	replies := make(chan adminReply, 1)
	go func() {
		at := time.Now()
		status, err := p.call(post, http.MethodPost, subjects[0].fixture.userPath()+"/logout", admin, nil, nil)
		reply := time.Now()
		replies <- adminReply{action: Action{RequestAt: at.UTC(), ReplyAt: reply.UTC(), HTTP: status}, ack: reply, err: err}
	}()
	var ack time.Time
	var adminErr error
	var receipt logoutDelivery
	for r.Logout == nil || r.Callback == nil {
		select {
		case reply := <-replies:
			r.Logout, ack = &reply.action, reply.ack
			adminErr = requireHTTP(reply.action.HTTP, http.StatusNoContent, reply.err)
			r.Checkpoints = append(r.Checkpoints, e.checkpoint(post, "after_admin_reply", len(r.Checkpoints), subjects, p, rp.view, ack, true))
		case notify := <-rp.received:
			if notify.evidence.Subject != "target" {
				return r.fail("callback affected the unrelated session", nil)
			}
			r.Callback, receipt, r.CallbackState = &notify.evidence, notify, "verified"
			// Provider-backed introspection here could depend on the still-running
			// admin transaction. This checkpoint samples the two local paths.
			r.Checkpoints = append(r.Checkpoints, e.checkpoint(post, "after_callback_receipt", len(r.Checkpoints), subjects, p, rp.view, ack, false))
		case <-post.Done():
			r.HTTPAttempts, r.HTTPRejections, r.RejectReason = rp.counts()
			if r.Logout == nil {
				select {
				case reply := <-replies:
					r.Logout = &reply.action
				default:
				}
			}
			if r.Callback == nil {
				select {
				case pending := <-rp.received:
					r.Callback, r.CallbackState = &pending.evidence, "verified"
				default:
					r.CallbackState = "missing"
					if r.HTTPRejections != 0 {
						r.CallbackState = "rejected"
					}
				}
			}
			return r.fail("await administrator reply and validated provider callback", post.Err())
		}
	}
	r.HTTPAttempts, r.HTTPRejections, r.RejectReason = rp.counts()
	if adminErr != nil {
		return r.fail("acknowledge administrator logout", adminErr)
	}
	if rp.delay {
		if err := waitUntil(post, receipt.monotonicAt.Add(handoffDelay)); err != nil {
			return r.fail("release simulated notification handoff", err)
		}
		rp.view.invalidate(receipt.key)
	}
	visible := rp.view.invalidatedAt(receipt.key)
	if visible.IsZero() {
		return r.fail("observe the resource server's invalidation", nil)
	}
	visibleUTC, delay := visible.UTC(), visible.Sub(receipt.monotonicAt).Milliseconds()
	r.VisibleAt, r.ElapsedMS = &visibleUTC, &delay
	r.Checkpoints = append(r.Checkpoints, e.checkpoint(post, "after_invalidation_visible", 3, subjects, p, rp.view, ack, true))
	replayed, err := rp.accept(post, receipt.raw, time.Now())
	if err != nil || !replayed.duplicate || rp.view.invalidatedAt(receipt.key) != visible {
		return r.fail("verify duplicate logout is idempotent", nil)
	}
	r.Replay = "duplicate_ignored"
	return r
}

func (e Experiment) checkpoint(ctx context.Context, name string, id int, subjects []enrolledSubject, p provider, view *sessionView,
	ack time.Time, includeIntrospection bool) Checkpoint {
	stage := Checkpoint{Name: name, ID: id, Probes: make(map[string][]Probe)}
	methods := []string{offline, sessionOffline}
	if includeIntrospection {
		methods = append(methods, introspection)
	}
	for _, subject := range subjects {
		for _, method := range methods {
			probeCtx, cancel := context.WithTimeout(ctx, requestTimeout)
			probe := e.probe(probeCtx, subject.run, id, subject.access, method, ack,
				func(ctx context.Context, clock time.Time) (Decision, func()) {
					if method == introspection {
						return p.introspect(ctx, subject.fixture, subject.access), nil
					}
					claims, decision := subject.verifier.verify(subject.access, clock)
					if decision.Outcome != allowed || method == offline {
						return decision, nil
					}
					return view.check(keyForAccess(claims))
				})
			cancel()
			stage.Probes[subject.role] = append(stage.Probes[subject.role], probe)
		}
	}
	return stage
}

func (r BackchannelCase) fail(stage string, err error) BackchannelCase {
	r.Problem = stage + " did not produce the required evidence"
	if err != nil {
		r.Problem = fmt.Sprintf("%s: %v", stage, err)
	}
	return r
}

func matchesCheckpoint(c Checkpoint, role, method, outcome string, effect bool) bool {
	for _, p := range c.Probes[role] {
		if p.Method == method {
			return p.Decision.Outcome == outcome && p.Effect != nil && *p.Effect == effect && p.Problem == ""
		}
	}
	return false
}

func allAllowed(probes []Probe) bool {
	if len(probes) == 0 {
		return false
	}
	for _, p := range probes {
		if p.Decision.Outcome != allowed || p.Effect == nil || !*p.Effect || p.Problem != "" {
			return false
		}
	}
	return true
}

func (r BackchannelCase) valid() bool {
	if len(r.Checkpoints) != 4 || r.Callback == nil || r.Callback.Subject != "target" || r.VisibleAt == nil || r.Replay != "duplicate_ignored" {
		return false
	}
	last := r.Checkpoints[len(r.Checkpoints)-1]
	if !matchesCheckpoint(last, "target", sessionOffline, denied, false) || !allAllowed(last.Probes["control"]) {
		return false
	}
	for role, meta := range r.Subjects {
		if meta.SessionAfter == nil || meta.SessionAfter.OriginalVisible == nil || *meta.SessionAfter.OriginalVisible != (role == "control") || len(meta.Final) != 3 {
			return false
		}
		for _, checkpoint := range r.Checkpoints {
			if role == "control" && !allAllowed(checkpoint.Probes[role]) {
				return false
			}
			for _, p := range checkpoint.Probes[role] {
				if p.Decision.Outcome == unavailable || p.Effect == nil || *p.Effect != (p.Decision.Outcome == allowed) || p.Problem != "" ||
					p.Fingerprint != meta.Fingerprint || !p.DecisionAt.Before(meta.ExpiresAt) {
					return false
				}
			}
		}
		for _, probe := range last.Probes[role] {
			final := meta.Final[probe.Method]
			if probe.After == nil || final.Counter != probe.After.Counter || !slices.Equal(final.Effects, probe.After.Effects) {
				return false
			}
		}
	}
	return r.DelayMS == 0 || (r.ElapsedMS != nil && *r.ElapsedMS >= r.DelayMS &&
		matchesCheckpoint(r.stage("after_callback_receipt"), "target", sessionOffline, allowed, true) &&
		matchesCheckpoint(r.stage("after_admin_reply"), "target", sessionOffline, allowed, true))
}

func (r BackchannelCase) stage(name string) Checkpoint {
	for _, checkpoint := range r.Checkpoints {
		if checkpoint.Name == name {
			return checkpoint
		}
	}
	return Checkpoint{}
}
