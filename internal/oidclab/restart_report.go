package oidclab

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

func (r RestartReport) Markdown() string {
	var out strings.Builder
	fmt.Fprintf(&out, "# Duskline · session recovery after resource restart\n\n%s, realm `%s`. Status **%s**. Callback `%s`. Realm cleanup `%s`.\n\n",
		r.Provider, r.Realm, r.Status, r.CallbackState, r.Cleanup)
	if r.Problem != "" {
		fmt.Fprintf(&out, "%s.\n\n", r.Problem)
	}
	type event struct {
		at   time.Time
		name string
	}
	var events []event
	add := func(at *time.Time, name string) {
		if at != nil {
			events = append(events, event{*at, name})
		}
	}
	if r.First != nil {
		add(&r.First.StartedAt, fmt.Sprintf("Original resource process booted (PID %d)", r.First.PID))
	}
	add(r.FirstReady, "Original resource ready from stored session state")
	if r.Logout != nil {
		add(&r.Logout.RequestAt, "Administrator requested user logout")
	}
	if r.Callback != nil {
		add(&r.Callback.At, "Relying party received Keycloak callback")
	}
	if r.Durable != nil {
		add(&r.Durable.VerifiedAt, "Relying party verified the target session binding")
		add(&r.Durable.CommitAck, "PostgreSQL acknowledged a local synchronous commit")
	}
	if r.Callback != nil {
		add(&r.Callback.AcceptedAt, "Relying party accepted logout, then replied HTTP 200")
	}
	if r.Logout != nil {
		add(&r.Logout.ReplyAt, fmt.Sprintf("Administrator received HTTP %d", r.Logout.HTTP))
	}
	add(r.Observed, "Independent PostgreSQL read saw only the target invalidated")
	add(r.BeforeExitRead, "Original resource reloaded the invalidation")
	add(r.Exited, "Original resource termination observed")
	if r.Second != nil {
		add(&r.Second.StartedAt, fmt.Sprintf("Replacement resource process booted (PID %d)", r.Second.PID))
	}
	add(r.SecondReady, "Replacement resource ready after reading both stored sessions")
	sort.SliceStable(events, func(i, j int) bool { return events[i].at.Before(events[j].at) })
	if len(events) > 0 {
		out.WriteString("| Event | Coordinator or resource UTC |\n| --- | --- |\n")
		for _, event := range events {
			fmt.Fprintf(&out, "| %s | %s |\n", event.name, stamp(event.at))
		}
		out.WriteString("\n")
	}
	if r.Durable != nil {
		fmt.Fprintf(&out, "PostgreSQL recorded the invalidation inside the transaction at %s. The commit acknowledgment above marks durability.\n\n", stamp(r.Durable.RecordedAt))
	}
	if len(r.Checkpoints) > 0 {
		out.WriteString("| Checkpoint | Subject | Decision UTC | Decision | Independent effect | Counter |\n| --- | --- | --- | --- | --- | --- |\n")
		for _, stage := range r.Checkpoints {
			for _, role := range []string{"target", "control"} {
				for _, probe := range stage.Probes[role] {
					counter := "Unavailable"
					if probe.Before != nil && probe.After != nil {
						counter = fmt.Sprintf("%d → %d", probe.Before.Counter, probe.After.Counter)
					}
					fmt.Fprintf(&out, "| %s | %s | %s | %s (`%s`) | %s | %s |\n", stage.Name, role, stamp(probe.DecisionAt),
						probe.Decision.Outcome, probe.Decision.Reason, effectText(probe.Effect), counter)
				}
			}
		}
		out.WriteString("\n")
	}
	for _, role := range []string{"target", "control"} {
		if state, ok := r.Subjects[role].Final[sessionOffline]; ok {
			ids := make([]string, len(state.Effects))
			for i, id := range state.Effects {
				ids[i] = fmt.Sprint(id)
			}
			fmt.Fprintf(&out, "- %s ledger `%s` had committed probe IDs `[%s]`.\n", role, r.Subjects[role].RunID, strings.Join(ids, ", "))
		}
	}
	out.WriteString("\nOnly the resource process restarted. Keycloak, the relying party, PostgreSQL, and the independent observer stayed up. The harness held recovery until both startup probes finished.\n")
	return out.String()
}
