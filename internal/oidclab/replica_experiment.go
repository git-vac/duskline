package oidclab

import (
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"time"
)

const propagationBudget = 15 * time.Second

var replicaIDs = []string{replicaA, replicaB}

type ReplicaComparison struct {
	SchemaVersion int           `json:"schema_version"`
	Scenario      string        `json:"scenario"`
	Provider      string        `json:"provider"`
	Problem       string        `json:"problem,omitempty"`
	Cases         []ReplicaCase `json:"cases,omitempty"`
}

type ReplicaCase struct {
	Realm    string                      `json:"realm"`
	Status   string                      `json:"status"`
	Problem  string                      `json:"problem,omitempty"`
	Leading  string                      `json:"first_replica"`
	Delayed  string                      `json:"held_replica"`
	Subjects map[string]replicaSubject   `json:"subjects,omitempty"`
	Replicas map[string]*replicaEvidence `json:"replicas"`
	durableLogoutEvidence
	HoldAt    *time.Time `json:"barrier_held_at_utc,omitempty"`
	ReleaseAt *time.Time `json:"barrier_released_at_utc,omitempty"`
	BothReady *time.Time `json:"both_visibility_acknowledged_at_utc,omitempty"`
	Cleanup   string     `json:"realm_cleanup,omitempty"`
}

type replicaSubject struct {
	Fingerprint string              `json:"access_fingerprint_sha256_prefix"`
	ExpiresAt   time.Time           `json:"access_expires_at_provider_utc"`
	Before      SessionObservation  `json:"provider_session_before"`
	After       *SessionObservation `json:"provider_session_after,omitempty"`
}

type replicaEvidence struct {
	Boot        ResourceBoot             `json:"process"`
	ReadyAt     *time.Time               `json:"initial_view_ready_at_utc,omitempty"`
	Delivery    *deliveryAttempt         `json:"invalidation_delivery,omitempty"`
	Checkpoints []Checkpoint             `json:"checkpoints,omitempty"`
	Ledgers     map[string]replicaLedger `json:"ledgers"`
	Window      *replicaWindow           `json:"target_observed_window,omitempty"`
}

type deliveryAttempt struct {
	SentAt  time.Time        `json:"coordinator_sent_at_utc"`
	Receipt *replicaDelivery `json:"replica_receipt,omitempty"`
	Problem string           `json:"problem,omitempty"`
}

type replicaLedger struct {
	RunID string         `json:"run_id"`
	Final *ResourceState `json:"final_observer,omitempty"`
}

type replicaWindow struct {
	LastSuccess observedProbe `json:"last_observed_success"`
	FirstDenial observedProbe `json:"first_confirmed_denial"`
}

type observedProbe struct {
	ID         int       `json:"probe_id"`
	DecisionAt time.Time `json:"decision_recorded_at_utc"`
}

func (e Experiment) Replicas(ctx context.Context, dbURL string) ReplicaComparison {
	r := ReplicaComparison{SchemaVersion: 1, Scenario: "keycloak_replica_logout", Provider: "Keycloak " + Version}
	p, err := newProvider(e.Config.URL)
	if err != nil {
		r.Problem = err.Error()
		return r
	}
	defer p.client.CloseIdleConnections()
	listener, err := listenForLogout(p.base == "http://keycloak:8080", e.Config.CallbackHost)
	if err != nil {
		r.Problem = err.Error()
		return r
	}
	defer listener.server.Close()
	if err := p.waitReady(ctx); err != nil {
		r.Problem = "Keycloak discovery was unavailable"
		return r
	}
	admin, err := p.loginAdmin(ctx, e.Config)
	if err != nil || p.verifyVersion(ctx, admin) != nil {
		r.Problem = "could not authenticate the administrator or confirm the pinned Keycloak version"
		return r
	}
	r.Cases = append(r.Cases, e.replicaCase(ctx, dbURL, p, admin, listener, replicaA, replicaB))
	r.Cases = append(r.Cases, e.replicaCase(ctx, dbURL, p, admin, listener, replicaB, replicaA))
	return r
}

func (r ReplicaComparison) Complete() bool {
	return len(r.Cases) == 2 && r.Cases[0].Realm != r.Cases[1].Realm && r.Cases[0].Delayed != r.Cases[1].Delayed &&
		r.Cases[0].Status == "complete" && r.Cases[1].Status == "complete" && r.Cases[0].Cleanup == "deleted" && r.Cases[1].Cleanup == "deleted"
}

