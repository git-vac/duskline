package oidclab

import (
	"fmt"
	"strings"
)

func (c BackchannelComparison) Markdown() string {
	var out strings.Builder
	fmt.Fprintf(&out, "# Duskline · Keycloak back-channel logout\n\nProvider pin `%s`. Both variants use real signed callbacks and two independently authenticated subjects. The delayed variant holds the validated notification at the handoff from the relying party to the resource server.\n\n", c.Provider)
	out.WriteString("| Variant | Target session-aware effect after admin reply | Target session-aware effect after callback receipt | Target session-aware effect after local invalidation | Control after local invalidation |\n| --- | --- | --- | --- | --- |\n")
	for _, r := range c.Cases {
		fmt.Fprintf(&out, "| %s | %s | %s | %s | %s |\n", r.Variant,
			checkpointEffect(r.stage("after_admin_reply"), "target"), checkpointEffect(r.stage("after_callback_receipt"), "target"),
			checkpointEffect(r.stage("after_invalidation_visible"), "target"), checkpointEffect(r.stage("after_invalidation_visible"), "control"))
	}
	out.WriteString("\nAn offline signature remains useful for authentication. Session-aware authorization additionally depends on receiving, validating, and applying the logout. The callback and the administrator response can overlap the same probe interval. The event and request timestamps show the observed order. The interval between events is unsampled.\n")
	for _, r := range c.Cases {
		fmt.Fprintf(&out, "\n## %s\n\nRealm `%s`. Status **%s**.\n\n", r.Variant, r.Realm, r.Status)
		if r.Problem != "" {
			fmt.Fprintf(&out, "**Evidence issue** — %s.\n\n", r.Problem)
		}
		if r.MasterReady != nil && r.ListenerReady != nil && r.RealmReady != nil {
			fmt.Fprintf(&out, "Master discovery at %s. Callback listener bound at %s. Fixture sessions and signing keys ready at %s.\n\n",
				stamp(*r.MasterReady), stamp(*r.ListenerReady), stamp(*r.RealmReady))
		}
		fmt.Fprintf(&out, "Callback state `%s`. Callback attempts %d and validation rejections %d. Replay result `%s`. Realm cleanup `%s`.\n\n",
			r.CallbackState, r.HTTPAttempts, r.HTTPRejections, r.Replay, r.Cleanup)
		if r.Logout != nil {
			fmt.Fprintf(&out, "Admin logout sent at %s. Reply HTTP %d at %s.\n\n", stamp(r.Logout.RequestAt), r.Logout.HTTP, stamp(r.Logout.ReplyAt))
		}
		if r.Callback != nil {
			fmt.Fprintf(&out, "Logout token fingerprint `%s`. The relying party received it at %s and closed the `%s` session at %s before replying HTTP %d.\n\n",
				r.Callback.Fingerprint, stamp(r.Callback.At), r.Callback.Subject, stamp(r.Callback.AcceptedAt), r.Callback.HTTP)
		}
		if r.VisibleAt != nil && r.ElapsedMS != nil {
			fmt.Fprintf(&out, "Resource-server invalidation visible at %s, %d ms after callback receipt. The configured simulated handoff delay was %d ms.\n\n",
				stamp(*r.VisibleAt), *r.ElapsedMS, r.DelayMS)
		}
		out.WriteString("| Subject | Resource run | Access fingerprint | Provider expiry | Session before | Session after |\n| --- | --- | --- | --- | --- | --- |\n")
		for _, role := range []string{"target", "control"} {
			if subject, exists := r.Subjects[role]; exists {
				fmt.Fprintf(&out, "| %s | `%s` | `%s` | %s | %s | %s |\n", role, subject.RunID, subject.Fingerprint,
					stamp(subject.ExpiresAt), sessionLabel(&subject.SessionBefore), sessionLabel(subject.SessionAfter))
			}
		}
		out.WriteString("\n| Checkpoint | Subject | Validation | Request started UTC | Decision recorded UTC | Access decision | Verified effect | Counter |\n| --- | --- | --- | --- | --- | --- | --- | --- |\n")
		for _, checkpoint := range r.Checkpoints {
			for _, role := range []string{"target", "control"} {
				for _, probe := range checkpoint.Probes[role] {
					counter := "—"
					if probe.Before != nil && probe.After != nil {
						counter = fmt.Sprintf("%d → %d", probe.Before.Counter, probe.After.Counter)
					}
					fmt.Fprintf(&out, "| %s | %s | %s | %s | %s | %s (`%s`) | %s | %s |\n", checkpoint.Name, role, probe.Method,
						stamp(probe.Started), stamp(probe.DecisionAt), probe.Decision.Outcome, probe.Decision.Reason, effectText(probe.Effect), counter)
				}
			}
		}
		out.WriteString("\n")
	}
	out.WriteString("Coordinator timestamps use the process UTC clock. Receipt-to-visibility offsets use monotonic elapsed time. The JSON includes independent PostgreSQL statement timestamps and effect IDs. The receipt checkpoint samples local validation paths. Introspection there is unsampled because the provider transaction may still be running. Provider errors remain unavailable observations. These observations describe this single-instance setup and do not locate the provider’s exact logout instant.\n")
	return out.String()
}

func checkpointEffect(stage Checkpoint, role string) string {
	for _, probe := range stage.Probes[role] {
		if probe.Method == sessionOffline {
			if probe.Decision.Outcome == unavailable {
				return "Unavailable"
			}
			return effectText(probe.Effect)
		}
	}
	return "Unsampled"
}

func effectText(effect *bool) string {
	if effect == nil {
		return "Unknown"
	}
	if *effect {
		return "Committed"
	}
	return "No effect"
}
