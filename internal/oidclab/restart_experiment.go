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

type RestartReport struct {
	SchemaVersion int                      `json:"schema_version"`
	Scenario      string                   `json:"scenario"`
	Provider      string                   `json:"provider"`
	Realm         string                   `json:"realm"`
	Status        string                   `json:"status"`
	Problem       string                   `json:"problem,omitempty"`
	Subjects      map[string]SubjectResult `json:"subjects,omitempty"`
	First         *ResourceBoot            `json:"original_process,omitempty"`
	FirstReady    *time.Time               `json:"original_recovery_ready_utc,omitempty"`
	durableLogoutEvidence
	BeforeExitRead *time.Time    `json:"original_reload_ready_utc,omitempty"`
	Exited         *time.Time    `json:"original_exit_observed_utc,omitempty"`
	Second         *ResourceBoot `json:"replacement_process,omitempty"`
	SecondReady    *time.Time    `json:"replacement_recovery_ready_utc,omitempty"`
	Checkpoints    []Checkpoint  `json:"checkpoints,omitempty"`
	Cleanup        string        `json:"realm_cleanup,omitempty"`
}

type durableLogoutEvidence struct {
	Logout        *Action        `json:"admin_logout,omitempty"`
	Callback      *LogoutReceipt `json:"callback,omitempty"`
	CallbackState string         `json:"callback_state"`
	Durable       *durableLogout `json:"durable_invalidation,omitempty"`
	Observed      *time.Time     `json:"independent_durable_read_utc,omitempty"`
}

func (e Experiment) Restart(ctx context.Context, dbURL string) (report RestartReport) {
	root := RunPrefix + "restart-" + strings.ToLower(rand.Text())
	f := newFixture(root)
	report = RestartReport{SchemaVersion: 1, Scenario: "keycloak_restart_recovery", Provider: "Keycloak " + Version,
		Realm: f.realm, Status: "inconclusive", durableLogoutEvidence: durableLogoutEvidence{CallbackState: "unsampled"}}
	p, err := newProvider(e.Config.URL)
	if err != nil {
		return report.fail(err.Error())
	}
	defer p.client.CloseIdleConnections()
	listener, err := listenForLogout(p.base == "http://keycloak:8080", e.Config.CallbackHost)
	if err != nil {
		return report.fail(err.Error())
	}
	defer listener.server.Close()
	if err := p.waitReady(ctx); err != nil {
		return report.fail("Keycloak discovery was unavailable")
	}
	admin, err := p.loginAdmin(ctx, e.Config)
	if err != nil || p.verifyVersion(ctx, admin) != nil {
		return report.fail("could not authenticate the administrator or confirm the pinned Keycloak version")
	}
	fixture, problem := e.prepareDurableFixture(ctx, p, admin, listener, f, root, []string{""})
	if fixture.cleanup != nil {
		defer func() { report.Cleanup = fixture.cleanup() }()
	}
	if problem != "" {
		return report.fail(problem)
	}
	subjects := fixture.subjects
	report.Subjects = fixture.metadata

	recoverRequest := resourceRequest{Op: "recover", Provider: p.base, Realm: f.realm, Cohort: root}
	first, err := startResource(ctx, dbURL, "")
	if err != nil {
		return report.fail(err.Error())
	}
	defer first.stop()
	report.First = &first.boot
	report.FirstReady, err = recoverResource(ctx, first, recoverRequest)
	if err != nil {
		return report.fail(err.Error())
	}
	before := e.restartCheckpoint(ctx, "before_logout", 0, subjects, first)
	report.Checkpoints = append(report.Checkpoints, before)
	if !restartStage(before, allowed, allowed, "signature_and_restored_session_valid", "signature_and_restored_session_valid") {
		return report.fail("could not establish committed pre-logout work for both sessions")
	}
	if problem := e.confirmDurableLogout(ctx, &report.durableLogoutEvidence, fixture, p, admin, root); problem != "" {
		return report.fail(problem)
	}

	report.BeforeExitRead, err = recoverResource(ctx, first, recoverRequest)
	if err != nil {
		return report.fail(err.Error())
	}
	preExit := e.restartCheckpoint(ctx, "after_commit_before_exit", 1, subjects, first)
	report.Checkpoints = append(report.Checkpoints, preExit)
	if !restartStage(preExit, denied, allowed, "durable_session_invalidated", "signature_and_restored_session_valid") {
		return report.fail("original resource did not enforce the durable invalidation before exit")
	}
	if err := first.stop(); err != nil {
		return report.fail(err.Error())
	}
	report.Exited = utcNow()
	second, err := startResource(ctx, dbURL, "")
	if err != nil {
		return report.fail(err.Error())
	}
	defer second.stop()
	report.Second = &second.boot
	// Hold the startup read until both requests exercise the real unavailable
	// decision path in the replacement process.
	starting := e.restartCheckpoint(ctx, "after_boot_before_recovery", 2, subjects, second)
	report.Checkpoints = append(report.Checkpoints, starting)
	if !restartStage(starting, unavailable, unavailable, "session_recovery_unavailable", "session_recovery_unavailable") {
		return report.fail("resource did not withhold effects during startup")
	}
	report.SecondReady, err = recoverResource(ctx, second, recoverRequest)
	if err != nil {
		return report.fail(err.Error())
	}
	last := e.restartCheckpoint(ctx, "after_recovery", 3, subjects, second)
	report.Checkpoints = append(report.Checkpoints, last)
	if !restartStage(last, denied, allowed, "durable_session_invalidated", "signature_and_restored_session_valid") {
		return report.fail("replacement resource did not restore the expected authorization decisions")
	}
	for _, subject := range subjects {
		meta := report.Subjects[subject.role]
		observed, err := Inspect(ctx, e.Reader, subject.run)
		if err != nil {
			return report.fail("final independent effect ledger was unavailable")
		}
		meta.Final = map[string]ResourceState{sessionOffline: observed[sessionOffline]}
		report.Subjects[subject.role] = meta
	}
	if !report.valid() {
		return report.fail("could not reconcile restart ordering, token validity, and independent effects")
	}
	report.Status = "complete"
	return report
}