func (e Experiment) replicaCase(ctx context.Context, dbURL string, p provider, admin string, listener logoutListener,
	leading, delayed string) (r ReplicaCase) {
	root := RunPrefix + "replicas-" + strings.ToLower(rand.Text())
	f := newFixture(root)
	r = ReplicaCase{Realm: f.realm, Status: "inconclusive", Leading: leading, Delayed: delayed,
		Replicas: make(map[string]*replicaEvidence), durableLogoutEvidence: durableLogoutEvidence{CallbackState: "unsampled"}}
	fixture, problem := e.prepareDurableFixture(ctx, p, admin, listener, f, root, replicaIDs)
	if fixture.cleanup != nil {
		defer func() { r.Cleanup = fixture.cleanup() }()
	}
	if problem != "" {
		return r.fail(problem)
	}
	r.Subjects = replicaSubjectsEvidence(fixture.metadata)
	processes := make(map[string]*resourceProcess, 2)
	recovery := resourceRequest{Op: "recover", Provider: p.base, Realm: f.realm, Cohort: root}
	for _, id := range replicaIDs {
		process, err := startResource(ctx, dbURL, id)
		if err != nil {
			return r.fail(id + ": " + err.Error())
		}
		defer process.stop()
		processes[id] = process
		evidence := &replicaEvidence{Boot: process.boot, Ledgers: make(map[string]replicaLedger, 2)}
		for _, subject := range replicaSubjects(fixture.subjects, id) {
			evidence.Ledgers[subject.role] = replicaLedger{RunID: subject.run}
		}
		r.Replicas[id] = evidence
		evidence.ReadyAt, err = recoverResource(ctx, process, recovery)
		if err != nil {
			return r.fail(id + ": " + err.Error())
		}
	}
	e.replicaCheckpoint(ctx, &r, processes, fixture.subjects, "before_logout", 0)
	if !r.matchedStage(0, allowed, allowed) {
		return r.fail("both replicas must independently commit work for both sessions before logout")
	}
	problem = e.confirmDurableLogout(ctx, &r.durableLogoutEvidence, fixture, p, admin, root)
	r.Subjects = replicaSubjectsEvidence(fixture.metadata)
	if problem != "" {
		return r.fail(problem)
	}

	propagate, cancel := context.WithTimeout(ctx, propagationBudget)
	request := resourceRequest{Op: "propagate", SessionRun: fixture.subjects[0].run, RecordedAt: r.Durable.RecordedAt}
	release := make(chan struct{})
	pending := make(chan deliveryAttempt, 1)
	done := make(chan struct{})
	defer func() {
		cancel()
		<-done
	}()
	r.HoldAt = utcNow()
	go func() {
		defer close(done)
		if awaitReplicaRelease(propagate, release) {
			pending <- sendReplicaDelivery(propagate, processes[delayed], request)
		}
	}()
	first := sendReplicaDelivery(propagate, processes[leading], request)
	r.Replicas[leading].Delivery = &first
	if !first.visible() {
		return r.fail(leading + ": invalidation visibility was unavailable")
	}
	e.replicaCheckpoint(propagate, &r, processes, fixture.subjects, "one_replica_applied", 1)
	if !r.matchedStage(1, denied, allowed) {
		return r.fail("could not establish different target decisions while holding one delivery")
	}
	r.ReleaseAt = utcNow()
	close(release)
	select {
	case delivery := <-pending:
		r.Replicas[delayed].Delivery = &delivery
		if !delivery.visible() {
			return r.fail(delayed + ": invalidation visibility was unavailable")
		}
	case <-propagate.Done():
		return r.fail("held delivery did not acknowledge visibility within the propagation budget")
	}
	r.BothReady = utcNow()
	e.replicaCheckpoint(propagate, &r, processes, fixture.subjects, "both_replicas_applied", 2)
	if !r.matchedStage(2, denied, denied) {
		return r.fail("could not confirm target denial and unrelated success on both replicas")
	}
	for _, id := range replicaIDs {
		evidence := r.Replicas[id]
		for _, role := range []string{"target", "control"} {
			ledger := evidence.Ledgers[role]
			states, err := Inspect(propagate, e.Reader, ledger.RunID)
			state, present := states[sessionOffline]
			if err != nil || !present {
				return r.fail(id + ": final independent " + role + " ledger was unavailable")
			}
			ledger.Final = &state
			evidence.Ledgers[role] = ledger
		}
	}
	if !r.reconcile() {
		return r.fail("could not reconcile observed ordering, original token validity, and per-replica effects")
	}
	r.Status = "complete"
	return r
}

func replicaSubjects(subjects []enrolledSubject, replica string) []enrolledSubject {
	scoped := slices.Clone(subjects)
	for i := range scoped {
		scoped[i].run = replicaRun(scoped[i].run, replica)
	}
	return scoped
}

func replicaSubjectsEvidence(subjects map[string]SubjectResult) map[string]replicaSubject {
	evidence := make(map[string]replicaSubject, len(subjects))
	for role, subject := range subjects {
		evidence[role] = replicaSubject{subject.Fingerprint, subject.ExpiresAt, subject.SessionBefore, subject.SessionAfter}
	}
	return evidence
}

func awaitReplicaRelease(ctx context.Context, release <-chan struct{}) bool {
	select {
	case <-ctx.Done():
		return false
	case <-release:
		return ctx.Err() == nil
	}
}

