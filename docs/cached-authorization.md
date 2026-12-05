# Cached authorization

The paired runs use the same execution-time enforcement, grant, job IDs, and simulated schedule. One worker reads the grant on every execution and the other keeps a worker-local cache of positive decisions. Each job is a distinct, pre-admitted increment. The benchmark models a fixed TTL, a separate cache per worker, and an explicit revocation that does not invalidate warm cache entries.

| Variant | Last observed committed success | First observed denial | Inference |
| --- | --- | --- | --- |
| Uncached | None observed | +0 s | Denied by the first post-revocation probe |
| Warm cache | +4 s | +6 s | Observed transition in (4 s, 6 s] |

Offsets in this table are relative to the simulated instant of revocation, which the observer independently saw before any post-revocation job ran. The +0 s probe follows that database acknowledgement without advancing the simulated clock. [Generated comparison](cache-example/comparison.md) · [JSON evidence](cache-example/comparison.json)

## Cache and controls

- The worker keys its entries by run, principal, tenant, and resource. It installs an entry after the worker transaction commits. The lifetime starts at the successful locked grant check. The effective deadline is the earlier of grant expiry and check time plus the 8-second TTL. Hits preserve that original deadline and entries become unusable at equality. A miss calls the same locked grant check as the uncached worker. Denials are never cached.
- The worker warms at model time zero. The coordinator advances to +2 s, commits explicit revocation, and independently reads the revoked grant and still-queued jobs. The scheduled worker processes distinct jobs at offsets of 0, 2, 4, 6, and 8 seconds after revocation. Ages of 2, 4, and 6 seconds from warm-up produce cache hits. At age 8 the worker misses and sees the revoked grant.
- At the first tick, a fresh API submission is denied. A separate worker processes another pre-admitted job using an empty cache and is denied. The scheduled worker also runs its actual authorizer for the unrelated tenant with the same principal and resource identifier. That scope is denied, and the independent snapshot confirms its counter remains zero.
- The grant-ceiling control uses an earlier grant deadline of +4 s from warm-up and leaves the grant unrevoked. It commits at +2 s, denies at +4 s and +6 s, and shows the entry’s effective deadline was +4 s even though the configured TTL was 8 seconds.

## Evidence and bounds

Each decision records its source (`database`, `cache_hit`, or `cache_miss`) and the applicable cached deadline. After each worker transaction, the separate read-only observer verifies the terminal job and reconciles the job’s ledger entry with the protected state. PostgreSQL sequences and causal predecessor links connect the clock advances, worker decision, transaction, and observer evidence. `simulated_at` is the authorization clock. `recorded_at` and `observed_at` use the real database clock, and the Markdown table shows both time domains explicitly. A cache decision and a committed effect are separate observations.

The report uses verified effects for its last success and verified terminal denials for its first denial. Complete sampled observations can support a bracket or a one-sided bound. If a probe is missing or a committed success follows a denial, the report retains the individually verified observations and withholds a single transition bound. The measurements describe this controlled workload and cadence. Estimating a real service or provider’s revocation window requires experiments with that system and real elapsed time.

## Verification commands

The [Compose workflow](../.github/workflows/verify.yml) runs the default and expiry comparisons before testing cache runs and independently inspecting all six cache snapshots. The example was generated through the native Windows CLI with Go 1.26.11 and local PostgreSQL 17.12 listening on `127.0.0.1:55439`.

```powershell
$env:DUSKLINE_DATABASE_URL = 'postgres://duskline@127.0.0.1:55439/postgres?sslmode=disable'
$env:DUSKLINE_TEST_DATABASE_URL = $env:DUSKLINE_DATABASE_URL
go build -trimpath -o duskline.exe ./cmd/duskline
.\duskline.exe init
.\duskline.exe experiment --out results/first
.\duskline.exe experiment --out results/second
.\duskline.exe experiment --scenario expiry --out results/expiry-first
.\duskline.exe experiment --scenario expiry --out results/expiry-second
.\duskline.exe experiment --scenario cache --out docs/cache-example
.\duskline.exe experiment --scenario cache --out results/cache-second
foreach ($dir in @('results/first', 'results/second', 'results/expiry-first', 'results/expiry-second', 'docs/cache-example', 'results/cache-second')) {
    $report = Get-Content -Raw -LiteralPath "$dir/comparison.json" | ConvertFrom-Json
    foreach ($result in $report.results) {
        .\duskline.exe inspect --run $result.run_id
    }
}
go test -count=1 -v ./...
go vet ./...
```