type durableFixture struct {
	rp       *relyingParty
	subjects []enrolledSubject
	metadata map[string]SubjectResult
	cleanup  func() string
}

func (e Experiment) prepareDurableFixture(ctx context.Context, p provider, admin string, listener logoutListener,
	f fixture, root string, replicas []string) (durableFixture, string) {
	state := durableFixture{rp: newRelyingParty(false)}
	path := callbackPath + "/" + root
	listener.mux.Handle(path, state.rp)
	f.callbackURL, f.controlPassword = listener.origin+path, rand.Text()
	if err := p.create(ctx, admin, f); err != nil {
		return state, "could not register the disposable realm and callback"
	}
	state.cleanup = func() string {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
		defer cancel()
		status, err := p.call(cleanup, http.MethodDelete, adminPath(f.realm), admin, nil, nil)
		if err == nil && status == http.StatusNoContent {
			return "deleted"
		}
		return "unavailable"
	}
	if err := p.discovery(ctx, f.realm); err != nil {
		return state, "disposable realm discovery was unavailable"
	}
	subjects, metadata, err := e.enrollPair(ctx, p, admin, f, root)
	if err != nil {
		return state, "could not enroll two independently authenticated sessions"
	}
	for _, replica := range replicas {
		if err := e.setupSessionLedgers(ctx, replicaSubjects(subjects, replica)); err != nil {
			return state, err.Error()
		}
	}
	store := restartStore{db: e.Writer, cohort: root}
	if err := store.seed(ctx, subjects); err != nil {
		return state, "could not seed both durable sessions with PostgreSQL fsync enabled"
	}
	state.subjects, state.metadata = subjects, metadata
	state.rp.persist = store.invalidate
	state.rp.enroll(subjects[0].verifier, subjects[0].key, subjects[1].key)
	return state, ""
}

func (e Experiment) confirmDurableLogout(ctx context.Context, report *durableLogoutEvidence, fixture durableFixture, p provider, admin, root string) string {
	post, cancel := context.WithTimeout(ctx, callbackBudget)
	defer cancel()
	target, control := fixture.subjects[0], fixture.subjects[1]
	rp := fixture.rp
	start := time.Now().UTC()
	status, err := p.call(post, http.MethodPost, target.fixture.userPath()+"/logout", admin, nil, nil)
	report.Logout = &Action{RequestAt: start, ReplyAt: time.Now().UTC(), HTTP: status}
	select {
	case receipt := <-rp.received:
		report.Callback, report.Durable, report.CallbackState = &receipt.evidence, receipt.durable, "verified"
	case <-post.Done():
		_, rejections, reason := rp.counts()
		report.CallbackState = "missing"
		if rejections != 0 {
			report.CallbackState = "rejected"
		}
		if reason == errLogoutPersistence.Error() {
			report.CallbackState = "persistence_unavailable"
		}
		return "no durable callback was observed within the logout budget"
	}
	if err != nil || status != http.StatusNoContent || report.Callback.Subject != target.role || report.Durable == nil {
		return "administrator response and durable callback did not confirm target logout"
	}
	stored, err := (restartStore{db: e.Reader, cohort: root}).load(post, target.key.issuer)
	if err != nil || !stored[target.key].invalidated.Equal(report.Durable.RecordedAt) || stored[control.key].run != control.run ||
		!stored[control.key].invalidated.IsZero() {
		return "independent database read did not confirm the target-only invalidation"
	}
	report.Observed = utcNow()
	for _, subject := range fixture.subjects {
		meta := fixture.metadata[subject.role]
		after := p.sessions(post, admin, subject.fixture, subject.key.id)
		meta.SessionAfter = &after
		fixture.metadata[subject.role] = meta
		if after.OriginalVisible == nil || *after.OriginalVisible != (subject.role == "control") {
			return "provider state did not confirm target removal and control survival"
		}
	}
	return ""
}

