package lab

import (
	"fmt"
	"strings"
	"time"
)

func (c CacheComparison) Markdown() string {
	var out strings.Builder
	out.WriteString("# Duskline · cached authorization after revocation\n\n")
	fmt.Fprintf(&out, "The worker-local cache holds positive decisions for a fixed %d simulated seconds from the successful check, capped by the grant deadline. Probes run every %d simulated seconds. The paired revocation runs warm at time zero and revoke at +%d seconds from warm-up. The first post-revocation probe shares the revocation’s simulated timestamp and follows independent confirmation of the commit.\n\n", c.TTLSeconds, c.CadenceSeconds, int(cacheRevokeAge/time.Second))
	out.WriteString("| Variant | Last observed committed success | First observed denial | Sampled transition | Contract | Policy |\n| --- | --- | --- | --- | --- | --- |\n")
	for _, r := range c.Results {
		last, first, bound := "—", "—", "Grant expiry control"
		if r.Window != nil {
			last, first, bound = windowText(*r.Window)
		}
		fmt.Fprintf(&out, "| %s | %s | %s | %s | %s | %s |\n", r.Variant, last, first, bound, r.Contract, r.Policy)
	}
	out.WriteString("\nSummary offsets are relative to confirmed revocation in simulated time. `violated` means an independently observed probe committed after revocation, or at or after the grant deadline in the ceiling control. A cache hit is an authorization decision. The independent database observer verifies effects from job status, ledger, and protected state. Sampling bounds describe this controlled workload. Estimating a real service or provider’s revocation window would require provider-specific evidence and a real-time experiment.\n")
	for _, r := range c.Results {
		fmt.Fprintf(&out, "\n## %s\n\nRun `%s`.\n\n", r.Variant, r.RunID)
		if r.Problem != "" {
			fmt.Fprintf(&out, "**Evidence issue** — %s.\n\n", r.Problem)
		}
		if r.Window != nil {
			fmt.Fprintf(&out, "%s\n\n", r.Window.Explanation)
		}
		if r.Snapshot != nil {
			fmt.Fprintf(&out, "Grant deadline `%s`.\n\n", formatUTC(&r.Snapshot.ExpiresAt))
			writeCacheMilestones(&out, r.Snapshot.Events)
		}
		reference := "revocation"
		if r.Variant == GrantCeiling {
			reference = "warm-up"
		}
		fmt.Fprintf(&out, "| Job | Offset from %s | Simulated authorization time | Source | Decision | Cached until | Observed effect | Observer evidence recorded UTC |\n", reference)
		out.WriteString("| --- | ---: | --- | --- | --- | --- | --- | --- |\n")
		for _, sample := range r.Samples {
			observed := "Unknown"
			if sample.ObservedEffect != nil {
				observed = effectLabel(*sample.ObservedEffect)
			}
			fmt.Fprintf(&out, "| `%s` | +%d s | %s | %s | %s | %s | %s | %s |\n", sample.JobID, sample.OffsetSeconds,
				formatUTC(&sample.SimulatedAt), sample.Source, sample.Decision, formatUTC(sample.CacheUntil), observed, formatUTC(sample.ObservedRecord))
		}
		if s := r.Snapshot; s != nil {
			fmt.Fprintf(&out, "\nFinal snapshot at %s. Target counter **%d**. Unrelated tenant counter **%d**.\n",
				formatUTC(&s.ObservedAt), s.Counters[tenant], s.Counters[controlTenant])
		}
	}
	return out.String()
}

func windowText(w CacheWindow) (string, string, string) {
	last, first, bound := "None observed", "None observed", "No bound"
	if w.LastSuccessSeconds != nil {
		last = fmt.Sprintf("+%d s", *w.LastSuccessSeconds)
	}
	if w.FirstDenialSeconds != nil {
		first = fmt.Sprintf("+%d s", *w.FirstDenialSeconds)
	}
	switch w.Bound {
	case "bracket":
		bound = fmt.Sprintf("(%s, %s]", last, first)
	case "upper":
		bound = fmt.Sprintf("Denied by %s", first)
	case "lower":
		bound = fmt.Sprintf("Still committed at %s", last)
	}
	return last, first, bound
}

func writeCacheMilestones(out *strings.Builder, events []Event) {
	out.WriteString("| Seq | Predecessor | Recorded UTC | Simulated time | Job | Event | Outcome | Source |\n| ---: | ---: | --- | --- | --- | --- | --- | --- |\n")
	for _, event := range events {
		decision := event.Name == "execution_authorization" || event.Name == "job_observed"
		milestone := event.Name == "grant_revoked" || event.Name == "revocation_confirmed" || event.Name == "scope_probe" ||
			event.Name == "job_enqueue_denied" || (decision && (event.JobID == OrdinaryJob || event.JobID == coldJob))
		if !milestone {
			continue
		}
		cause, source := "—", "—"
		if event.Cause != nil {
			cause = fmt.Sprint(*event.Cause)
		}
		if event.Cache != nil {
			source = event.Cache.Source
		}
		fmt.Fprintf(out, "| %d | %s | %s | %s | `%s` | `%s` | %s | %s |\n", event.Seq, cause,
			formatUTC(&event.RecordedAt), formatUTC(event.SimulatedAt), event.JobID, event.Name, event.Outcome, source)
	}
	out.WriteString("\n")
}
