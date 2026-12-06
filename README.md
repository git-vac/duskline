<img src="assets/duskline-dark.svg#gh-dark-mode-only" alt="Duskline" width="290">
<img src="assets/duskline-light.svg#gh-light-mode-only" alt="Duskline" width="290">

A local Go and PostgreSQL testbed for identity and platform engineers. It shows what happens to authorized work already in a queue when a temporary grant is revoked.

## First measurement

In both modes, the API admitted the delayed job while the grant was valid. The worker waited until the revocation had committed and an independent database reader confirmed it. The policy under review was **no pending work may take effect after revocation**.

| Enforcement | Expected delayed effect | Observed delayed effect | Contract | Policy |
| --- | --- | --- | --- | --- |
| Authorize at enqueue | Applied | Applied. The target counter went from `1` to `2`. | Matched | Violated |
| Revalidate at execution | No effect | Denied. The target counter stayed at `1`. | Matched | Satisfied |

An ordinary authorized job succeeded in both modes. A fresh request was denied after revocation, and the unrelated tenant's counter stayed at `0` in both runs. The measured timeline links the revocation record to the worker release and then to the terminal job decision. The independent snapshot shows the counters and effect ledger. [Example timeline](docs/example/comparison.md) · [Structured result](docs/example/comparison.json)

Each mode ran one deliberately ordered delayed job. The result establishes what happened to those jobs. A last-success time or revocation-window estimate would require repeated probes at a declared interval.

## Quickstart

Run these commands from the repository root with Docker and Docker Compose v2.

```sh
docker compose up -d --wait db
docker compose build duskline test
docker compose run --rm duskline init
docker compose run --rm duskline experiment --out /results/first
docker compose run --rm duskline experiment --out /results/second
docker compose run --rm test
```

The CLI prints a side-by-side comparison and writes `comparison.md` and `comparison.json` to `results/first` and `results/second`. Each invocation creates two fresh run IDs and leaves earlier evidence available. A policy violation with a matching contract is a valid result. An inconclusive run or contract mismatch produces a nonzero exit status and an exported report.

Copy either `run_id` from the JSON report and read the committed records again through the observer.

```sh
docker compose run --rm duskline inspect --run RUN_ID
```

Look for `grant_revoked`, `worker_released`, `job_dequeued`, and `job_finished` under `observer_snapshot.events`. The `caused_by` identifiers link those events across transactions. Read `observer_snapshot.effects` for the committed job-level increment and `counters_by_tenant` for the final state. Event time is the database recording time inside the transaction. The release marker establishes that revocation was already visible.

Optional local OpenTelemetry spans use the same trace ID as the API and worker evidence in the JSON report. Enable them with `-e DUSKLINE_TRACE=1` after `docker compose run --rm`. The spans go to stderr.

To remove the local database and its volume, run `docker compose down --volumes`. The exported files under `results/` remain on disk.

## Scheduled expiry

With the same Compose database running, opt in to a comparison driven by a deterministic authorization clock.

```sh
docker compose run --rm duskline experiment --scenario expiry --out /results/expiry-first
docker compose run --rm duskline experiment --scenario expiry --out /results/expiry-second
```

| Enforcement | Delayed work | Observed policy judgment |
| --- | --- | --- |
| Authorize at enqueue | Applied when handled after the deadline | Violated |
| Revalidate at execution | Denied when first checked after the deadline | Satisfied |
| Revalidate at execution | Applied when checked before the deadline and resumed afterward | Violated |

The policy under review is that pending work may take effect only before scheduled expiry. A fresh request succeeds just before the deadline, and a fresh request exactly at the deadline is denied. These runs show that validity at the execution check allows a later commit. Each simulated run has its own clock and uses the same service, worker, and observer as explicit revocation. [Measured expiry timeline](docs/expiry-example/comparison.md) · [Structured result](docs/expiry-example/comparison.json) · [How to read and reproduce the expiry evidence](docs/scheduled-expiry.md)

Use the same `inspect --run RUN_ID` command for an expiry run. If you have an existing v0.1.0 database, rerun `docker compose run --rm duskline init` to add expiry data support and retain earlier runs.

## Cached authorization

Run the opt-in comparison against the same initialized Compose database. On an existing database, `init` adds the cache experiment’s clock and evidence fields while retaining previous runs.

```sh
docker compose run --rm duskline experiment --scenario cache --out /results/cache-first
docker compose run --rm duskline experiment --scenario cache --out /results/cache-second
```

