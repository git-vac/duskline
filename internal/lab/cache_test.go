package lab

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestCacheKeyAndFixedDeadline(t *testing.T) {
	c := newGrantCache(cacheTTL)
	start := cacheStart()
	key := cacheKey{run: "run", scope: TargetScope()}
	entry := cacheEntry{loadedAt: start, until: start.Add(cacheTTL)}
	c.store(key, entry)
	for _, other := range []cacheKey{
		{run: "other-run", scope: key.scope},
		{run: key.run, scope: Scope{Principal: "other-engineer", Tenant: tenant, Resource: resource}},
		{run: key.run, scope: Scope{Principal: principal, Tenant: controlTenant, Resource: resource}},
		{run: key.run, scope: Scope{Principal: principal, Tenant: tenant, Resource: "other-resource"}},
	} {
		if _, ok := c.lookup(other, start); ok {
			t.Fatalf("cached grant crossed scope: %+v", other)
		}
	}
	for _, age := range []time.Duration{2 * time.Second, 4 * time.Second, cacheTTL - time.Nanosecond} {
		if got, ok := c.lookup(key, start.Add(age)); !ok || !got.until.Equal(entry.until) {
			t.Fatalf("hit at %v did not preserve the original deadline", age)
		}
	}
	if _, ok := c.lookup(key, entry.until); ok {
		t.Fatal("entry remained valid at its exact deadline")
	}
}

func TestObservedCacheWindow(t *testing.T) {
	applied, denied := true, false
	for _, tc := range []struct {
		name        string
		effects     []*bool
		bound       string
		last, first int
	}{
		{"bracket", []*bool{&applied, &applied, &denied}, "bracket", 2, 4},
		{"all denied", []*bool{&denied, &denied, &denied}, "upper", -1, 0},
		{"all committed", []*bool{&applied, &applied, &applied}, "lower", 4, -1},
		{"nonmonotone", []*bool{&applied, &denied, &applied}, "none", 4, 2},
		{"missing", []*bool{&applied, nil, &denied}, "none", 0, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var samples []CacheSample
			for i, effect := range tc.effects {
				samples = append(samples, CacheSample{OffsetSeconds: i * 2, ObservedEffect: effect})
			}
			window := measureCacheWindow(samples)
			readOffset := func(value *int) int {
				if value == nil {
					return -1
				}
				return *value
			}
			if window.Bound != tc.bound || readOffset(window.LastSuccessSeconds) != tc.last || readOffset(window.FirstDenialSeconds) != tc.first {
				t.Fatalf("unexpected window: %+v", window)
			}
		})
	}
}

func TestCachedAuthorizationComparison(t *testing.T) {
	ctx, pool := openTestDB(t)
	reader, err := pgxpool.NewWithConfig(ctx, pool.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reader.Close)
	experiment := Experiment{Service: Service{DB: pool}, Worker: Worker{DB: pool}, Observer: Observer{DB: reader}}
	seen := make(map[string]bool)
	for range 2 {
		for _, variant := range []CacheVariant{Uncached, Cached, GrantCeiling} {
			r := experiment.RunCache(ctx, variant)
			if seen[r.RunID] || r.Contract != "matched" || r.Snapshot.Counters[controlTenant] != 0 {
				t.Fatalf("%s contract %s: %s", variant, r.Contract, r.Problem)
			}
			seen[r.RunID] = true
			switch variant {
			case Uncached:
				if r.Policy != "satisfied" || r.Window.Bound != "upper" || r.Window.LastSuccessSeconds != nil || *r.Window.FirstDenialSeconds != 0 {
					t.Fatalf("uncached window: %+v", r.Window)
				}
			case Cached:
				if r.Policy != "violated" || r.Window.Bound != "bracket" || *r.Window.LastSuccessSeconds != 4 || *r.Window.FirstDenialSeconds != 6 {
					t.Fatalf("cached window: %+v", r.Window)
				}
				for i, sample := range r.Samples {
					if i < 3 && (sample.Source != sourceCacheHit || !sample.CacheUntil.Equal(cacheStart().Add(cacheTTL))) {
						t.Fatalf("scheduled hit extended the fixed TTL: %+v", sample)
					}
					if i >= 3 && (sample.Source != sourceCacheMiss || sample.Decision != "revoked") {
						t.Fatalf("exact or later TTL probe did not revalidate: %+v", sample)
					}
				}
				partial := *r.Snapshot
				partial.Events = slices.DeleteFunc(slices.Clone(partial.Events), func(e Event) bool {
					return e.JobID == r.Samples[2].JobID && e.Name == "job_observed"
				})
				missing := EvaluateCache(partial)
				if missing.Contract != "inconclusive" || missing.Policy != "violated" || missing.Window.Bound != "none" ||
					*missing.Window.LastSuccessSeconds != 2 || *missing.Window.FirstDenialSeconds != 6 ||
					missing.Samples[2].ObservedEffect != nil || missing.Samples[2].Source != sourceCacheHit {
					t.Fatalf("missing observer evidence promoted a hit to an effect or lost other samples: %+v", missing.Window)
				}
			case GrantCeiling:
				if r.Policy != "satisfied" || r.Window != nil || r.Snapshot.RevokedAt != nil || r.Samples[0].Source != sourceCacheHit ||
					!r.Samples[0].CacheUntil.Equal(r.Snapshot.ExpiresAt) || r.Samples[1].Decision != "expired" || r.Samples[1].Source != sourceCacheMiss {
					t.Fatalf("grant ceiling was not applied: %+v", r.Samples)
				}
			}
		}
	}
}

func TestRolledBackWorkerDoesNotWarmCache(t *testing.T) {
	ctx, pool := openTestDB(t)
	service := Service{DB: pool}
	run, _, err := service.setup(ctx, Execution, modelFixture{cache: Cached})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{OrdinaryJob, DelayedJob} {
		admission, err := service.Submit(ctx, run, id, TargetScope(), nil)
		if err != nil || !admission.Accepted {
			t.Fatalf("admit %s: %+v, %v", id, admission, err)
		}
	}
	worker := Worker{DB: pool, cache: newGrantCache(cacheTTL)}
	interrupted := errors.New("interrupt before effect commit")
	worker.beforeEffect = func(context.Context, effectCheckpoint) (*int64, error) { return nil, interrupted }
	if _, err := worker.Process(ctx, run, OrdinaryJob, nil); !errors.Is(err, interrupted) {
		t.Fatalf("expected controlled worker rollback, got %v", err)
	}
	if _, err := service.Revoke(ctx, run, DelayedJob, nil); err != nil {
		t.Fatal(err)
	}
	worker.beforeEffect = nil
	job, err := worker.Process(ctx, run, DelayedJob, nil)
	if err != nil || job.Status != "denied" {
		t.Fatalf("uncommitted authorization populated the cache: %+v, %v", job, err)
	}
}
