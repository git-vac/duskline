package lab

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

type Worker struct {
	DB    DB
	name  string
	cache *grantCache
	// The expiry experiment and lock test stop here while the transaction holds its locks.
	beforeEffect func(context.Context, effectCheckpoint) (*int64, error)
}

type effectCheckpoint struct {
	pid      uint32
	decision grantDecision
}

type Job struct {
	ID          string `json:"id"`
	Scope       Scope  `json:"scope"`
	Status      string `json:"status"`
	AcceptedSeq int64  `json:"accepted_seq"`
	FinishedSeq *int64 `json:"finished_seq,omitempty"`
}

func (w Worker) Process(ctx context.Context, run, id string, release *int64) (Job, error) {
	ctx, span := operationSpan(ctx, "worker.process", run, id)
	defer span.End()
	job := Job{ID: id}
	var fill *cacheEntry
	err := transact(ctx, w.DB, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		var mode Mode
		err := tx.QueryRow(ctx, `SELECT j.principal, j.tenant, j.resource, j.status, j.accepted_seq, j.finished_seq, r.mode
			FROM duskline.jobs j JOIN duskline.runs r ON r.id = j.run_id
			WHERE j.run_id = $1 AND j.id = $2 FOR UPDATE OF j`, run, id).
			Scan(&job.Scope.Principal, &job.Scope.Tenant, &job.Scope.Resource, &job.Status, &job.AcceptedSeq, &job.FinishedSeq, &mode)
		if err != nil {
			return fmt.Errorf("lock job %q in run %q: %w", id, run, err)
		}
		if job.Status != "queued" {
			return nil
		}
		cause := &job.AcceptedSeq
		if release != nil {
			cause = release
		}
		event := runEvent(run, id, "worker", "job_dequeued", "processing", cause)
		event.Principal = job.Scope.Principal
		dequeued, err := record(ctx, tx, event)
		if err != nil {
			return err
		}
		decision := grantDecision{outcome: "carried"}
		if mode == Execution {
			decision, fill, err = w.authorize(ctx, tx, run, job.Scope)
			if err != nil {
				return err
			}
		}
		event.Name, event.Outcome, event.Cause = "execution_authorization", decision.outcome, &dequeued
		event.SimulatedAt = decision.simulatedAt
		event.Cache = w.cacheEvidence(job.Scope, decision)
		authorized, err := record(ctx, tx, event)
		if err != nil {
			return err
		}
		job.Status = "denied"
		event.SimulatedAt = nil
		event.Cache = nil
		if decision.outcome == "valid" || decision.outcome == "carried" {
			if w.beforeEffect != nil {
				release, err := w.beforeEffect(ctx, effectCheckpoint{pid: tx.Conn().PgConn().PID(), decision: decision})
				if err != nil {
					return err
				}
				if release != nil {
					authorized, err = recordEffectResume(ctx, tx, run, job, release)
					if err != nil {
						return err
					}
				}
			}
			if err := applyEffect(ctx, tx, run, job); err != nil {
				return err
			}
			job.Status = "applied"
		}
		event.Name, event.Outcome, event.Cause = "job_finished", job.Status, &authorized
		finished, err := record(ctx, tx, event)
		if err != nil {
			return err
		}
		job.FinishedSeq = &finished
		_, err = tx.Exec(ctx, `UPDATE duskline.jobs SET status = $3, finished_seq = $4
			WHERE run_id = $1 AND id = $2`, run, id, job.Status, finished)
		return err
	})
	if err == nil && fill != nil {
		w.cache.store(cacheKey{run: run, scope: job.Scope}, *fill)
	}
	return job, err
}

func recordEffectResume(ctx context.Context, tx pgx.Tx, run string, job Job, release *int64) (int64, error) {
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT now_at FROM duskline.expiry_clocks WHERE run_id = $1`, run).Scan(&now); err != nil {
		return 0, fmt.Errorf("read clock after worker resume: %w", err)
	}
	event := runEvent(run, job.ID, "worker", "worker_resumed", "continuing_checked_transaction", release)
	event.Principal, event.SimulatedAt = job.Scope.Principal, &now
	return record(ctx, tx, event)
}

func applyEffect(ctx context.Context, tx pgx.Tx, run string, job Job) error {
	// The UPDATE locks the resource, and the ledger's primary key gives each job one effect.
	_, err := tx.Exec(ctx, `WITH changed AS (
		UPDATE duskline.resources SET counter = counter + 1
		WHERE run_id = $1 AND tenant = $3 AND resource = $4 RETURNING counter
	)
	INSERT INTO duskline.effects (run_id, job_id, tenant, resource, before_value, after_value)
	SELECT $1, $2, $3, $4, counter - 1, counter FROM changed`, run, job.ID, job.Scope.Tenant, job.Scope.Resource)
	if err != nil {
		return fmt.Errorf("apply effect: %w", err)
	}
	return nil
}
