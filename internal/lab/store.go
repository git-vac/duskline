package lab

import (
	"context"
	_ "embed"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/trace"
)

//go:embed schema.sql
var schema string

type Mode string

const (
	Enqueue   Mode = "enqueue"
	Execution Mode = "execution"

	OrdinaryJob = "ordinary"
	DelayedJob  = "delayed"
	FreshJob    = "fresh"
)

const (
	principal     = "engineer"
	tenant        = "target"
	controlTenant = "unrelated"
	resource      = "counter"
)

type Scope struct {
	Principal string `json:"principal"`
	Tenant    string `json:"tenant"`
	Resource  string `json:"resource"`
}

func TargetScope() Scope {
	return Scope{Principal: principal, Tenant: tenant, Resource: resource}
}

type DB interface {
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

func Init(ctx context.Context, db DB) error {
	return transact(ctx, db, pgx.TxOptions{}, func(tx pgx.Tx) error {
		// Serialize schema creation when two local CLI processes initialize together.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1389658292)`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, schema)
		return err
	})
}

func transact(ctx context.Context, db DB, opts pgx.TxOptions, work func(pgx.Tx) error) error {
	tx, err := db.BeginTx(ctx, opts)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() {
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = tx.Rollback(rollbackCtx)
	}()
	if err := work(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

type Event struct {
	Seq         int64          `json:"seq"`
	RunID       string         `json:"run_id"`
	JobID       string         `json:"job_id"`
	Principal   string         `json:"principal"`
	Component   string         `json:"component"`
	Name        string         `json:"event"`
	Outcome     string         `json:"outcome"`
	RecordedAt  time.Time      `json:"recorded_at"`
	SimulatedAt *time.Time     `json:"simulated_at,omitempty"`
	Cache       *CacheEvidence `json:"cache_evidence,omitempty"`
	Cause       *int64         `json:"caused_by,omitempty"`
	TraceID     string         `json:"trace_id,omitempty"`
}

func record(ctx context.Context, tx pgx.Tx, event Event) (int64, error) {
	if span := trace.SpanContextFromContext(ctx); span.IsValid() {
		event.TraceID = span.TraceID().String()
	}
	var seq int64
	err := tx.QueryRow(ctx, `
		INSERT INTO duskline.events (run_id, job_id, principal, component, event, outcome, caused_by, trace_id, simulated_at, cache_evidence)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING seq`,
		event.RunID, event.JobID, event.Principal, event.Component, event.Name, event.Outcome, event.Cause, event.TraceID, event.SimulatedAt, event.Cache,
	).Scan(&seq)
	if err != nil {
		return 0, fmt.Errorf("record %s: %w", event.Name, err)
	}
	return seq, nil
}

func runEvent(run, job, component, name, outcome string, cause *int64) Event {
	return Event{
		RunID: run, JobID: job, Principal: principal, Component: component,
		Name: name, Outcome: outcome, Cause: cause,
	}
}
