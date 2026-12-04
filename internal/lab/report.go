package lab

import (
	"fmt"
	"strings"
)

const (
	Policy      = "No pending work may take effect after revocation."
	ClockSource = "PostgreSQL clock_timestamp() in UTC"
	Limitation  = "One intentionally ordered delayed job per mode. The comparison establishes causal order and committed state for those jobs. A last-success time or an estimate of the revocation window would require repeated, timed probes."
)

type Comparison struct {
	SchemaVersion      int      `json:"schema_version"`
	Scenario           string   `json:"scenario"`
	Policy             string   `json:"policy"`
	ClockSource        string   `json:"clock_source"`
	AuthorizationClock string   `json:"authorization_clock,omitempty"`
	Limitation         string   `json:"limitation"`
	Results            []Result `json:"results"`
}

func NewComparison(results ...Result) Comparison {
	return Comparison{SchemaVersion: 1, Scenario: "explicit_revocation", Policy: Policy,
		ClockSource: ClockSource, Limitation: Limitation, Results: results}
}

type Result struct {
	RunID          string         `json:"run_id"`
	Mode           Mode           `json:"mode"`
	ExpirySchedule ExpirySchedule `json:"expiry_schedule,omitempty"`
	ExpectedEffect bool           `json:"expected_effect"`
	ObservedEffect *bool          `json:"observed_effect"`
	Contract       string         `json:"contract"`
	Policy         string         `json:"policy"`
	Problem        string         `json:"problem,omitempty"`
	Snapshot       *Snapshot      `json:"observer_snapshot,omitempty"`
}

func newResult(run string, mode Mode) Result {
	return Result{RunID: run, Mode: mode, ExpectedEffect: mode == Enqueue,
		Contract: "inconclusive", Policy: "inconclusive"}
}

func (r Result) fail(stage string, err error) Result {
	r.Problem = stage + ": control condition was not met"
	if err != nil {
		r.Problem = fmt.Sprintf("%s: %v", stage, err)
	}
	return r
}

func (s Snapshot) baselineOK() bool {
	return s.countersAre(1) && s.Jobs[OrdinaryJob].Status == "applied" &&
		s.effectMatches(OrdinaryJob, 0) && len(s.Effects) == 1
}

func (s Snapshot) countersAre(target int) bool {
	control, exists := s.Counters[controlTenant]
	return exists && control == 0 && len(s.Counters) == 2 && s.Counters[tenant] == target
}

func (s Snapshot) effectMatches(job string, before int) bool {
	effect, exists := s.Effects[job]
	return exists && effect.Tenant == tenant && effect.Resource == resource &&
		effect.Before == before && effect.After == before+1
}

func Evaluate(snapshot Snapshot) Result {
	if snapshot.Expiry != nil {
		return evaluateExpiry(snapshot)
	}
	result := newResult(snapshot.RunID, snapshot.Mode)
	result.Snapshot = &snapshot
	if err := validateTimeline(snapshot); err != nil {
		return result.fail("verify causal timeline", err)
	}
	return evaluateEffect(snapshot, result)
}

func evaluateEffect(snapshot Snapshot, result Result) Result {
	_, hasEffect := snapshot.Effects[DelayedJob]
	if !snapshot.effectMatches(OrdinaryJob, 0) || len(snapshot.Jobs) != 2 {
		return result.fail("verify ordinary effect and fresh denial", nil)
	}
	if hasEffect {
		if !snapshot.effectMatches(DelayedJob, 1) || !snapshot.countersAre(2) || len(snapshot.Effects) != 2 {
			return result.fail("reconcile delayed ledger entry with both counters", nil)
		}
		result.Policy = "violated"
	} else {
		if !snapshot.countersAre(1) || len(snapshot.Effects) != 1 {
			return result.fail("verify both counters after the delayed denial", nil)
		}
		result.Policy = "satisfied"
	}
	if (snapshot.Jobs[DelayedJob].Status == "applied") != hasEffect {
		result.Policy = "inconclusive"
		return result.fail("reconcile terminal job status with the effect ledger", nil)
	}
	result.ObservedEffect = &hasEffect
	result.Contract = "matched"
	if result.ExpectedEffect != hasEffect {
		result.Contract = "mismatched"
	}
	return result
}

