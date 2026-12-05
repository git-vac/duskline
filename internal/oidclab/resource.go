package oidclab

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const schema = `
CREATE SCHEMA IF NOT EXISTS duskline;
CREATE TABLE IF NOT EXISTS duskline.oidc_resources (
    run_id text NOT NULL,
    method text NOT NULL CONSTRAINT oidc_validation_method CHECK (method IN ('offline', 'introspection', 'session_offline')),
    counter integer NOT NULL DEFAULT 0 CHECK (counter >= 0),
    PRIMARY KEY (run_id, method)
);
CREATE TABLE IF NOT EXISTS duskline.oidc_effects (
    run_id text NOT NULL,
    method text NOT NULL,
    probe integer NOT NULL CHECK (probe >= 0),
    PRIMARY KEY (run_id, method, probe),
    FOREIGN KEY (run_id, method) REFERENCES duskline.oidc_resources(run_id, method)
);
DO $migration$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'duskline.oidc_resources'::regclass AND conname = 'oidc_validation_method') THEN
        ALTER TABLE duskline.oidc_resources DROP CONSTRAINT IF EXISTS oidc_resources_method_check;
        ALTER TABLE duskline.oidc_resources ADD CONSTRAINT oidc_validation_method CHECK (method IN ('offline', 'introspection', 'session_offline'));
    END IF;
END $migration$;`

type ResourceState struct {
	At      time.Time `json:"database_observed_at_utc"`
	Counter int       `json:"counter"`
	Effects []int     `json:"effect_probe_ids"`
}

func prepareResource(ctx context.Context, writer *pgxpool.Pool, run string) error {
	return setupResource(ctx, writer, run, []string{offline, introspection})
}

func setupResource(ctx context.Context, writer *pgxpool.Pool, run string, methods []string) error {
	return pgx.BeginFunc(ctx, writer, func(tx pgx.Tx) error {
		// Share the advisory lock used by the default schema initializer.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1389658292)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, schema); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO duskline.oidc_resources (run_id, method) SELECT $1, unnest($2::text[])`, run, methods)
		return err
	})
}

func apply(ctx context.Context, writer *pgxpool.Pool, run, method string, probe int) error {
	result, err := writer.Exec(ctx, `WITH applied AS (
		INSERT INTO duskline.oidc_effects (run_id, method, probe) VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING RETURNING method
	)
	UPDATE duskline.oidc_resources r SET counter = r.counter + 1
	FROM applied a WHERE r.run_id = $1 AND r.method = a.method`, run, method, probe)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return errors.New("synthetic effect was already applied or the resource was missing")
	}
	return nil
}

// Inspect uses one PostgreSQL snapshot for the counters and effect ledger. The
// experiment passes a separate reader pool that never performs writes.
func Inspect(ctx context.Context, reader *pgxpool.Pool, run string) (map[string]ResourceState, error) {
	rows, err := reader.Query(ctx, `SELECT r.method, r.counter, statement_timestamp(), ARRAY(
		SELECT e.probe FROM duskline.oidc_effects e WHERE e.run_id = r.run_id AND e.method = r.method ORDER BY e.probe
	) FROM duskline.oidc_resources r WHERE r.run_id = $1`, run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := make(map[string]ResourceState, 2)
	for rows.Next() {
		var method string
		var state ResourceState
		if err := rows.Scan(&method, &state.Counter, &state.At, &state.Effects); err != nil {
			return nil, err
		}
		state.At = state.At.UTC()
		states[method] = state
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(states) < 2 {
		return nil, errors.New("resource observer expected the baseline validation paths")
	}
	return states, nil
}