func recoverResource(ctx context.Context, p *resourceProcess, request resourceRequest) (*time.Time, error) {
	reply, err := p.exchange(ctx, &request)
	if err != nil {
		return nil, err
	}
	if reply.ReadyAt == nil || reply.Problem != "" {
		return nil, fmt.Errorf("resource recovery readiness was unavailable: %s", reply.Problem)
	}
	return reply.ReadyAt, nil
}

func (e Experiment) restartCheckpoint(ctx context.Context, name string, id int, subjects []enrolledSubject, process *resourceProcess) Checkpoint {
	stage := Checkpoint{Name: name, ID: id, Probes: make(map[string][]Probe, len(subjects))}
	for _, subject := range subjects {
		probeCtx, cancel := context.WithTimeout(ctx, 3*requestTimeout)
		probe := e.observeProbe(probeCtx, subject.run, id, subject.access, sessionOffline, time.Time{}, func(time.Time) (Decision, time.Time, string) {
			reply, err := process.exchange(probeCtx, &resourceRequest{Op: "probe", Token: subject.access, ProbeID: id})
			if err != nil {
				return Decision{Outcome: unavailable, Reason: "resource_process_unavailable"}, time.Now().UTC(), err.Error()
			}
			return reply.Decision, reply.DecisionAt, reply.Problem
		})
		cancel()
		stage.Probes[subject.role] = []Probe{probe}
	}
	return stage
}

func (r RestartReport) fail(problem string) RestartReport {
	r.Status, r.Problem = "inconclusive", problem
	return r
}

func (r RestartReport) Complete() bool { return r.Status == "complete" && r.Cleanup == "deleted" }

func restartStage(stage Checkpoint, target, control, targetReason, controlReason string) bool {
	matches := func(role, outcome, reason string) bool {
		probes := stage.Probes[role]
		return len(probes) == 1 && probes[0].Decision.Reason == reason && matchesCheckpoint(stage, role, sessionOffline, outcome, outcome == allowed)
	}
	return matches("target", target, targetReason) && matches("control", control, controlReason)
}

func (r RestartReport) valid() bool {
	if r.First == nil || r.Second == nil || r.First.Instance == r.Second.Instance || r.FirstReady == nil || r.Logout == nil || r.Callback == nil ||
		r.Durable == nil || r.Observed == nil || r.BeforeExitRead == nil || r.Exited == nil || r.SecondReady == nil || len(r.Checkpoints) != 4 || len(r.Subjects) != 2 {
		return false
	}
	ordered := []time.Time{r.First.StartedAt, *r.FirstReady, r.Logout.RequestAt, r.Callback.At, r.Durable.VerifiedAt, r.Durable.CommitAck,
		r.Callback.AcceptedAt, *r.Observed, *r.BeforeExitRead, *r.Exited, r.Second.StartedAt, *r.SecondReady}
	for i := 1; i < len(ordered); i++ {
		if ordered[i].Before(ordered[i-1]) {
			return false
		}
	}
	for role, meta := range r.Subjects {
		for i, checkpoint := range r.Checkpoints {
			for _, probe := range checkpoint.Probes[role] {
				if probe.Fingerprint != meta.Fingerprint || !probe.DecisionAt.Before(meta.ExpiresAt) || probe.After == nil ||
					(i == 0 && probe.DecisionAt.After(r.Logout.RequestAt)) || (i == 1 && (probe.DecisionAt.Before(*r.BeforeExitRead) || probe.DecisionAt.After(*r.Exited))) ||
					(i == 2 && (probe.DecisionAt.Before(r.Second.StartedAt) || probe.DecisionAt.After(*r.SecondReady))) ||
					(i == 3 && probe.DecisionAt.Before(*r.SecondReady)) {
					return false
				}
			}
		}
		want := []int{0}
		if role == "control" {
			want = []int{0, 1, 3}
		}
		final := meta.Final[sessionOffline]
		if final.Counter != len(want) || !slices.Equal(final.Effects, want) {
			return false
		}
	}
	return !r.Logout.ReplyAt.After(*r.Observed)
}
