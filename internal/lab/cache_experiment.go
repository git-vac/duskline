package lab

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

type CacheVariant string

const (
	Uncached     CacheVariant = "uncached"
	Cached       CacheVariant = "cached"
	GrantCeiling CacheVariant = "grant_ceiling"

	cacheTTL        = 8 * time.Second
	cacheCadence    = 2 * time.Second
	cacheRevokeAge  = 2 * time.Second
	cacheCeilingAge = 4 * time.Second
	coldJob         = "cold"
	scopeProbeJob   = "unrelated-scope"
	scheduledWorker = "scheduled-worker"
	coldWorker      = "cold-worker"
)

type CacheClock struct {
	Variant CacheVariant `json:"variant"`
	Now     time.Time    `json:"now"`
}

type cacheProbe struct {
	job string
	age time.Duration
}

func cacheStart() time.Time { return time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC) }

func cacheGrantDeadline(variant CacheVariant) time.Time {
	if variant == GrantCeiling {
		return cacheStart().Add(cacheCeilingAge)
	}
	return cacheStart().Add(time.Hour)
}

func cacheProbes(variant CacheVariant) []cacheProbe {
	last := cacheRevokeAge + 4*cacheCadence
	if variant == GrantCeiling {
		last = cacheCeilingAge + cacheCadence
	}
	var probes []cacheProbe
	for age := cacheCadence; age <= last; age += cacheCadence {
		probes = append(probes, cacheProbe{job: fmt.Sprintf("probe-%02ds", age/time.Second), age: age})
	}
	return probes
}

func (e Experiment) RunCache(ctx context.Context, variant CacheVariant) (result CacheResult) {
	ctx, span := operationSpan(ctx, "experiment.cache."+string(variant), "", DelayedJob)
	defer span.End()
	result = newCacheResult("", variant)
	if variant != Cached && variant != Uncached && variant != GrantCeiling {
		return result.fail("select cache variant", fmt.Errorf("unknown variant %q", variant))
	}
	run, seq, err := e.Service.setup(ctx, Execution, modelFixture{cache: variant})
	result.RunID = run
	if err != nil {
		return result.fail("create cache fixture", err)
	}
	defer func() {
		if result.Problem == "" || result.Snapshot != nil {
			return
		}
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if snapshot, err := e.Observer.Read(readCtx, run); err == nil {
			partial := EvaluateCache(snapshot)
			partial.Problem = result.Problem
			partial.Contract = "inconclusive"
			result = partial
		}
	}()
	warm, cold := e.Worker, e.Worker
	warm.name, cold.name = scheduledWorker, coldWorker
	if variant != Uncached {
		warm.cache, cold.cache = newGrantCache(cacheTTL), newGrantCache(cacheTTL)
	}
	probes := cacheProbes(variant)
	jobs := []string{OrdinaryJob}
	if variant != GrantCeiling {
		jobs = append(jobs, coldJob)
	}
	for _, probe := range probes {
		jobs = append(jobs, probe.job)
	}
	for _, job := range jobs {
		admission, err := e.Service.Submit(ctx, run, job, TargetScope(), &seq)
		if err != nil || !admission.Accepted {
			return result.fail("pre-admit "+job, err)
		}
		seq = admission.Event
	}
	seq, err = e.processCacheJob(ctx, warm, run, OrdinaryJob, cacheStart(), seq)
	if err != nil {
		return result.fail("warm the scheduled worker", err)
	}
	if variant != GrantCeiling {
		seq, err = e.revokeForCacheRun(ctx, run, seq, jobs)
		if err != nil {
			return result.fail("confirm revocation and run isolation controls", err)
		}
		fresh, err := e.Service.Submit(ctx, run, FreshJob, TargetScope(), &seq)
		if err != nil || fresh.Accepted {
			return result.fail("confirm fresh admission is denied after revocation", err)
		}
		unrelated := TargetScope()
		unrelated.Tenant = controlTenant
		seq, err = warm.probeScope(ctx, run, scopeProbeJob, unrelated, fresh.Event)
		if err != nil {
			return result.fail("check independent tenant on scheduled worker", err)
		}
		seq, err = e.processCacheJob(ctx, cold, run, coldJob, cacheStart().Add(cacheRevokeAge), seq)
		if err != nil {
			return result.fail("process cold-worker control", err)
		}
	}
	for i, probe := range probes {
		at := cacheStart().Add(probe.age)
		if i != 0 || variant == GrantCeiling {
			seq, err = e.advanceCacheClock(ctx, run, probe.job, at, seq)
			if err != nil {
				return result.fail("advance clock for "+probe.job, err)
			}
		}
		seq, err = e.processCacheJob(ctx, warm, run, probe.job, at, seq)
		if err != nil {
			return result.fail("process or observe "+probe.job, err)
		}
	}
	snapshot, err := e.Observer.Read(ctx, run)
	if err != nil {
		return result.fail("read final cache snapshot", err)
	}
	return EvaluateCache(snapshot)
}