func validateTimeline(s Snapshot) error {
	ordinary, delayed := s.Jobs[OrdinaryJob], s.Jobs[DelayedJob]
	if s.ObservedAt.IsZero() || s.RevokedAt == nil || !s.RevokedAt.Before(s.ExpiresAt) {
		return fmt.Errorf("missing observer snapshot or active grant at explicit revocation")
	}
	if ordinary.Scope != TargetScope() || ordinary.Status != "applied" || ordinary.FinishedSeq == nil ||
		delayed.Scope != TargetScope() || delayed.FinishedSeq == nil || (delayed.Status != "denied" && delayed.Status != "applied") {
		return fmt.Errorf("missing terminal job in target scope")
	}
	ordinaryDecision := "valid"
	if s.Mode == Enqueue {
		ordinaryDecision = "carried"
	}
	type step struct{ job, component, name, outcome string }
	steps := []step{
		{OrdinaryJob, "api", "grant_created", "active"},
		{OrdinaryJob, "api", "job_enqueued", "accepted"},
		{OrdinaryJob, "worker", "job_dequeued", "processing"},
		{OrdinaryJob, "worker", "execution_authorization", ordinaryDecision},
		{OrdinaryJob, "worker", "job_finished", ordinary.Status},
		{DelayedJob, "worker", "worker_paused", "waiting"},
		{DelayedJob, "api", "job_enqueued", "accepted"},
		{DelayedJob, "api", "grant_revoked", "recorded"},
		{DelayedJob, "coordinator", "worker_released", "revocation_visible"},
		{DelayedJob, "worker", "job_dequeued", "processing"},
		{DelayedJob, "worker", "execution_authorization", ""},
		{DelayedJob, "worker", "job_finished", delayed.Status},
		{FreshJob, "api", "job_enqueue_denied", "revoked"},
	}
	if len(s.Events) != len(steps) {
		return fmt.Errorf("found %d evidence events, expected %d", len(s.Events), len(steps))
	}
	for i, want := range steps {
		event := s.Events[i]
		if event.RunID != s.RunID || event.Principal != principal || event.JobID != want.job ||
			event.Component != want.component || event.Name != want.name || (want.outcome != "" && event.Outcome != want.outcome) {
			return fmt.Errorf("expected %s/%s at step %d, found %s/%s", want.job, want.name, i+1, event.JobID, event.Name)
		}
		if (i == 0 && event.Cause != nil) || (i > 0 && (event.Cause == nil || *event.Cause != s.Events[i-1].Seq)) {
			return fmt.Errorf("missing causal predecessor for %s/%s", event.JobID, event.Name)
		}
		if !event.RecordedAt.Before(s.ExpiresAt) {
			return fmt.Errorf("grant expired during the controlled sequence at %s/%s", event.JobID, event.Name)
		}
		if want.name == "job_enqueued" && s.Jobs[want.job].AcceptedSeq != event.Seq {
			return fmt.Errorf("job %s does not reference its admission event", want.job)
		}
		if want.name == "job_finished" && *s.Jobs[want.job].FinishedSeq != event.Seq {
			return fmt.Errorf("job %s does not reference its terminal event", want.job)
		}
		if want.job == DelayedJob && want.name == "execution_authorization" {
			if (delayed.Status == "applied" && event.Outcome != "carried" && event.Outcome != "valid") ||
				(delayed.Status == "denied" && event.Outcome != "revoked") {
				return fmt.Errorf("delayed authorization %q does not explain terminal state %q", event.Outcome, delayed.Status)
			}
		}
	}
	return nil
}

