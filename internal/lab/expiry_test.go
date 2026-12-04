package lab

import (
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestScheduledExpiryTwice(t *testing.T) {
	ctx, pool := openTestDB(t)
	reader, err := pgxpool.NewWithConfig(ctx, pool.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reader.Close)
	experiment := Experiment{Service: Service{DB: pool}, Worker: Worker{DB: pool}, Observer: Observer{DB: reader}}
	cases := []struct {
		mode     Mode
		schedule ExpirySchedule
		applies  bool
		judgment string
	}{
		{Enqueue, CheckAfterDeadline, true, "violated"},
		{Execution, CheckAfterDeadline, false, "satisfied"},
		{Execution, CheckBeforeDeadline, true, "violated"},
	}
	seen := make(map[string]bool)
	for i := 0; i < 2; i++ {
		for _, fixture := range cases {
			r := experiment.RunExpiry(ctx, fixture.mode, fixture.schedule)
			if seen[r.RunID] || r.Contract != "matched" || r.Policy != fixture.judgment ||
				r.ObservedEffect == nil || *r.ObservedEffect != fixture.applies {
				t.Fatalf("comparison %d %s/%s: %s (%s)", i+1, fixture.mode, fixture.schedule, r.Contract, r.Problem)
			}
			seen[r.RunID] = true
			snapshot, err := experiment.Observer.Read(ctx, r.RunID)
			if err != nil || Evaluate(snapshot).Contract != "matched" {
				t.Fatalf("re-read %s: %v", r.RunID, err)
			}
			if snapshot.Counters[controlTenant] != 0 || !snapshot.effectMatches(OrdinaryJob, 0) || snapshot.RevokedAt != nil {
				t.Fatalf("expiry controls failed in %s", r.RunID)
			}
			for _, event := range snapshot.Events {
				if event.JobID == deadlineJob && (event.Outcome != "expired" || event.SimulatedAt == nil || !event.SimulatedAt.Equal(snapshot.ExpiresAt)) {
					t.Fatalf("exact-deadline probe used unexpected time or result: %+v", event)
				}
				if event.JobID == FreshJob && (event.Outcome != "expired" || event.SimulatedAt == nil || !event.SimulatedAt.Equal(snapshot.ExpiresAt.Add(time.Microsecond))) {
					t.Fatalf("post-deadline probe used unexpected time or result: %+v", event)
				}
			}
			for _, removed := range []string{"deadline_reached", "worker_released"} {
				partial := snapshot
				partial.Events = slices.DeleteFunc(slices.Clone(snapshot.Events), func(e Event) bool { return e.Name == removed })
				if result := Evaluate(partial); result.ObservedEffect != nil || result.Policy != "inconclusive" {
					t.Fatalf("missing %s was treated as conclusive in %s", removed, r.RunID)
				}
			}
			if fixture.schedule == CheckBeforeDeadline {
				for _, eventName := range []string{"worker_check_confirmed", "worker_resumed"} {
					partial := snapshot
					partial.Events = slices.Clone(snapshot.Events)
					for i := range partial.Events {
						if partial.Events[i].Name == eventName {
							partial.Events[i].SimulatedAt = nil
						}
					}
					if result := Evaluate(partial); result.ObservedEffect != nil || result.Policy != "inconclusive" {
						t.Fatalf("missing simulated time for %s was treated as conclusive", eventName)
					}
				}
			}
		}
	}
}

func TestExpiryInterruptedObservation(t *testing.T) {
	ctx, pool := openTestDB(t)
	experiment := Experiment{
		Service: Service{DB: pool}, Worker: Worker{DB: pool},
		Observer: Observer{DB: &failFinalObservation{DB: pool, failAt: 3}},
	}
	r := experiment.RunExpiry(ctx, Execution, CheckBeforeDeadline)
	if r.ObservedEffect != nil || r.Contract != "inconclusive" || r.Policy != "inconclusive" || r.Problem == "" {
		t.Fatalf("interrupted expiry observation supplied a definitive judgment: %+v", r)
	}
	snapshot, err := (Observer{DB: pool}).Read(ctx, r.RunID)
	if err != nil || Evaluate(snapshot).Contract != "matched" {
		t.Fatalf("expiry evidence was unavailable after interrupted observation: %v", err)
	}
}