func (e Experiment) revokeForCacheRun(ctx context.Context, run string, cause int64, jobs []string) (int64, error) {
	at := cacheStart().Add(cacheRevokeAge)
	advanced, err := e.advanceCacheClock(ctx, run, DelayedJob, at, cause)
	if err != nil {
		return 0, err
	}
	revoked, err := e.Service.Revoke(ctx, run, DelayedJob, &advanced)
	if err != nil {
		return 0, err
	}
	snapshot, err := e.Observer.Read(ctx, run)
	if err != nil {
		return 0, err
	}
	if snapshot.Cache == nil || !snapshot.Cache.Now.Equal(at) || snapshot.RevokedAt == nil ||
		!snapshot.baselineOK() || len(snapshot.Jobs) != len(jobs) {
		return 0, fmt.Errorf("observer did not see revocation, queued workload and unchanged control together")
	}
	for _, job := range jobs[1:] {
		if snapshot.Jobs[job].Status != "queued" {
			return 0, fmt.Errorf("%s was not queued in the revocation snapshot", job)
		}
	}
	return e.recordCacheEvent(ctx, runEvent(run, DelayedJob, "coordinator", "revocation_confirmed", "visible", &revoked), at)
}

func (e Experiment) advanceCacheClock(ctx context.Context, run, job string, at time.Time, cause int64) (int64, error) {
	var seq int64
	err := transact(ctx, e.Service.DB, pgx.TxOptions{}, func(tx pgx.Tx) error {
		updated, err := tx.Exec(ctx, `UPDATE duskline.cache_clocks SET now_at = $2 WHERE run_id = $1 AND now_at = $3`,
			run, at, at.Add(-cacheCadence))
		if err != nil {
			return err
		}
		if updated.RowsAffected() != 1 {
			return fmt.Errorf("clock did not advance to the next scheduled probe")
		}
		event := runEvent(run, job, "coordinator", "clock_advanced", "scheduled", &cause)
		event.SimulatedAt = &at
		seq, err = record(ctx, tx, event)
		return err
	})
	return seq, err
}

func (e Experiment) processCacheJob(ctx context.Context, worker Worker, run, id string, at time.Time, cause int64) (int64, error) {
	job, err := worker.Process(ctx, run, id, &cause)
	if err != nil {
		return 0, err
	}
	snapshot, err := e.Observer.Read(ctx, run)
	if err != nil {
		return 0, err
	}
	observed := snapshot.Jobs[id]
	if snapshot.Cache == nil || !snapshot.Cache.Now.Equal(at) || observed.FinishedSeq == nil || job.FinishedSeq == nil ||
		*observed.FinishedSeq != *job.FinishedSeq {
		return 0, fmt.Errorf("terminal job was missing from its scheduled observer snapshot")
	}
	applied, ok := observedCacheEffect(snapshot, id)
	if !ok {
		return 0, fmt.Errorf("observer could not reconcile resource and ledger for %s", id)
	}
	outcome := "no_effect"
	if applied {
		outcome = "committed"
	}
	return e.recordCacheEvent(ctx, runEvent(run, id, "observer", "job_observed", outcome, observed.FinishedSeq), at)
}

func (e Experiment) recordCacheEvent(ctx context.Context, event Event, at time.Time) (int64, error) {
	var seq int64
	err := transact(ctx, e.Service.DB, pgx.TxOptions{}, func(tx pgx.Tx) error {
		event.SimulatedAt = &at
		var err error
		seq, err = record(ctx, tx, event)
		return err
	})
	return seq, err
}

func observedCacheEffect(s Snapshot, id string) (bool, bool) {
	job, exists := s.Jobs[id]
	if !exists || job.Scope != TargetScope() || job.FinishedSeq == nil {
		return false, false
	}
	effect, hasEffect := s.Effects[id]
	switch job.Status {
	case "applied":
		return true, hasEffect && effect.JobID == id && effect.Tenant == tenant && effect.Resource == resource &&
			effect.After == effect.Before+1 && s.Counters[tenant] >= effect.After
	case "denied":
		return false, !hasEffect
	default:
		return false, false
	}
}
