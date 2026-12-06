package oidclab

import (
	"fmt"
	"strings"
	"time"
)

func (r ReplicaComparison) Markdown() string {
	var out strings.Builder
	fmt.Fprintf(&out, "# Duskline · logout propagation to two replicas\n\nProvider `%s`. Each realm uses two simultaneously running resource processes. The coordinator holds one delivery until it has independently checked both replicas' effects.\n\n", r.Provider)
	if r.Problem != "" {
		fmt.Fprintf(&out, "**Inconclusive.** %s.\n\n", r.Problem)
	}
	for i, run := range r.Cases {
		fmt.Fprintf(&out, "## Run %d · held %s\n\nRealm `%s`. Status **%s**. Callback `%s`. Realm cleanup `%s`.\n\n", i+1, run.Delayed, run.Realm, run.Status, run.CallbackState, run.Cleanup)
		if run.Problem != "" {
			fmt.Fprintf(&out, "%s.\n\n", run.Problem)
		}
		if run.Durable != nil && run.Callback != nil && run.Logout != nil {
			fmt.Fprintf(&out, "Callback verified at %s. PostgreSQL commit acknowledged at %s. Callback accepted at %s. Admin returned HTTP %d at %s.\n\n",
				stamp(run.Durable.VerifiedAt), stamp(run.Durable.CommitAck), stamp(run.Callback.AcceptedAt), run.Logout.HTTP, stamp(run.Logout.ReplyAt))
		}
		if run.HoldAt != nil {
			fmt.Fprintf(&out, "Barrier held at %s. Released at %s. Both visibility acknowledgments recorded at %s.\n\n",
				stamp(*run.HoldAt), replicaStamp(run.ReleaseAt), replicaStamp(run.BothReady))
		}
		if len(run.Replicas) == 0 {
			continue
		}
		out.WriteString("| Replica | PID | Delivery received UTC | Invalidation visible UTC | Last target success | First target denial |\n| --- | --- | --- | --- | --- | --- |\n")
		for _, id := range replicaIDs {
			replica := run.Replicas[id]
			if replica == nil {
				continue
			}
			received, visible := "Unobserved", "Unobserved"
			if replica.Delivery != nil && replica.Delivery.Receipt != nil {
				received, visible = stamp(replica.Delivery.Receipt.Received), replicaStamp(replica.Delivery.Receipt.Visible)
			}
			success, denial := "Unconfirmed", "Unconfirmed"
			if replica.Window != nil {
				success = observedProbeLabel(replica.Window.LastSuccess)
				denial = observedProbeLabel(replica.Window.FirstDenial)
			}
			fmt.Fprintf(&out, "| %s | %d | %s | %s | %s | %s |\n", id, replica.Boot.PID, received, visible, success, denial)
		}
		out.WriteString("\n| Replica | Checkpoint | Target decision and effect | Control decision and effect |\n| --- | --- | --- | --- |\n")
		for _, id := range replicaIDs {
			if replica := run.Replicas[id]; replica != nil {
				for _, cp := range replica.Checkpoints {
					fmt.Fprintf(&out, "| %s | %d · `%s` | %s | %s |\n", id, cp.ID, cp.Name, replicaProbeLabel(cp, "target"), replicaProbeLabel(cp, "control"))
				}
			}
		}
		out.WriteString("\n")
		for _, id := range replicaIDs {
			if replica := run.Replicas[id]; replica != nil {
				for _, role := range []string{"target", "control"} {
					ledger := replica.Ledgers[role]
					if ledger.Final != nil {
						fmt.Fprintf(&out, "- %s %s ledger `%s` committed probes `%v`.\n", id, role, ledger.RunID, ledger.Final.Effects)
					}
				}
			}
		}
		out.WriteString("\n")
	}
	if r.Complete() {
		out.WriteString("After the first replica acknowledged visibility and while the barrier still held delivery to the second, the delivered replica denied the target while the held replica committed its probe. After both visibility acknowledgments, both denied the target and both controls committed.\n\n")
	}
	out.WriteString("Decision bounds span observed probes. The artificial handoff and unsampled gaps leave production propagation time unmeasured. Coordinator and resource timestamps use the same host clock, and the barrier fixes their causal order. PostgreSQL timestamps are reported separately.\n")
	return out.String()
}

func observedProbeLabel(p observedProbe) string {
	return fmt.Sprintf("%d at %s", p.ID, stamp(p.DecisionAt))
}

func replicaStamp(at *time.Time) string {
	if at == nil {
		return "Unobserved"
	}
	return stamp(*at)
}

func replicaProbeLabel(cp Checkpoint, role string) string {
	if probes := cp.Probes[role]; len(probes) == 1 {
		p := probes[0]
		return p.Decision.Outcome + " · " + effectText(p.Effect)
	}
	return "Unobserved"
}
