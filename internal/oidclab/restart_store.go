package oidclab

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const restartSchema = `CREATE TABLE IF NOT EXISTS duskline.oidc_restart_sessions (
    cohort text NOT NULL,
    issuer text NOT NULL,
    subject_id text NOT NULL,
    session_id text NOT NULL,
    run_id text NOT NULL UNIQUE,
    invalidated_at timestamptz,
    PRIMARY KEY (cohort, issuer, subject_id, session_id)
)`

type durableLogout struct {
	VerifiedAt time.Time `json:"callback_verified_at_utc"`
	RecordedAt time.Time `json:"database_recorded_at_utc"`
	CommitAck  time.Time `json:"commit_acknowledged_at_utc"`
}

type storedSession struct {
	run         string
	invalidated time.Time
}

type restartStore struct {
	db     *pgxpool.Pool
	cohort string
}

func (s restartStore) seed(ctx context.Context, subjects []enrolledSubject) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var fsync bool
		if err := tx.QueryRow(ctx, `SELECT current_setting('fsync') = 'on'`).Scan(&fsync); err != nil || !fsync {
			return errors.New("restart experiment requires PostgreSQL fsync")
		}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1389658292)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, restartSchema); err != nil {
			return err
		}
		for _, subject := range subjects {
			key := subject.key
			if _, err := tx.Exec(ctx, `INSERT INTO duskline.oidc_restart_sessions
				(cohort, issuer, subject_id, session_id, run_id) VALUES ($1, $2, $3, $4, $5)`, s.cohort, key.issuer, key.subject, key.id, subject.run); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s restartStore) invalidate(ctx context.Context, key sessionKey) (durableLogout, error) {
	var recorded time.Time
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL synchronous_commit = 'local'`); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `UPDATE duskline.oidc_restart_sessions
			SET invalidated_at = COALESCE(invalidated_at, clock_timestamp())
			WHERE cohort = $1 AND issuer = $2 AND subject_id = $3 AND session_id = $4
			RETURNING invalidated_at`, s.cohort, key.issuer, key.subject, key.id).Scan(&recorded)
	})
	if err != nil {
		return durableLogout{}, err
	}
	return durableLogout{RecordedAt: recorded.UTC(), CommitAck: time.Now().UTC()}, nil
}

// load reads one cohort snapshot. Both enrolled rows must exist before the
// resource can publish readiness. Missing data cannot turn into an active session.
func (s restartStore) load(ctx context.Context, issuer string) (map[sessionKey]storedSession, error) {
	rows, err := s.db.Query(ctx, `SELECT issuer, subject_id, session_id, run_id, invalidated_at
		FROM duskline.oidc_restart_sessions WHERE cohort = $1`, s.cohort)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := make(map[sessionKey]storedSession, 2)
	runs := make(map[string]bool, 2)
	for rows.Next() {
		var key sessionKey
		var row storedSession
		var at *time.Time
		if err := rows.Scan(&key.issuer, &key.subject, &key.id, &row.run, &at); err != nil {
			return nil, err
		}
		if key.issuer != issuer || key.subject == "" || key.id == "" {
			return nil, errors.New("stored session was outside the expected issuer")
		}
		if at != nil {
			row.invalidated = at.UTC()
		}
		entries[key], runs[row.run] = row, true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(entries) != 2 || !runs[s.cohort+"-target"] || !runs[s.cohort+"-control"] {
		return nil, errors.New("complete target and control session state was unavailable")
	}
	return entries, nil
}
