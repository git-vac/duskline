package lab

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const instrument = "github.com/git-vac/duskline"

type Service struct{ DB DB }

type Admission struct {
	Accepted bool  `json:"accepted"`
	Event    int64 `json:"event_seq"`
}

func (s Service) Setup(ctx context.Context, mode Mode) (string, int64, error) {
	if mode != Enqueue && mode != Execution {
		return "", 0, fmt.Errorf("unknown enforcement mode %q", mode)
	}
	run := rand.Text()
	var seq int64
	err := transact(ctx, s.DB, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO duskline.runs VALUES ($1, $2)`, run, mode); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO duskline.resources (run_id, tenant, resource)
			VALUES ($1, $2, $4), ($1, $3, $4)`, run, tenant, controlTenant, resource); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO duskline.grants (run_id, principal, tenant, resource, expires_at)
			VALUES ($1, $2, $3, $4, clock_timestamp() + interval '1 hour')`, run, principal, tenant, resource); err != nil {
			return err
		}
		var err error
		seq, err = record(ctx, tx, runEvent(run, OrdinaryJob, "api", "grant_created", "active", nil))
		return err
	})
	return run, seq, err
}

func (s Service) Submit(ctx context.Context, run, job string, scope Scope, cause *int64) (Admission, error) {
	ctx, span := operationSpan(ctx, "api.submit", run, job)
	defer span.End()
	var admission Admission
	if job == "" || len(job) > 100 {
		return admission, errors.New("job ID must have 1–100 bytes")
	}
	err := transact(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		decision, err := lockAndCheckGrant(ctx, tx, run, scope)
		if err != nil {
			return err
		}
		var existing Scope
		err = tx.QueryRow(ctx, `SELECT principal, tenant, resource, accepted_seq FROM duskline.jobs
			WHERE run_id = $1 AND id = $2`, run, job).
			Scan(&existing.Principal, &existing.Tenant, &existing.Resource, &admission.Event)
		if err == nil {
			if existing != scope {
				return errors.New("job ID already belongs to a different scope")
			}
			admission.Accepted = true
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		event := runEvent(run, job, "api", "job_enqueue_denied", decision, cause)
		event.Principal = scope.Principal
		if decision == "valid" {
			event.Name = "job_enqueued"
			event.Outcome = "accepted"
		}
		admission.Event, err = record(ctx, tx, event)
		if err != nil || decision != "valid" {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO duskline.jobs (run_id, id, principal, tenant, resource, accepted_seq)
			VALUES ($1, $2, $3, $4, $5, $6)`, run, job, scope.Principal, scope.Tenant, scope.Resource, admission.Event)
		admission.Accepted = err == nil
		return err
	})
	return admission, err
}

func (s Service) Revoke(ctx context.Context, run, job string, cause *int64) (int64, error) {
	ctx, span := operationSpan(ctx, "api.revoke", run, job)
	defer span.End()
	var seq int64
	err := transact(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		result, err := tx.Exec(ctx, `UPDATE duskline.grants SET revoked_at = clock_timestamp()
			WHERE run_id = $1 AND revoked_at IS NULL`, run)
		if err != nil {
			return err
		}
		if result.RowsAffected() != 1 {
			return errors.New("grant does not exist or is already revoked")
		}
		seq, err = record(ctx, tx, runEvent(run, job, "api", "grant_revoked", "recorded", cause))
		return err
	})
	return seq, err
}

func lockAndCheckGrant(ctx context.Context, tx pgx.Tx, run string, scope Scope) (string, error) {
	var granted Scope
	var expires time.Time
	var revoked *time.Time
	err := tx.QueryRow(ctx, `SELECT principal, tenant, resource, expires_at, revoked_at
		FROM duskline.grants WHERE run_id = $1 FOR UPDATE`, run).
		Scan(&granted.Principal, &granted.Tenant, &granted.Resource, &expires, &revoked)
	if err != nil {
		return "", fmt.Errorf("lock grant: %w", err)
	}
	if scope != granted {
		return "out_of_scope", nil
	}
	if revoked != nil {
		return "revoked", nil
	}
	var active bool
	// Sample the database clock after acquiring the lock.
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp() < $1::timestamptz`, expires).Scan(&active); err != nil {
		return "", fmt.Errorf("check grant expiry: %w", err)
	}
	if active {
		return "valid", nil
	}
	return "expired", nil
}

func operationSpan(ctx context.Context, name, run, job string) (context.Context, trace.Span) {
	return otel.Tracer(instrument).Start(ctx, name, trace.WithAttributes(
		attribute.String("duskline.run_id", run), attribute.String("duskline.job_id", job)))
}
