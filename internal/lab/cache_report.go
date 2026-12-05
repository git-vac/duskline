package lab

import (
	"fmt"
	"strings"
	"time"
)

type CacheComparison struct {
	SchemaVersion  int           `json:"schema_version"`
	Scenario       string        `json:"scenario"`
	TTLSeconds     int           `json:"ttl_seconds"`
	CadenceSeconds int           `json:"cadence_seconds"`
	Results        []CacheResult `json:"results"`
}

func NewCacheComparison(results ...CacheResult) CacheComparison {
	return CacheComparison{SchemaVersion: 1, Scenario: "cached_authorization",
		TTLSeconds: int(cacheTTL / time.Second), CadenceSeconds: int(cacheCadence / time.Second), Results: results}
}

type CacheResult struct {
	RunID    string        `json:"run_id"`
	Variant  CacheVariant  `json:"variant"`
	Contract string        `json:"contract"`
	Policy   string        `json:"policy"`
	Problem  string        `json:"problem,omitempty"`
	Samples  []CacheSample `json:"samples"`
	Window   *CacheWindow  `json:"observed_window,omitempty"`
	Snapshot *Snapshot     `json:"observer_snapshot,omitempty"`
}

type CacheSample struct {
	JobID          string     `json:"job_id"`
	OffsetSeconds  int        `json:"offset_seconds"`
	SimulatedAt    time.Time  `json:"simulated_at"`
	Source         string     `json:"authorization_source,omitempty"`
	Decision       string     `json:"decision,omitempty"`
	CacheUntil     *time.Time `json:"cache_until,omitempty"`
	ObservedEffect *bool      `json:"observed_effect"`
	ObservedRecord *time.Time `json:"observer_evidence_recorded_at,omitempty"`
}

type CacheWindow struct {
	LastSuccessSeconds *int   `json:"last_success_seconds"`
	FirstDenialSeconds *int   `json:"first_denial_seconds"`
	Bound              string `json:"bound"`
	Explanation        string `json:"explanation"`
}

func newCacheResult(run string, variant CacheVariant) CacheResult {
	r := CacheResult{RunID: run, Variant: variant, Contract: "inconclusive", Policy: "inconclusive"}
	for _, probe := range cacheProbes(variant) {
		reference := cacheRevokeAge
		if variant == GrantCeiling {
			reference = 0
		}
		r.Samples = append(r.Samples, CacheSample{JobID: probe.job, OffsetSeconds: int((probe.age - reference) / time.Second),
			SimulatedAt: cacheStart().Add(probe.age)})
	}
	if variant != GrantCeiling {
		window := measureCacheWindow(r.Samples)
		r.Window = &window
	}
	return r
}

func (r CacheResult) fail(stage string, err error) CacheResult {
	if err != nil {
		r.Problem = fmt.Sprintf("%s: %v", stage, err)
	} else {
		r.Problem = stage + ": control condition was not met"
	}
	return r
}

func measureCacheWindow(samples []CacheSample) CacheWindow {
	var w CacheWindow
	missing, nonmonotone := len(samples) == 0, false
	for _, sample := range samples {
		if sample.ObservedEffect == nil {
			missing = true
			continue
		}
		offset := sample.OffsetSeconds
		if *sample.ObservedEffect {
			nonmonotone = nonmonotone || w.FirstDenialSeconds != nil
			w.LastSuccessSeconds = &offset
		} else if w.FirstDenialSeconds == nil {
			w.FirstDenialSeconds = &offset
		}
	}
	switch {
	case nonmonotone:
		w.Bound = "none"
		w.Explanation = "A committed success followed a denial. The individual observations do not support a single transition."
	case missing:
		w.Bound = "none"
		w.Explanation = "One or more scheduled observations are missing or inconsistent. Only the verified individual observations can be stated."
	case w.LastSuccessSeconds == nil:
		w.Bound = "upper"
		w.Explanation = "The first probe was denied, and every later sampled job was denied."
	case w.FirstDenialSeconds == nil:
		w.Bound = "lower"
		w.Explanation = "Work still committed at the last sampled offset. No denial was observed."
	default:
		w.Bound = "bracket"
		w.Explanation = "The sampled transition falls after the last committed success and at or before the first observed denial."
	}
	return w
}

type cacheEventKey struct{ job, name string }
type cacheEvents map[cacheEventKey]Event

func (es cacheEvents) get(job, name string) Event { return es[cacheEventKey{job, name}] }

func atTime(event Event, at time.Time) bool {
	return event.Seq != 0 && !event.RecordedAt.IsZero() && event.SimulatedAt != nil && event.SimulatedAt.Equal(at)
}

func follows(event, previous Event) bool {
	return previous.Seq != 0 && event.Cause != nil && *event.Cause == previous.Seq && event.Seq > previous.Seq
}

