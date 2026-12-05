CREATE SCHEMA IF NOT EXISTS duskline;

CREATE TABLE IF NOT EXISTS duskline.runs (
    id text PRIMARY KEY,
    mode text NOT NULL CHECK (mode IN ('enqueue', 'execution'))
);

CREATE TABLE IF NOT EXISTS duskline.resources (
    run_id text NOT NULL REFERENCES duskline.runs(id),
    tenant text NOT NULL,
    resource text NOT NULL,
    counter integer NOT NULL DEFAULT 0 CHECK (counter >= 0),
    PRIMARY KEY (run_id, tenant, resource)
);

CREATE TABLE IF NOT EXISTS duskline.events (
    seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id text NOT NULL REFERENCES duskline.runs(id),
    job_id text NOT NULL,
    principal text NOT NULL,
    component text NOT NULL,
    event text NOT NULL,
    outcome text NOT NULL,
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    caused_by bigint,
    trace_id text NOT NULL,
    UNIQUE (run_id, seq),
    FOREIGN KEY (run_id, caused_by) REFERENCES duskline.events(run_id, seq),
    CHECK (caused_by < seq)
);

CREATE TABLE IF NOT EXISTS duskline.grants (
    run_id text PRIMARY KEY REFERENCES duskline.runs(id),
    principal text NOT NULL,
    tenant text NOT NULL,
    resource text NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    FOREIGN KEY (run_id, tenant, resource) REFERENCES duskline.resources(run_id, tenant, resource)
);

CREATE TABLE IF NOT EXISTS duskline.jobs (
    run_id text NOT NULL,
    id text NOT NULL,
    principal text NOT NULL,
    tenant text NOT NULL,
    resource text NOT NULL,
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'applied', 'denied')),
    accepted_seq bigint NOT NULL,
    finished_seq bigint,
    PRIMARY KEY (run_id, id),
    FOREIGN KEY (run_id, tenant, resource) REFERENCES duskline.resources(run_id, tenant, resource),
    FOREIGN KEY (run_id, accepted_seq) REFERENCES duskline.events(run_id, seq),
    FOREIGN KEY (run_id, finished_seq) REFERENCES duskline.events(run_id, seq),
    CHECK ((status = 'queued') = (finished_seq IS NULL))
);

CREATE TABLE IF NOT EXISTS duskline.effects (
    run_id text NOT NULL,
    job_id text NOT NULL,
    tenant text NOT NULL,
    resource text NOT NULL,
    before_value integer NOT NULL,
    after_value integer NOT NULL CHECK (after_value = before_value + 1),
    PRIMARY KEY (run_id, job_id),
    FOREIGN KEY (run_id, job_id) REFERENCES duskline.jobs(run_id, id),
    FOREIGN KEY (run_id, tenant, resource) REFERENCES duskline.resources(run_id, tenant, resource)
);

-- v0.1.0 databases keep their real-clock runs and evidence.
ALTER TABLE duskline.events ADD COLUMN IF NOT EXISTS simulated_at timestamptz;

CREATE TABLE IF NOT EXISTS duskline.expiry_clocks (
    run_id text PRIMARY KEY REFERENCES duskline.runs(id),
    schedule text NOT NULL CHECK (schedule IN ('check_after_deadline', 'check_before_deadline')),
    now_at timestamptz NOT NULL
);

ALTER TABLE duskline.events ADD COLUMN IF NOT EXISTS cache_evidence jsonb;

CREATE TABLE IF NOT EXISTS duskline.cache_clocks (
    run_id text PRIMARY KEY REFERENCES duskline.runs(id),
    variant text NOT NULL CHECK (variant IN ('uncached', 'cached', 'grant_ceiling')),
    now_at timestamptz NOT NULL
);

CREATE OR REPLACE VIEW duskline.authorization_clocks AS
SELECT run_id, now_at FROM duskline.expiry_clocks
UNION ALL
SELECT run_id, now_at FROM duskline.cache_clocks;
