package lab

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

type Observer struct{ DB DB }

type Effect struct {
	JobID    string `json:"job_id"`
	Tenant   string `json:"tenant"`
	Resource string `json:"resource"`
	Before   int    `json:"before"`
	After    int    `json:"after"`
}

type Snapshot struct {
	RunID      string            `json:"run_id"`
	Mode       Mode              `json:"mode"`
	ObservedAt time.Time         `json:"observed_at"`
	ExpiresAt  time.Time         `json:"grant_expires_at"`
	RevokedAt  *time.Time        `json:"revocation_recorded_at,omitempty"`
	Expiry     *ExpiryClock      `json:"expiry_clock,omitempty"`
	Cache      *CacheClock       `json:"cache_clock,omitempty"`
	Counters   map[string]int    `json:"counters_by_tenant"`
	Jobs       map[string]Job    `json:"jobs"`
	Effects    map[string]Effect `json:"effects"`
	Events     []Event           `json:"events"`
}

func (o Observer) Read(ctx context.Context, run string) (Snapshot, error) {
	s := Snapshot{RunID: run, Counters: make(map[string]int), Jobs: make(map[string]Job), Effects: make(map[string]Effect)}
	err := transact(ctx, o.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var schedule *ExpirySchedule
		var variant *CacheVariant
		var expiryTime, cacheTime *time.Time
		err := tx.QueryRow(ctx, `SELECT r.mode, g.expires_at, g.revoked_at, clock_timestamp(), c.schedule, c.now_at, a.variant, a.now_at
			FROM duskline.runs r JOIN duskline.grants g ON g.run_id = r.id
			LEFT JOIN duskline.expiry_clocks c ON c.run_id = r.id
			LEFT JOIN duskline.cache_clocks a ON a.run_id = r.id WHERE r.id = $1`, run).
			Scan(&s.Mode, &s.ExpiresAt, &s.RevokedAt, &s.ObservedAt, &schedule, &expiryTime, &variant, &cacheTime)
		if err != nil {
			return err
		}
		if schedule != nil && expiryTime != nil {
			s.Expiry = &ExpiryClock{Schedule: *schedule, Now: *expiryTime}
		}
		if variant != nil && cacheTime != nil {
			s.Cache = &CacheClock{Variant: *variant, Now: *cacheTime}
		}
		if err := readRows(ctx, tx, `SELECT tenant, counter FROM duskline.resources
			WHERE run_id = $1 AND resource = 'counter'`, run, func(rows pgx.Rows) error {
			var key string
			var counter int
			if err := rows.Scan(&key, &counter); err != nil {
				return err
			}
			s.Counters[key] = counter
			return nil
		}); err != nil {
			return err
		}
		if err := readRows(ctx, tx, `SELECT id, principal, tenant, resource, status, accepted_seq, finished_seq
			FROM duskline.jobs WHERE run_id = $1`, run, func(rows pgx.Rows) error {
			var job Job
			if err := rows.Scan(&job.ID, &job.Scope.Principal, &job.Scope.Tenant, &job.Scope.Resource,
				&job.Status, &job.AcceptedSeq, &job.FinishedSeq); err != nil {
				return err
			}
			s.Jobs[job.ID] = job
			return nil
		}); err != nil {
			return err
		}
		if err := readRows(ctx, tx, `SELECT job_id, tenant, resource, before_value, after_value
			FROM duskline.effects WHERE run_id = $1`, run, func(rows pgx.Rows) error {
			var effect Effect
			if err := rows.Scan(&effect.JobID, &effect.Tenant, &effect.Resource, &effect.Before, &effect.After); err != nil {
				return err
			}
			s.Effects[effect.JobID] = effect
			return nil
		}); err != nil {
			return err
		}
		return readRows(ctx, tx, `SELECT seq, job_id, principal, component, event, outcome, recorded_at, caused_by, trace_id, simulated_at, cache_evidence
			FROM duskline.events WHERE run_id = $1 ORDER BY seq`, run, func(rows pgx.Rows) error {
			event := Event{RunID: run}
			if err := rows.Scan(&event.Seq, &event.JobID, &event.Principal, &event.Component, &event.Name,
				&event.Outcome, &event.RecordedAt, &event.Cause, &event.TraceID, &event.SimulatedAt, &event.Cache); err != nil {
				return err
			}
			s.Events = append(s.Events, event)
			return nil
		})
	})
	if err != nil {
		return Snapshot{}, fmt.Errorf("read observer snapshot for run %q: %w", run, err)
	}
	return s, nil
}

func readRows(ctx context.Context, tx pgx.Tx, query, run string, read func(pgx.Rows) error) error {
	rows, err := tx.Query(ctx, query, run)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := read(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
