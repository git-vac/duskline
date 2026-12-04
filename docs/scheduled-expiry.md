# Scheduled expiry

A temporary grant is valid when the authorization clock is **strictly before** `expires_at`. The deadline is exclusive. A fresh request at exactly the deadline is denied. A worker authorized at enqueue carries the admission decision. An execution-mode worker samples time once after acquiring the grant lock and holds the lock through its transaction. Scheduled time can advance while that lock is held, so a valid check can precede a commit after expiry.

| Schedule | Enforcement | Observed delayed effect |
| --- | --- | --- |
| Worker starts after the deadline | Authorize at enqueue | Applied using the admission decision |
| Worker starts after the deadline | Revalidate at execution | Denied at the check |
| Worker checks first and pauses | Revalidate at execution | Applied after expiry using the successful check |

All three runs matched their contracts. The first and third violated the stricter policy that pending work may take effect only before expiry. [Generated timeline](expiry-example/comparison.md) · [JSON evidence](expiry-example/comparison.json)

## Clock and ordering

Each run gets a PostgreSQL clock row and a synthetic deadline of `2040-01-01T00:00:00Z`. Its authorization clock starts one microsecond before the deadline. The ordinary and delayed admissions share that clock. The ordinary operation also completes at the just-before setting, which gives the observer a baseline counter of `1` for the target tenant. The unrelated tenant starts and ends at `0`.

The coordinator moves the clock to the exact deadline, then one microsecond beyond it, in acknowledged transactions. A fresh request is denied at the exact deadline in both runs where the worker has yet to start. The paused-check run has the worker holding the grant lock during the crossing. It takes its fresh denial probe after the worker finishes, as do the other runs. All cases prove that a new request is denied strictly after the deadline.

In the paused-check run, the worker signals the result of its real grant check while its transaction is open and before the effect. The coordinator records `worker_check_confirmed` using the check’s sampled time and the already committed admission as predecessor. The worker’s `execution_authorization` row becomes visible once its own transaction commits. The coordinator records both clock changes, independently reads the post-deadline clock alongside the still-queued job and baseline counter, then releases the worker. `worker_resumed` records the new clock setting inside the worker transaction before the effect. The worker does not use this sample for another authorization decision. The terminal job, counter update and ledger entry become visible together.

`simulated_at` is an authorization sample or an explicit clock setting. `recorded_at` and `observed_at` are real PostgreSQL observations. The causal handoffs and snapshots establish ordering across transactions. The database timestamps represent recording and reading, and the simulated microsecond offsets are controlled test points. These values cannot estimate a real revocation or expiry window, and the experiment samples neither the exact database commit instant nor the behavior of external effects.

## Verification commands

The [verification workflow](../.github/workflows/verify.yml) runs the existing Compose quickstart, adds the two opt-in runs shown in the README, and re-reads all six expiry snapshots. The example was also generated through the native Windows CLI using Go 1.26.11 and PostgreSQL 17.12. A v0.1.0 CLI generated two revocation fixtures first. After running `init` with the new CLI, both old runs remained inspectable with the same judgments.

```powershell
$env:DUSKLINE_DATABASE_URL = 'postgres://duskline@127.0.0.1:55439/postgres?sslmode=disable'
$env:DUSKLINE_TEST_DATABASE_URL = $env:DUSKLINE_DATABASE_URL
go build -trimpath -o duskline.exe ./cmd/duskline
.\duskline.exe init
.\duskline.exe experiment --out results/first
.\duskline.exe experiment --out results/second
.\duskline.exe experiment --scenario expiry --out docs/expiry-example
.\duskline.exe experiment --scenario expiry --out results/expiry-second
foreach ($dir in @('results/first', 'results/second', 'docs/expiry-example', 'results/expiry-second')) {
    $report = Get-Content -Raw -LiteralPath "$dir/comparison.json" | ConvertFrom-Json
    foreach ($result in $report.results) {
        .\duskline.exe inspect --run $result.run_id
    }
}
go test -count=1 -v ./...
go vet ./...
```
