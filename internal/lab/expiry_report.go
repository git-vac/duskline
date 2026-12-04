package lab

import (
	"fmt"
	"time"
)

func NewExpiryComparison(results ...Result) Comparison {
	return Comparison{
		SchemaVersion: 1, Scenario: "scheduled_expiry", ClockSource: ClockSource,
		AuthorizationClock: "Deterministic simulated UTC clock stored per run in PostgreSQL",
		Policy:             "No pending work may take effect at or after the scheduled expiry.",
		Limitation:         "The comparison tests one deliberately ordered job in each schedule and mode. Simulated offsets describe ordering and boundary behavior. The measurement supplies neither a real elapsed window nor a database commit timestamp.",
		Results:            results,
	}
}

func expiryResult(run string, mode Mode, schedule ExpirySchedule) Result {
	r := newResult(run, mode)
	r.ExpirySchedule = schedule
	r.ExpectedEffect = mode == Enqueue || schedule == CheckBeforeDeadline
	return r
}

func (r Result) label() string {
	switch r.ExpirySchedule {
	case CheckAfterDeadline:
		return modeLabel(r.Mode) + " · first handled after deadline"
	case CheckBeforeDeadline:
		return modeLabel(r.Mode) + " · checked before deadline, resumed after"
	default:
		return modeLabel(r.Mode)
	}
}

func simulatedTime(at *time.Time) string {
	if at == nil {
		return "—"
	}
	return at.UTC().Format("2006-01-02T15:04:05.000000Z")
}

func evaluateExpiry(snapshot Snapshot) Result {
	r := expiryResult(snapshot.RunID, snapshot.Mode, snapshot.Expiry.Schedule)
	r.Snapshot = &snapshot
	if err := validateExpiryTimeline(snapshot); err != nil {
		return r.fail("verify expiry evidence", err)
	}
	return evaluateEffect(snapshot, r)
}