func EvaluateCache(s Snapshot) CacheResult {
	if s.Cache == nil {
		return newCacheResult(s.RunID, "").fail("verify cache fixture", nil)
	}
	variant := s.Cache.Variant
	r := newCacheResult(s.RunID, variant)
	r.Snapshot = &s
	if s.ObservedAt.IsZero() || s.Mode != Execution || s.Expiry != nil || !s.ExpiresAt.Equal(cacheGrantDeadline(variant)) {
		return r.fail("verify cache fixture", nil)
	}
	es := make(cacheEvents, len(s.Events))
	for _, event := range s.Events {
		key := cacheEventKey{event.JobID, event.Name}
		if event.RunID != s.RunID || event.Principal != principal || es[key].Seq != 0 {
			return r.fail("verify cache event identity", nil)
		}
		es[key] = event
	}
	grant := es.get(OrdinaryJob, "grant_created")
	warmObservation := es.get(OrdinaryJob, "job_observed")
	warm := CacheSample{JobID: OrdinaryJob, SimulatedAt: cacheStart()}
	if !atTime(grant, cacheStart()) || grant.Component != "api" || grant.Outcome != "active" || grant.Cause != nil {
		return r.fail("verify initial grant evidence", nil)
	}
	probes := cacheProbes(variant)
	lastAdmission := es.get(probes[len(probes)-1].job, "job_enqueued")
	es.observeSample(s, &warm, scheduledWorker, lastAdmission)
	if warm.ObservedEffect == nil || !*warm.ObservedEffect || !s.effectMatches(OrdinaryJob, 0) {
		return r.fail("verify committed warm-up", nil)
	}
	reference := warmObservation
	sequenceFloor := warmObservation.Seq
	var problems []string
	if !expectedCacheSample(warm, variant, 0) {
		problems = append(problems, "warm-up decision did not match the configured worker")
	}
	if variant == GrantCeiling {
		if s.RevokedAt != nil {
			return r.fail("isolate grant expiry from explicit revocation", nil)
		}
	} else {
		confirmed := es.get(DelayedJob, "revocation_confirmed")
		if !es.validRevocation(s, warmObservation, confirmed) {
			return r.fail("verify independent revocation acknowledgement", nil)
		}
		sequenceFloor = confirmed.Seq
		var controlsOK bool
		reference, controlsOK = es.cacheControls(s, variant, confirmed)
		if !controlsOK {
			problems = append(problems, "fresh admission, tenant scope or cold worker control failed")
		}
	}
	wantMatched := len(problems) == 0
	target := 1
	complete := true
	for i, probe := range probes {
		sample := &r.Samples[i]
		gate := reference
		if i != 0 || variant == GrantCeiling {
			gate = es.get(probe.job, "clock_advanced")
			// If a preceding observation is missing, keep a later independently supported sample.
			if !atTime(gate, sample.SimulatedAt) || gate.Component != "coordinator" || gate.Outcome != "scheduled" ||
				gate.Cause == nil || *gate.Cause < sequenceFloor || (reference.Seq != 0 && !follows(gate, reference)) {
				gate = Event{}
			}
		}
		if gate.Seq < sequenceFloor {
			gate = Event{}
		}
		es.observeSample(s, sample, scheduledWorker, gate)
		if sample.ObservedEffect == nil {
			complete = false
		} else if *sample.ObservedEffect {
			wantMatched = wantMatched && s.effectMatches(probe.job, target)
			target++
		}
		wantMatched = wantMatched && expectedCacheSample(*sample, variant, probe.age)
		reference = es.get(probe.job, "job_observed")
	}
	if !complete || !s.Cache.Now.Equal(cacheStart().Add(probes[len(probes)-1].age)) {
		problems = append(problems, "scheduled observation or final clock evidence is missing")
	}
	wantJobs := 1 + len(probes)
	if variant != GrantCeiling {
		wantJobs++
	}
	if len(s.Jobs) != wantJobs || (complete && (!s.countersAre(target) || len(s.Effects) != target)) {
		problems = append(problems, "final workload, target effects, or unrelated tenant counter did not reconcile")
	}
	if variant != GrantCeiling {
		w := measureCacheWindow(r.Samples)
		if len(problems) > 0 && w.Bound != "none" {
			w.Bound, w.Explanation = "none", "Individual observations are available. The control or final snapshot evidence does not justify a transition bound."
		}
		r.Window = &w
		if w.LastSuccessSeconds != nil {
			r.Policy = "violated"
		}
	}
	if len(problems) != 0 {
		r.Problem = strings.Join(problems, ". ")
		return r
	}
	if r.Policy == "inconclusive" {
		r.Policy = "satisfied"
		if variant == GrantCeiling {
			for _, sample := range r.Samples {
				if !sample.SimulatedAt.Before(s.ExpiresAt) && *sample.ObservedEffect {
					r.Policy = "violated"
				}
			}
		}
	}
	r.Contract = "matched"
	if !wantMatched {
		r.Contract = "mismatched"
	}
	return r
}

