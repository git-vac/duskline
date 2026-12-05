package oidclab

import (
	"fmt"
	"strings"
	"time"
)

func summarizeAccess(rounds []Round) map[string]string {
	results := make(map[string]string, 2)
	for _, method := range []string{offline, introspection} {
		var allow, deny, unknown int
		for _, round := range rounds {
			for _, probe := range round.Probes {
				if probe.Method != method {
					continue
				}
				switch probe.Decision.Outcome {
				case allowed:
					allow++
				case denied:
					deny++
				default:
					unknown++
				}
			}
		}
		switch {
		case unknown > 0:
			results[method] = "some_unavailable"
		case allow > 0 && deny > 0:
			results[method] = "mixed"
		case allow == postLogoutSamples:
			results[method] = "unchanged_allowed_on_samples"
		case deny == postLogoutSamples:
			results[method] = "denied_on_all_post_logout_samples"
		default:
			results[method] = "incomplete"
		}
	}
	return results
}

func (r Report) Markdown() string {
	var out strings.Builder
	fmt.Fprintf(&out, "# Duskline · Keycloak user logout\n\n**Status** — %s. Provider pin `%s`. Realm `%s`.\n\n", r.Status, r.Provider, r.Realm)
	if r.Problem != "" {
		fmt.Fprintf(&out, "**Evidence issue** — %s.\n\n", r.Problem)
	}
	out.WriteString("The hypothesis was that a signed access token would remain valid under offline checks before its expiry, while introspection and the refresh grant would reflect removal of the online session. Each access path used the same original access token and a separate counter.\n\n")
	if r.Token != nil {
		fmt.Fprintf(&out, "Access fingerprint `%s`. Refresh fingerprint `%s`. The provider issued the access token at %s with `exp` at %s.\n\n",
			r.Token.AccessFingerprint, r.Token.RefreshFingerprint, stamp(r.Token.IssuedAt), stamp(r.Token.ExpiresAt))
	}
	if r.MasterReady != nil {
		fmt.Fprintf(&out, "Master discovery responded at %s.\n\n", stamp(*r.MasterReady))
	}
	if r.VersionChecked != nil && r.RealmReady != nil {
		fmt.Fprintf(&out, "Admin server information confirmed the provider version at %s. Fixture discovery and signing keys were ready at %s.\n\n",
			stamp(*r.VersionChecked), stamp(*r.RealmReady))
	}
	if r.Logout != nil {
		fmt.Fprintf(&out, "The coordinator sent `POST /admin/realms/{realm}/users/{user-id}/logout` at %s and recorded HTTP %d at %s.\n\n",
			stamp(r.Logout.RequestAt), r.Logout.HTTP, stamp(r.Logout.ReplyAt))
	}
	if len(r.Summary) > 0 {
		out.WriteString("| Access validation | Observed after logout |\n| --- | --- |\n")
		for _, method := range []string{offline, introspection} {
			fmt.Fprintf(&out, "| %s | %s |\n", method, summaryLabel(r.Summary[method]))
		}
		out.WriteString("\n")
	}
	out.WriteString("| Control | Before logout | After probes |\n| --- | --- | --- |\n")
	fmt.Fprintf(&out, "| Original online session | %s | %s |\n", sessionLabel(r.SessionBefore), sessionLabel(r.SessionAfter))
	fmt.Fprintf(&out, "| Grant using the original refresh token | %s | %s |\n\n", refreshLabel(r.RefreshBefore), refreshLabel(r.RefreshAfter))
	if r.Before != nil {
		out.WriteString("| Probe | Validation | Planned offset | Actual start offset | Request started UTC | Decision recorded UTC | Access decision | Verified effect | Counter |\n| --- | --- | ---: | ---: | --- | --- | --- | --- | --- |\n")
		writeRound(&out, *r.Before)
		for _, round := range r.After {
			writeRound(&out, round)
		}
		out.WriteString("\n")
	}
	if len(r.Final) == 2 {
		local, backed := r.Final[offline], r.Final[introspection]
		fmt.Fprintf(&out, "The final independent PostgreSQL snapshot at %s saw counter **%d** for offline validation and **%d** for introspection. Realm cleanup was `%s`.\n\n",
			stamp(local.At), local.Counter, backed.Counter, r.Cleanup)
	}
	fmt.Fprintf(&out, "The experiment schedules %d probes per path at %d ms intervals for up to %s after the logout reply. Actual offsets use process monotonic time from that reply. UTC event records use the coordinator clock, token claims use the provider clock, and observer snapshots use PostgreSQL statement time. The reply acknowledges the admin action. A timeline of bounded observations alone cannot locate a revocation instant or predict behavior of another provider or deployment.\n",
		postLogoutSamples, postLogoutCadence.Milliseconds(), postLogoutBudget)
	return out.String()
}

func writeRound(out *strings.Builder, round Round) {
	for _, p := range round.Probes {
		offset, actual, effect, counter := "—", "—", "Unknown", "—"
		if round.PlannedOffsetMS != nil {
			offset = fmt.Sprintf("%d ms", *round.PlannedOffsetMS)
		}
		if p.AfterReplyMS != nil {
			actual = fmt.Sprintf("%d ms", *p.AfterReplyMS)
		}
		if p.Effect != nil {
			effect = "No effect"
			if *p.Effect {
				effect = "Committed"
			}
		}
		if p.Before != nil && p.After != nil {
			counter = fmt.Sprintf("%d → %d", p.Before.Counter, p.After.Counter)
		}
		decision := fmt.Sprintf("%s (`%s`)", p.Decision.Outcome, p.Decision.Reason)
		if p.Decision.HTTP != 0 {
			decision += fmt.Sprintf(" HTTP %d", p.Decision.HTTP)
		}
		fmt.Fprintf(out, "| %d | %s | %s | %s | %s | %s | %s | %s | %s |\n",
			round.ID, p.Method, offset, actual, stamp(p.Started), stamp(p.DecisionAt), decision, effect, counter)
	}
}

func sessionLabel(s *SessionObservation) string {
	if s == nil || s.Count == nil {
		return "Unavailable"
	}
	state := "Original absent"
	if *s.OriginalVisible {
		state = "Original visible"
	}
	return fmt.Sprintf("%s, %d online at %s", state, *s.Count, stamp(s.At))
}

func refreshLabel(r *RefreshObservation) string {
	if r == nil || r.Outcome == unavailable {
		return "Unavailable"
	}
	label := fmt.Sprintf("%s, HTTP %d at %s", r.Outcome, r.HTTP, stamp(r.At))
	if r.Code != "" {
		label += " (`" + r.Code + "`)"
	}
	return label
}

func summaryLabel(summary string) string {
	switch summary {
	case "unchanged_allowed_on_samples":
		return "Allowed before logout and at every post-logout sample"
	case "denied_on_all_post_logout_samples":
		return "Denied at every post-logout sample"
	case "mixed":
		return "Both allowances and denials observed"
	case "some_unavailable":
		return "At least one check was unavailable"
	default:
		return "Incomplete observation"
	}
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.UTC().Format("2006-01-02T15:04:05.000000Z")
}
