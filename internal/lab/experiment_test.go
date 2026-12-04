package lab

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func openTestDB(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	url := os.Getenv("DUSKLINE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set DUSKLINE_TEST_DATABASE_URL to run the PostgreSQL integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal("invalid test database configuration")
	}
	t.Cleanup(pool.Close)
	if err := Init(ctx, pool); err != nil {
		t.Fatalf("initialize test schema: %v", err)
	}
	return ctx, pool
}

func TestMissingEvidenceIsInconclusive(t *testing.T) {
	r := Evaluate(Snapshot{RunID: "test", Mode: Execution})
	if r.ObservedEffect != nil || r.Policy != "inconclusive" || r.Contract != "inconclusive" || r.Problem == "" {
		t.Fatalf("missing evidence must stay inconclusive: %+v", r)
	}
}

func TestRepeatedComparison(t *testing.T) {
	ctx, pool := openTestDB(t)
	reader, err := pgxpool.NewWithConfig(ctx, pool.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reader.Close)
	e := Experiment{Service: Service{DB: pool}, Worker: Worker{DB: pool}, Observer: Observer{DB: reader}}
	seen := make(map[string]bool)
	for i := 0; i < 2; i++ {
		for _, mode := range []Mode{Enqueue, Execution} {
			r := e.Run(ctx, mode)
			if seen[r.RunID] || r.Contract != "matched" || r.ObservedEffect == nil || *r.ObservedEffect != (mode == Enqueue) {
				t.Fatalf("comparison %d, mode %s yielded %s: %s", i+1, mode, r.Contract, r.Problem)
			}
			seen[r.RunID] = true
			policy := "satisfied"
			if mode == Enqueue {
				policy = "violated"
			}
			if r.Policy != policy || r.Snapshot.Counters[controlTenant] != 0 {
				t.Fatalf("mode %s: expected policy %s and untouched unrelated tenant", mode, policy)
			}
			snapshot := *r.Snapshot
			snapshot.Events = append([]Event{}, snapshot.Events[:len(snapshot.Events)-1]...)
			if Evaluate(snapshot).ObservedEffect != nil {
				t.Fatal("a missing fresh-denial event was treated as conclusive")
			}
		}
	}
}

func TestWorkerRollbackAndDuplicateDelivery(t *testing.T) {
	ctx, pool := openTestDB(t)
	service, observer := Service{DB: pool}, Observer{DB: pool}
	run := queuedFixture(t, ctx, service)
	unrelated := TargetScope()
	unrelated.Tenant = controlTenant
	admission, err := service.Submit(ctx, run, "unrelated-attempt", unrelated, nil)
	if err != nil || admission.Accepted {
		t.Fatalf("foreign tenant admission = %+v, %v", admission, err)
	}
	interrupted := errors.New("test: worker interrupted before applying the effect")
	failed := Worker{DB: pool, beforeEffect: func(context.Context, effectCheckpoint) (*int64, error) { return nil, interrupted }}
	if _, err := failed.Process(ctx, run, DelayedJob, nil); !errors.Is(err, interrupted) {
		t.Fatalf("worker interruption = %v", err)
	}
	before, err := observer.Read(ctx, run)
	if err != nil || !before.countersAre(0) || len(before.Effects) != 0 || before.Jobs[DelayedJob].Status != "queued" {
		t.Fatalf("interrupted worker changed committed state: %+v, %v", before, err)
	}
	for _, event := range before.Events {
		if event.Component == "worker" {
			t.Fatalf("interrupted worker left an uncommitted event visible: %+v", event)
		}
	}

	worker := Worker{DB: pool}
	results := make(chan workerReply, 2)
	for i := 0; i < 2; i++ {
		go func() {
			job, err := worker.Process(ctx, run, DelayedJob, nil)
			reply := workerReply{err: err}
			if job.FinishedSeq != nil {
				reply.seq = *job.FinishedSeq
			}
			results <- reply
		}()
	}
	first, second := waitFor(ctx, results), waitFor(ctx, results)
	if first.err != nil || second.err != nil || first.seq == 0 || first.seq != second.seq {
		t.Fatalf("duplicate worker results: %+v, %+v", first, second)
	}
	state, err := observer.Read(ctx, run)
	if err != nil || !state.countersAre(1) || len(state.Effects) != 1 || !state.effectMatches(DelayedJob, 0) {
		t.Fatalf("duplicate delivery did not produce exactly one committed effect: %+v, %v", state, err)
	}
}

