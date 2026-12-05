package lab

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

type ExpirySchedule string

const (
	CheckAfterDeadline  ExpirySchedule = "check_after_deadline"
	CheckBeforeDeadline ExpirySchedule = "check_before_deadline"
	deadlineJob                        = "at-deadline"
)

type ExpiryClock struct {
	Schedule ExpirySchedule `json:"schedule"`
	Now      time.Time      `json:"now"`
}

func (e Experiment) RunExpiry(ctx context.Context, mode Mode, schedule ExpirySchedule) Result {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ctx, span := operationSpan(ctx, "experiment.expiry."+string(mode)+"."+string(schedule), "", DelayedJob)
	defer span.End()
	result := expiryResult("", mode, schedule)
	if schedule != CheckAfterDeadline && (schedule != CheckBeforeDeadline || mode != Execution) {
		return result.fail("select expiry fixture", fmt.Errorf("unsupported schedule %q for mode %q", schedule, mode))
	}
	run, created, err := e.Service.setup(ctx, mode, modelFixture{expiry: schedule})
	result.RunID = run
	if err != nil {
		return result.fail("create expiry fixture", err)
	}
	ordinary, err := e.Service.Submit(ctx, run, OrdinaryJob, TargetScope(), &created)
	if err != nil || !ordinary.Accepted {
		return result.fail("admit ordinary job just before deadline", err)
	}
	baseline, err := e.Worker.Process(ctx, run, OrdinaryJob, nil)
	if err != nil || baseline.Status != "applied" {
		return result.fail("complete ordinary job just before deadline", err)
	}
	queued, err := e.Service.Submit(ctx, run, DelayedJob, TargetScope(), baseline.FinishedSeq)
	if err != nil || !queued.Accepted {
		return result.fail("admit delayed job just before deadline", err)
	}
	before, err := e.Observer.Read(ctx, run)
	if err != nil || !before.waitingForExpiryEffect(-time.Microsecond) {
		return result.fail("observe committed admission before deadline", err)
	}

	predecessor := queued.Event
	var release chan int64
	var finished chan workerReply
	if schedule == CheckBeforeDeadline {
		var checked <-chan grantDecision
		checked, release, finished = e.pauseAfterCheck(ctx, run)
		select {
		case decision := <-checked:
			if decision.outcome != "valid" || decision.simulatedAt == nil || !decision.simulatedAt.Equal(before.Expiry.Now) {
				return result.fail("confirm execution check before deadline", nil)
			}
			seq, err := e.expiryEvent(ctx, run, "worker_check_confirmed", "valid", &predecessor, decision.simulatedAt)
			if err != nil {
				return result.fail("record worker check acknowledgement", err)
			}
			predecessor = seq
		case reply := <-finished:
			return result.fail("worker finished before the post-check barrier", reply.err)
		case <-ctx.Done():
			return result.fail("wait for execution check", ctx.Err())
		}
	}

	deadline, err := e.advanceExpiryClock(ctx, run, 0, predecessor)
	if err != nil {
		return result.fail("reach the scheduled deadline", err)
	}
	predecessor = deadline
	if schedule == CheckAfterDeadline {
		atDeadline, err := e.Service.Submit(ctx, run, deadlineJob, TargetScope(), &deadline)
		if err != nil || atDeadline.Accepted {
			return result.fail("confirm fresh admission is denied at the exact deadline", err)
		}
		predecessor = atDeadline.Event
	}
	advanced, err := e.advanceExpiryClock(ctx, run, 1, predecessor)
	if err != nil {
		return result.fail("move authorization clock past deadline", err)
	}
	after, err := e.Observer.Read(ctx, run)
	if err != nil || !after.waitingForExpiryEffect(time.Microsecond) {
		return result.fail("observe elapsed deadline before the effect", err)
	}
	gate, err := e.expiryEvent(ctx, run, "worker_released", "expired_clock_visible", &advanced, &after.Expiry.Now)
	if err != nil {
		return result.fail("release delayed worker after deadline", err)
	}

	var terminal *int64
	if release != nil {
		release <- gate
		reply := waitFor(ctx, finished)
		err = reply.err
		if reply.seq != 0 {
			terminal = &reply.seq
		}
	} else {
		job, processErr := e.Worker.Process(ctx, run, DelayedJob, &gate)
		terminal, err = job.FinishedSeq, processErr
	}
	if err != nil || terminal == nil {
		return result.fail("await delayed worker transaction", err)
	}
	fresh, err := e.Service.Submit(ctx, run, FreshJob, TargetScope(), terminal)
	if err != nil || fresh.Accepted {
		return result.fail("confirm fresh admission after the deadline is denied", err)
	}
	final, err := e.Observer.Read(ctx, run)
	if err != nil {
		return result.fail("observe final expiry state", err)
	}
	return Evaluate(final)
}

func (s Snapshot) waitingForExpiryEffect(offset time.Duration) bool {
	return s.baselineOK() && s.Jobs[DelayedJob].Status == "queued" && s.RevokedAt == nil &&
		s.Expiry != nil && s.Expiry.Now.Equal(s.ExpiresAt.Add(offset))
}

func (e Experiment) pauseAfterCheck(ctx context.Context, run string) (<-chan grantDecision, chan int64, chan workerReply) {
	checked := make(chan grantDecision, 1)
	release := make(chan int64, 1)
	finished := make(chan workerReply, 1)
	worker := e.Worker
	worker.beforeEffect = func(ctx context.Context, checkpoint effectCheckpoint) (*int64, error) {
		checked <- checkpoint.decision
		select {
		case seq := <-release:
			return &seq, nil
		case <-ctx.Done():
			return nil, fmt.Errorf("worker still paused after authorization: %w", ctx.Err())
		}
	}
	go func() {
		job, err := worker.Process(ctx, run, DelayedJob, nil)
		reply := workerReply{err: err}
		if job.FinishedSeq != nil {
			reply.seq = *job.FinishedSeq
		}
		finished <- reply
	}()
	return checked, release, finished
}

func (e Experiment) advanceExpiryClock(ctx context.Context, run string, offset int, cause int64) (int64, error) {
	var seq int64
	err := transact(ctx, e.Service.DB, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var now time.Time
		// Deliberately never lock the grant when advancing the separate clock row.
		err := tx.QueryRow(ctx, `UPDATE duskline.expiry_clocks c
			SET now_at = g.expires_at + $2::integer * interval '1 microsecond'
			FROM duskline.grants g WHERE g.run_id = c.run_id AND c.run_id = $1
			AND c.now_at = g.expires_at + ($2::integer - 1) * interval '1 microsecond' AND g.revoked_at IS NULL
			RETURNING c.now_at`, run, offset).Scan(&now)
		if err != nil {
			return fmt.Errorf("advance simulated authorization clock to deadline %+d µs: %w", offset, err)
		}
		name := "deadline_reached"
		if offset == 1 {
			name = "clock_advanced"
		}
		event := runEvent(run, DelayedJob, "coordinator", name, "expired", &cause)
		event.SimulatedAt = &now
		seq, err = record(ctx, tx, event)
		return err
	})
	return seq, err
}

func (e Experiment) expiryEvent(ctx context.Context, run, name, outcome string, cause *int64, at *time.Time) (int64, error) {
	var seq int64
	err := transact(ctx, e.Service.DB, pgx.TxOptions{}, func(tx pgx.Tx) error {
		event := runEvent(run, DelayedJob, "coordinator", name, outcome, cause)
		event.SimulatedAt = at
		var err error
		seq, err = record(ctx, tx, event)
		return err
	})
	return seq, err
}