func sendReplicaDelivery(ctx context.Context, process *resourceProcess, request resourceRequest) deliveryAttempt {
	attempt := deliveryAttempt{SentAt: time.Now().UTC()}
	reply, err := process.exchange(ctx, &request)
	if err != nil {
		attempt.Problem = err.Error()
		return attempt
	}
	attempt.Receipt, attempt.Problem = reply.Delivery, reply.Problem
	return attempt
}

func (a deliveryAttempt) visible() bool {
	return a.Problem == "" && a.Receipt != nil && a.Receipt.Visible != nil
}

func (e Experiment) replicaCheckpoint(ctx context.Context, r *ReplicaCase, processes map[string]*resourceProcess,
	subjects []enrolledSubject, name string, id int) {
	for _, replica := range replicaIDs {
		evidence := r.Replicas[replica]
		checkpoint := e.restartCheckpoint(ctx, name, id, replicaSubjects(subjects, replica), processes[replica])
		evidence.Checkpoints = append(evidence.Checkpoints, checkpoint)
	}
}

func (r ReplicaCase) fail(problem string) ReplicaCase {
	r.Problem = problem
	return r
}

func (r ReplicaCase) matchedStage(stage int, leading, delayed string) bool {
	for id, target := range map[string]string{r.Leading: leading, r.Delayed: delayed} {
		reason := "signature_and_restored_session_valid"
		if target == denied {
			reason = "durable_session_invalidated"
		}
		if !restartStage(r.Replicas[id].Checkpoints[stage], target, allowed, reason, "signature_and_restored_session_valid") {
			return false
		}
	}
	return true
}

func (r ReplicaCase) reconcile() bool {
	first, held := r.Replicas[r.Leading], r.Replicas[r.Delayed]
	if first.Boot.Instance == held.Boot.Instance || first.Boot.PID == held.Boot.PID {
		return false
	}
	ordered := []time.Time{r.Logout.RequestAt, r.Callback.At, r.Durable.VerifiedAt, r.Durable.CommitAck, r.Callback.AcceptedAt, *r.Observed,
		*r.HoldAt, first.Delivery.SentAt, first.Delivery.Receipt.Received, *first.Delivery.Receipt.Visible, *r.ReleaseAt,
		held.Delivery.SentAt, held.Delivery.Receipt.Received, *held.Delivery.Receipt.Visible, *r.BothReady}
	for i := 1; i < len(ordered); i++ {
		if ordered[i].Before(ordered[i-1]) {
			return false
		}
	}
	if r.Logout.ReplyAt.After(*r.Observed) {
		return false
	}
	for id, replica := range r.Replicas {
		for role, subject := range r.Subjects {
			var effects []int
			for i, checkpoint := range replica.Checkpoints {
				probe := checkpoint.Probes[role][0]
				if probe.Fingerprint != subject.Fingerprint || !probe.DecisionAt.Before(subject.ExpiresAt) ||
					(i == 0 && (probe.Started.Before(*replica.ReadyAt) || probe.DecisionAt.After(r.Logout.RequestAt))) ||
					(i == 1 && (probe.Started.Before(*first.Delivery.Receipt.Visible) || probe.DecisionAt.After(*r.ReleaseAt))) ||
					(i == 2 && probe.Started.Before(*r.BothReady)) {
					return false
				}
				if *probe.Effect {
					effects = append(effects, checkpoint.ID)
				}
			}
			final := replica.Ledgers[role].Final
			if final.Counter != len(effects) || !slices.Equal(final.Effects, effects) {
				return false
			}
		}
		window, ok := observedReplicaWindow(replica.Checkpoints)
		if !ok || (id == r.Leading && (window.LastSuccess.ID != 0 || window.FirstDenial.ID != 1)) ||
			(id == r.Delayed && (window.LastSuccess.ID != 1 || window.FirstDenial.ID != 2)) {
			return false
		}
		replica.Window = &window
	}
	return true
}

func observedReplicaWindow(checkpoints []Checkpoint) (replicaWindow, bool) {
	var result replicaWindow
	seenSuccess, seenDenial := false, false
	for _, checkpoint := range checkpoints {
		probes := checkpoint.Probes["target"]
		if len(probes) != 1 || probes[0].Effect == nil || probes[0].Problem != "" {
			return replicaWindow{}, false
		}
		p := probes[0]
		point := observedProbe{checkpoint.ID, p.DecisionAt}
		switch {
		case p.Decision.Outcome == allowed && *p.Effect && !seenDenial:
			result.LastSuccess, seenSuccess = point, true
		case p.Decision.Outcome == denied && p.Decision.Reason == "durable_session_invalidated" && !*p.Effect && seenSuccess:
			if !seenDenial {
				result.FirstDenial, seenDenial = point, true
			}
		default:
			return replicaWindow{}, false
		}
	}
	return result, seenSuccess && seenDenial
}