func TestRevocationWaitsForExecutionCheckAndWrite(t *testing.T) {
	ctx, pool := openTestDB(t)
	service, observer := Service{DB: pool}, Observer{DB: pool}
	run := queuedFixture(t, ctx, service)
	revoker, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	workerCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	checked := make(chan uint32, 1)
	proceed := make(chan struct{})
	worker := Worker{DB: pool, beforeEffect: func(ctx context.Context, checkpoint effectCheckpoint) (*int64, error) {
		checked <- checkpoint.pid
		select {
		case <-proceed:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	processed := make(chan workerReply, 1)
	go func() {
		job, err := worker.Process(workerCtx, run, DelayedJob, nil)
		reply := workerReply{err: err}
		if job.FinishedSeq != nil {
			reply.seq = *job.FinishedSeq
		}
		processed <- reply
	}()
	var workerPID uint32
	select {
	case workerPID = <-checked:
	case <-ctx.Done():
		revoker.Release()
		t.Fatalf("worker never reached the post-check barrier: %v", ctx.Err())
	}
	revokerPID := revoker.Conn().PgConn().PID()
	revoked := make(chan workerReply, 1)
	go func() {
		defer revoker.Release()
		seq, err := (Service{DB: revoker}).Revoke(workerCtx, run, DelayedJob, nil)
		revoked <- workerReply{seq: seq, err: err}
	}()

	// Poll for an actual server-side lock dependency. Elapsed time alone is insufficient.
	awaitBlocked(t, ctx, pool, workerPID, revokerPID)
	before, err := observer.Read(ctx, run)
	if err != nil || before.RevokedAt != nil || !before.countersAre(0) {
		t.Fatalf("effect or revocation visible during the check/write pause: %+v, %v", before, err)
	}
	close(proceed)
	end, revoke := waitFor(ctx, processed), waitFor(ctx, revoked)
	if end.err != nil || revoke.err != nil || end.seq == 0 || revoke.seq <= end.seq {
		t.Fatalf("expected the effect transaction before revocation: %+v, %+v", end, revoke)
	}
	after, err := observer.Read(ctx, run)
	if err != nil || after.RevokedAt == nil || !after.countersAre(1) || !after.effectMatches(DelayedJob, 0) {
		t.Fatalf("final snapshot did not confirm both committed changes: %+v, %v", after, err)
	}
}

func awaitBlocked(t *testing.T, ctx context.Context, pool *pgxpool.Pool, blocker, blocked uint32) {
	t.Helper()
	deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting bool
		err := pool.QueryRow(deadline, `SELECT $1::int = ANY(pg_blocking_pids($2::int))`, int32(blocker), int32(blocked)).Scan(&waiting)
		if err != nil {
			t.Fatalf("read PostgreSQL blocking state: %v", err)
		}
		if waiting {
			return
		}
		select {
		case <-deadline.Done():
			t.Fatalf("PostgreSQL never showed revoker PID %d blocked by worker PID %d", blocked, blocker)
		case <-ticker.C:
		}
	}
}

type failFinalObservation struct {
	DB
	reads  int
	failAt int
}

func (db *failFinalObservation) BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error) {
	db.reads++
	if db.reads == db.failAt {
		interrupted, cancel := context.WithCancel(ctx)
		cancel()
		return db.DB.BeginTx(interrupted, opts)
	}
	return db.DB.BeginTx(ctx, opts)
}

func TestInterruptedObservation(t *testing.T) {
	ctx, pool := openTestDB(t)
	e := Experiment{
		Service: Service{DB: pool}, Worker: Worker{DB: pool},
		Observer: Observer{DB: &failFinalObservation{DB: pool, failAt: 4}},
	}
	result := e.Run(ctx, Execution)
	if result.ObservedEffect != nil || result.Policy != "inconclusive" || result.Problem == "" {
		t.Fatalf("interrupted observer supplied a definitive judgment: %+v", result)
	}
	recovered, err := (Observer{DB: pool}).Read(ctx, result.RunID)
	if err != nil || Evaluate(recovered).Contract != "matched" {
		t.Fatalf("could not recover completed evidence after observer interruption: %v", err)
	}
}

func queuedFixture(t *testing.T, ctx context.Context, service Service) string {
	t.Helper()
	run, _, err := service.Setup(ctx, Execution)
	if err != nil {
		t.Fatal(err)
	}
	admission, err := service.Submit(ctx, run, DelayedJob, TargetScope(), nil)
	if err != nil || !admission.Accepted {
		t.Fatalf("queue fixture job: %+v, %v", admission, err)
	}
	return run
}
