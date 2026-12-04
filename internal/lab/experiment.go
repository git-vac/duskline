package lab

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

type Experiment struct {
	Service  Service
	Worker   Worker
	Observer Observer
}

type workerReply struct {
	seq int64
	err error
}

func (e Experiment) Run(ctx context.Context, mode Mode) Result {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ctx, span := operationSpan(ctx, "experiment."+string(mode), "", DelayedJob)
	defer span.End()
	run, created, err := e.Service.Setup(ctx, mode)
	result := newResult(run, mode)
	if err != nil {
		return result.fail("create fixture", err)
	}
	ordinary, err := e.Service.Submit(ctx, run, OrdinaryJob, TargetScope(), &created)
	if err != nil || !ordinary.Accepted {
		return result.fail("submit ordinary job", err)
	}
	baseline, err := e.Worker.Process(ctx, run, OrdinaryJob, nil)
	if err != nil || baseline.Status != "applied" {
		return result.fail("process ordinary job", err)
	}
	initial, err := e.Observer.Read(ctx, run)
	if err != nil || !initial.baselineOK() {
		return result.fail("observe ordinary effect and untouched control", err)
	}

	// The worker goroutine acknowledges its barrier before the delayed job can be submitted.
	paused := make(chan workerReply, 1)
	released := make(chan int64, 1)
	finished := make(chan workerReply, 1)
	go e.delayedWorker(ctx, run, baseline.FinishedSeq, paused, released, finished)
	ready := waitFor(ctx, paused)
	if ready.err != nil {
		return result.fail("wait for worker barrier", ready.err)
	}

	queued, err := e.Service.Submit(ctx, run, DelayedJob, TargetScope(), &ready.seq)
	if err != nil || !queued.Accepted {
		return result.fail("submit delayed job", err)
	}
	before, err := e.Observer.Read(ctx, run)
	if err != nil || before.Jobs[DelayedJob].Status != "queued" || before.RevokedAt != nil || !before.baselineOK() {
		return result.fail("observe queued job before revocation", err)
	}
	revoked, err := e.Service.Revoke(ctx, run, DelayedJob, &queued.Event)
	if err != nil {
		return result.fail("commit grant revocation", err)
	}
	after, err := e.Observer.Read(ctx, run)
	if err != nil || after.Jobs[DelayedJob].Status != "queued" || after.RevokedAt == nil || !after.baselineOK() {
		return result.fail("observe committed revocation while worker is paused", err)
	}
	gate, err := gateEvent(ctx, e.Service.DB, run, "worker_released", "revocation_visible", &revoked)
	if err != nil {
		return result.fail("record worker release", err)
	}
	released <- gate
	handled := waitFor(ctx, finished)
	if handled.err != nil {
		return result.fail("wait for worker completion", handled.err)
	}

	fresh, err := e.Service.Submit(ctx, run, FreshJob, TargetScope(), &handled.seq)
	if err != nil || fresh.Accepted {
		return result.fail("confirm fresh admission is denied", err)
	}
	snapshot, err := e.Observer.Read(ctx, run)
	if err != nil {
		return result.fail("observe final state", err)
	}
	return Evaluate(snapshot)
}

func (e Experiment) delayedWorker(ctx context.Context, run string, cause *int64, paused chan<- workerReply,
	released <-chan int64, finished chan<- workerReply) {
	seq, err := gateEvent(ctx, e.Worker.DB, run, "worker_paused", "waiting", cause)
	paused <- workerReply{seq: seq, err: err}
	if err != nil {
		return
	}
	select {
	case release := <-released:
		job, err := e.Worker.Process(ctx, run, DelayedJob, &release)
		reply := workerReply{err: err}
		if job.FinishedSeq != nil {
			reply.seq = *job.FinishedSeq
		}
		finished <- reply
	case <-ctx.Done():
		finished <- workerReply{err: fmt.Errorf("worker still paused: %w", ctx.Err())}
	}
}

func gateEvent(ctx context.Context, db DB, run, name, outcome string, cause *int64) (int64, error) {
	component := "worker"
	if name == "worker_released" {
		component = "coordinator"
	}
	var seq int64
	err := transact(ctx, db, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var err error
		seq, err = record(ctx, tx, runEvent(run, DelayedJob, component, name, outcome, cause))
		return err
	})
	return seq, err
}

func waitFor(ctx context.Context, ch <-chan workerReply) workerReply {
	select {
	case reply := <-ch:
		return reply
	case <-ctx.Done():
		return workerReply{err: ctx.Err()}
	}
}