func (es cacheEvents) validRevocation(s Snapshot, warm, confirmed Event) bool {
	at := cacheStart().Add(cacheRevokeAge)
	advance := es.get(DelayedJob, "clock_advanced")
	revoke := es.get(DelayedJob, "grant_revoked")
	return s.RevokedAt != nil && atTime(advance, at) && advance.Component == "coordinator" && follows(advance, warm) &&
		atTime(revoke, at) && revoke.Component == "api" && revoke.Outcome == "recorded" && follows(revoke, advance) &&
		atTime(confirmed, at) && confirmed.Component == "coordinator" && confirmed.Outcome == "visible" && follows(confirmed, revoke)
}

func (es cacheEvents) cacheControls(s Snapshot, variant CacheVariant, confirmed Event) (Event, bool) {
	at := cacheStart().Add(cacheRevokeAge)
	fresh := es.get(FreshJob, "job_enqueue_denied")
	scope := es.get(scopeProbeJob, "scope_probe")
	cold := CacheSample{JobID: coldJob, SimulatedAt: at}
	es.observeSample(s, &cold, coldWorker, scope)
	source := missSource(variant)
	return es.get(coldJob, "job_observed"),
		atTime(fresh, at) && fresh.Component == "api" && fresh.Outcome == "revoked" && follows(fresh, confirmed) &&
			atTime(scope, at) && scope.Component == "worker" && scope.Outcome == "out_of_scope" && follows(scope, fresh) &&
			validCacheActor(scope, scheduledWorker, controlTenant) && scope.Cache.Source == source && scope.Cache.CacheUntil == nil &&
			cold.Decision == "revoked" && cold.Source == source && cold.CacheUntil == nil && cold.ObservedEffect != nil && !*cold.ObservedEffect
}

func (es cacheEvents) observeSample(s Snapshot, sample *CacheSample, worker string, gate Event) {
	id := sample.JobID
	queued := es.get(id, "job_enqueued")
	dequeued := es.get(id, "job_dequeued")
	check := es.get(id, "execution_authorization")
	finished := es.get(id, "job_finished")
	observed := es.get(id, "job_observed")
	job := s.Jobs[id]
	if atTime(check, sample.SimulatedAt) && check.Component == "worker" && validCacheActor(check, worker, tenant) {
		sample.Source, sample.Decision, sample.CacheUntil = check.Cache.Source, check.Outcome, check.Cache.CacheUntil
	}
	if !atTime(queued, cacheStart()) || queued.Component != "api" || queued.Outcome != "accepted" ||
		job.AcceptedSeq != queued.Seq || dequeued.Seq <= queued.Seq || !follows(dequeued, gate) || dequeued.Component != "worker" ||
		sample.Source == "" || !follows(check, dequeued) || !follows(finished, check) || finished.Component != "worker" ||
		job.FinishedSeq == nil || *job.FinishedSeq != finished.Seq || job.Status != finished.Outcome ||
		!atTime(observed, sample.SimulatedAt) || observed.Component != "observer" || !follows(observed, finished) {
		return
	}
	applied, ok := observedCacheEffect(s, id)
	if !ok || (applied && observed.Outcome != "committed") ||
		(!applied && (observed.Outcome != "no_effect" || (sample.Decision != "revoked" && sample.Decision != "expired"))) {
		return
	}
	sample.ObservedEffect, sample.ObservedRecord = &applied, &observed.RecordedAt
}

func validCacheActor(event Event, worker, scopeTenant string) bool {
	return event.Cache != nil && event.Cache.Worker == worker && event.Cache.Tenant == scopeTenant
}

func missSource(variant CacheVariant) string {
	if variant == Uncached {
		return sourceDatabase
	}
	return sourceCacheMiss
}

func expectedCacheSample(sample CacheSample, variant CacheVariant, age time.Duration) bool {
	if sample.ObservedEffect == nil {
		return false
	}
	valid, source, decision := false, missSource(variant), "revoked"
	var until *time.Time
	if variant == GrantCeiling {
		decision = "expired"
	}
	if age == 0 || (variant != Uncached && age < min(cacheTTL, cacheGrantDeadline(variant).Sub(cacheStart()))) {
		valid, decision = true, "valid"
		if variant != Uncached {
			expires := cacheStart().Add(min(cacheTTL, cacheGrantDeadline(variant).Sub(cacheStart())))
			until = &expires
			if age != 0 {
				source = sourceCacheHit
			}
		}
	}
	return *sample.ObservedEffect == valid && sample.Source == source && sample.Decision == decision &&
		((until == nil && sample.CacheUntil == nil) || (until != nil && sample.CacheUntil != nil && until.Equal(*sample.CacheUntil)))
}