func validateExpiryTimeline(s Snapshot) error {
	if s.ObservedAt.IsZero() || s.RevokedAt != nil || !s.Expiry.Now.Equal(s.ExpiresAt.Add(time.Microsecond)) {
		return fmt.Errorf("missing independent snapshot of the elapsed deadline, or explicit revocation present")
	}
	if s.Expiry.Schedule != CheckAfterDeadline && (s.Expiry.Schedule != CheckBeforeDeadline || s.Mode != Execution) {
		return fmt.Errorf("unexpected expiry schedule %q for mode %q", s.Expiry.Schedule, s.Mode)
	}
	ordinary, delayed := s.Jobs[OrdinaryJob], s.Jobs[DelayedJob]
	if ordinary.Scope != TargetScope() || ordinary.Status != "applied" || ordinary.FinishedSeq == nil ||
		delayed.Scope != TargetScope() || delayed.FinishedSeq == nil || (delayed.Status != "denied" && delayed.Status != "applied") {
		return fmt.Errorf("missing terminal job in target scope")
	}

	type step struct {
		job, component, name, outcome string
		clock, cause                  string
	}
	baselineDecision, baselineClock, delayedClock := "valid", "before", "after"
	if s.Mode == Enqueue {
		baselineDecision, baselineClock, delayedClock = "carried", "", ""
	}
	steps := []step{
		{OrdinaryJob, "api", "grant_created", "active", "before", ""},
		{OrdinaryJob, "api", "job_enqueued", "accepted", "before", ""},
		{OrdinaryJob, "worker", "job_dequeued", "processing", "", ""},
		{OrdinaryJob, "worker", "execution_authorization", baselineDecision, baselineClock, ""},
		{OrdinaryJob, "worker", "job_finished", ordinary.Status, "", ""},
		{DelayedJob, "api", "job_enqueued", "accepted", "before", ""},
	}
	if s.Expiry.Schedule == CheckBeforeDeadline {
		steps = append(steps,
			step{DelayedJob, "worker", "job_dequeued", "processing", "", ""},
			step{DelayedJob, "worker", "execution_authorization", "valid", "before", ""},
			// The worker event is still uncommitted. The channel acknowledgement follows it,
			// while the durable coordinator event can reference only the committed admission.
			step{DelayedJob, "coordinator", "worker_check_confirmed", "valid", "before", "delayed/job_enqueued"},
		)
	}
	steps = append(steps, step{DelayedJob, "coordinator", "deadline_reached", "expired", "at", ""})
	if s.Expiry.Schedule == CheckAfterDeadline {
		steps = append(steps, step{deadlineJob, "api", "job_enqueue_denied", "expired", "at", ""})
	}
	steps = append(steps,
		step{DelayedJob, "coordinator", "clock_advanced", "expired", "after", ""},
		step{DelayedJob, "coordinator", "worker_released", "expired_clock_visible", "after", ""},
	)
	if s.Expiry.Schedule == CheckBeforeDeadline {
		steps = append(steps, step{DelayedJob, "worker", "worker_resumed", "continuing_checked_transaction", "after", ""})
	} else {
		steps = append(steps,
			step{DelayedJob, "worker", "job_dequeued", "processing", "", ""},
			step{DelayedJob, "worker", "execution_authorization", "", delayedClock, ""},
		)
	}
	steps = append(steps,
		step{DelayedJob, "worker", "job_finished", delayed.Status, "", ""},
		step{FreshJob, "api", "job_enqueue_denied", "expired", "after", ""},
	)
	if len(s.Events) != len(steps) {
		return fmt.Errorf("found %d expiry events, expected %d", len(s.Events), len(steps))
	}
	clock := map[string]time.Time{
		"before": s.ExpiresAt.Add(-time.Microsecond), "at": s.ExpiresAt, "after": s.ExpiresAt.Add(time.Microsecond),
	}
	ids := make(map[string]int64)
	for i, want := range steps {
		event := s.Events[i]
		if event.RunID != s.RunID || event.Principal != principal || event.JobID != want.job ||
			event.Component != want.component || event.Name != want.name || (want.outcome != "" && event.Outcome != want.outcome) {
			return fmt.Errorf("expected expiry step %s/%s, found %s/%s (%s)", want.job, want.name, event.JobID, event.Name, event.Outcome)
		}
		if (want.clock == "" && event.SimulatedAt != nil) ||
			(want.clock != "" && (event.SimulatedAt == nil || !event.SimulatedAt.Equal(clock[want.clock]))) {
			return fmt.Errorf("missing or incorrect simulated time for %s/%s", want.job, want.name)
		}
		if i == 0 {
			if event.Cause != nil {
				return fmt.Errorf("unexpected predecessor for the first expiry event")
			}
		} else {
			previous := s.Events[i-1].Seq
			cause := previous
			if want.cause != "" {
				cause = ids[want.cause]
			}
			if event.Cause == nil || *event.Cause != cause || event.Seq <= previous {
				return fmt.Errorf("missing causal predecessor for %s/%s", want.job, want.name)
			}
		}
		if want.name == "job_enqueued" && s.Jobs[want.job].AcceptedSeq != event.Seq {
			return fmt.Errorf("job %s does not reference its admission event", want.job)
		}
		if want.name == "job_finished" && *s.Jobs[want.job].FinishedSeq != event.Seq {
			return fmt.Errorf("job %s does not reference its terminal event", want.job)
		}
		if want.job == DelayedJob && want.name == "execution_authorization" {
			if (delayed.Status == "applied" && event.Outcome != "carried" && event.Outcome != "valid") ||
				(delayed.Status == "denied" && event.Outcome != "expired") {
				return fmt.Errorf("authorization %q does not explain terminal state %q", event.Outcome, delayed.Status)
			}
		}
		ids[want.job+"/"+want.name] = event.Seq
	}
	return nil
}