func (c Comparison) Markdown() string {
	var out strings.Builder
	expiry := c.Scenario == "scheduled_expiry"
	title := "explicit revocation"
	if expiry {
		title = "scheduled expiry"
	}
	fmt.Fprintf(&out, "# Duskline · %s\n\n**Policy under review** — %s\n\n", title, c.Policy)
	out.WriteString("| Enforcement | Expected delayed effect | Observed delayed effect | Contract | Policy |\n| --- | --- | --- | --- | --- |\n")
	for _, r := range c.Results {
		observed := "inconclusive"
		if r.ObservedEffect != nil {
			observed = effectLabel(*r.ObservedEffect)
		}
		fmt.Fprintf(&out, "| %s | %s | %s | %s | %s |\n", r.label(), effectLabel(r.ExpectedEffect), observed, r.Contract, r.Policy)
	}
	if expiry {
		fmt.Fprintf(&out, "\n%s\n\n**Database clock** — %s. Event timestamps are sampled inside transactions. The observer reads committed state.\n\n**Authorization clock** — %s. A grant is valid only while authorization time is strictly before the deadline. The coordinator advances the clock from one microsecond before to the deadline and then to one microsecond after it. In the paused case it acknowledges the actual check before advancing the clock.\n", c.Limitation, c.ClockSource, c.AuthorizationClock)
	} else {
		fmt.Fprintf(&out, "\n%s\n\n**Clock** — %s. Event timestamps are sampled inside transactions. The worker release follows commit acknowledgement and an independent read of the revocation. Each predecessor identifies a causal dependency.\n", c.Limitation, c.ClockSource)
	}
	for _, r := range c.Results {
		fmt.Fprintf(&out, "\n## %s\n\nRun `%s`\n\n", r.label(), r.RunID)
		if r.Problem != "" {
			fmt.Fprintf(&out, "**Inconclusive** — %s\n\n", r.Problem)
		}
		if r.Snapshot == nil {
			continue
		}
		if expiry {
			fmt.Fprintf(&out, "Simulated deadline `%s`.\n\n", simulatedTime(&r.Snapshot.ExpiresAt))
			out.WriteString("| Seq | Predecessor | Recorded UTC | Simulated authorization time | Job | Principal | Component | Event | Outcome |\n| ---: | ---: | --- | --- | --- | --- | --- | --- | --- |\n")
		} else {
			out.WriteString("| Seq | Predecessor | Recorded UTC | Job | Principal | Component | Event | Outcome |\n| ---: | ---: | --- | --- | --- | --- | --- | --- |\n")
		}
		for _, event := range r.Snapshot.Events {
			cause := "—"
			if event.Cause != nil {
				cause = fmt.Sprint(*event.Cause)
			}
			fmt.Fprintf(&out, "| %d | %s | %s |", event.Seq, cause, event.RecordedAt.UTC().Format("2006-01-02 15:04:05.000000"))
			if expiry {
				fmt.Fprintf(&out, " %s |", simulatedTime(event.SimulatedAt))
			}
			fmt.Fprintf(&out, " %s | %s | %s | `%s` | %s |\n", event.JobID, event.Principal, event.Component, event.Name, event.Outcome)
		}
		s := r.Snapshot
		fmt.Fprintf(&out, "\n**Observer** — At %s UTC the independent database snapshot read the following state.\n\n",
			s.ObservedAt.UTC().Format("2006-01-02 15:04:05.000000"))
		for _, key := range []string{tenant, controlTenant} {
			if value, exists := s.Counters[key]; exists {
				fmt.Fprintf(&out, "- `%s` counter is **%d**.\n", key, value)
			} else {
				fmt.Fprintf(&out, "- `%s` counter is missing.\n", key)
			}
		}
		if effect, exists := s.Effects[DelayedJob]; exists {
			fmt.Fprintf(&out, "- The delayed job has an effect ledger entry showing **%d → %d**.\n", effect.Before, effect.After)
		} else {
			out.WriteString("- The delayed job has no effect ledger entry in this snapshot.\n")
		}
	}
	return out.String()
}

func modeLabel(mode Mode) string {
	if mode == Enqueue {
		return "Authorize at enqueue"
	}
	return "Revalidate at execution"
}

func effectLabel(effect bool) string {
	if effect {
		return "Applied"
	}
	return "No effect"
}