The paired runs use identical pre-admitted jobs. Uncached execution revalidation denied the first probe after confirmed revocation. A warm worker with a fixed **8-second** cache still committed a job at **+4 seconds** and first denied one at **+6 seconds** after revocation, on the exact TTL boundary. The observed transition lies in **(4 s, 6 s]** in simulated time. Fresh access, a cold worker, and the unrelated tenant’s scope remained denied. A separate control showed that an earlier grant expiry caps the cache lifetime. [Measured cache comparison](docs/cache-example/comparison.md) · [JSON evidence](docs/cache-example/comparison.json) · [Method and verification](docs/cached-authorization.md)

## Local Keycloak logout

The opt-in OIDC experiment uses a pinned Keycloak container and a fresh realm per run. Both paths accepted the same signed access token before admin user logout. Offline validation continued to accept it through the sampled window, while Keycloak introspection reported it inactive at every post-logout probe. The independent database observer saw four additional effects only on the offline path. The original online session disappeared and the original refresh token’s grant returned `invalid_grant`.

[Measured timeline](docs/oidc-example/comparison.md) · [JSON evidence](docs/oidc-example/comparison.json) · [Compose quickstart and method](docs/keycloak-logout.md)

## Back-channel logout and offline validation

With a genuine Keycloak logout notification, an offline resource can deny the logged-out session once it sees the invalidation. In the delayed handoff variant, the target could still commit after both callback receipt and the administrator’s reply. Once invalidation reached the resource server, the target’s session-aware requests were denied and the unrelated session continued to commit. The ordinary offline and introspection paths provide independent baselines.

[Architecture decision and quickstart](docs/backchannel-logout.md) · [Measured timeline](docs/backchannel-example/comparison.md) · [JSON evidence](docs/backchannel-example/comparison.json)

## Session recovery after resource restart

After a genuine Keycloak logout, the relying party commits the target’s invalidation to PostgreSQL before acknowledging the callback. A newly launched resource process withholds effects while recovery is unavailable. Once it loads both stored sessions, it denies the target and allows the unrelated control to commit. [Reproduce the restart](docs/restart-recovery.md) · [Measured timeline](docs/restart-example/comparison.md) · [JSON evidence](docs/restart-example/comparison.json)

## Logout propagation to two replicas

Two running resource processes began with the same sessions in separate local views. After one confirmed logout, the replica that applied the invalidation denied the target, while the replica whose delivery was held still committed an effect. Once both applied it, both denied the target and the unrelated control continued to commit. Reversing the held replica in a fresh realm reversed the result during the hold. [Reproduce the comparison](docs/replica-logout.md) · [Measured timeline](docs/replica-example/comparison.md) · [JSON evidence](docs/replica-example/comparison.json)

## Architecture

```mermaid
flowchart LR
    Coordinator -->|submit and revoke| API[Service API]
    Coordinator -->|release barrier| Worker
    Coordinator -->|verify committed state| Observer
    API -->|grant and admission transactions| DB[(PostgreSQL)]
    Worker -->|queue and effect transaction| DB
    Observer -->|independent read-only snapshot| DB
    Observer --> Report[Markdown and JSON]
```

The CLI runs the components in one process. Its `submit`, `revoke`, and `worker` commands call the same service and worker code used in the comparison. PostgreSQL holds grants, queued jobs, resource counters, and evidence. An uncached execution-mode worker holds the grant lock from the authorization check through commit. The revoker updates the same row. The opt-in cache variant can carry a prior decision on a cache hit. [Transaction ordering and follow-up experiments](docs/transaction-ordering.md)

## Native verification

The published example was generated on Windows using the normal CLI, Go 1.26.11, and local PostgreSQL 17.12. The database was listening on `127.0.0.1:55439`. Both comparisons and all four independent inspections completed against the same initialized database.

```powershell
$env:DUSKLINE_DATABASE_URL = 'postgres://duskline@127.0.0.1:55439/postgres?sslmode=disable'
$env:DUSKLINE_TEST_DATABASE_URL = $env:DUSKLINE_DATABASE_URL
go test -count=1 -v ./...
go build -trimpath -o duskline.exe ./cmd/duskline
.\duskline.exe init
$env:DUSKLINE_TRACE = '1'
.\duskline.exe experiment --out docs/example
Remove-Item Env:DUSKLINE_TRACE
.\duskline.exe experiment --out results/second
foreach ($file in @('docs/example/comparison.json', 'results/second/comparison.json')) {
    $report = Get-Content -Raw -LiteralPath $file | ConvertFrom-Json
    foreach ($result in $report.results) {
        .\duskline.exe inspect --run $result.run_id
    }
}
go vet ./...
```
