# Transaction ordering

Duskline compares two contracts for one queued increment against the same starting state. Each mode gets a fresh run ID, its own grant and job keys, and separate counters for the target tenant and the unrelated control tenant.

## The two commit points

- **Revocation becomes authoritative** when PostgreSQL commits the transaction that sets `grants.revoked_at`. The API returns after commit acknowledgement. Before releasing the worker, the coordinator also requires a separate snapshot to see the revoked grant and the still-queued job.
- **An operation takes effect** when PostgreSQL commits the increment, the effect ledger entry, and the terminal job status in the same transaction. The observer uses its own connection pool and a read-only repeatable-read transaction to read all three against one snapshot.

`revoked_at` and timeline entries use PostgreSQL `clock_timestamp()` sampled inside their transactions. A timeline row proves its transaction is visible once the observer can read that row. Its timestamp is the recording time. The exact commit time is unsampled. The release marker depends on the acknowledged and independently observed revocation, and the delayed dequeue depends on the release marker. That chain establishes ordering even when the timestamps are close. Sequence numbers are durable event identifiers and may have gaps after rollback. They do not form a global commit clock.

## Authorization and retries

Admission locks the grant row, verifies the principal, tenant and resource, checks expiry using the database clock, and writes the queue entry in the same transaction. The committed queue entry represents the admission decision.

- **Authorize at enqueue.** The worker honors the admission decision carried by the queue row. Revocation may commit before this work takes effect. Fresh submissions still have to pass the grant check.
- **Revalidate at execution.** The worker uses `SELECT … FOR UPDATE` under `READ COMMITTED` and keeps that grant lock through the effect and job-status commit. Revocation updates the same row. If revocation commits first, the worker sees the revoked grant and denies the job. If the worker checks first, revocation waits until the worker commits or rolls back. The integration test pauses the worker after the check and confirms the lock dependency through `pg_blocking_pids` before allowing the write.

A worker locks the `(run_id, job_id)` queue row before processing. A competing delivery waits and then sees its terminal status. The effect ledger uses the same key as its primary key, and the resource update and ledger insert roll back together. The same guarantees apply when a worker restarts after losing the commit acknowledgement and is given the same job ID again.

## Reading the evidence

A successful ordinary job establishes the target counter at `1`. A confirmed delayed denial requires the worker’s terminal denial and causal chain, target counter `1`, an untouched unrelated counter at `0`, and no delayed ledger entry. A committed effect instead requires a delayed ledger entry and target counter `2`. A fresh admission denied explicitly for revocation is a control on the grant transition. Missing or conflicting evidence yields an inconclusive result. `inspect` can read an independent snapshot again after an interrupted observation.

These guarantees apply to this PostgreSQL model. The same transaction protects the grant and the synthetic counter. A remote side effect would require its own ordering and idempotency design. The revocation comparison uses PostgreSQL time for expiry checks and keeps the deadline beyond the controlled sequence. The opt-in expiry comparison supplies deterministic authorization time to those same checks and measures a transaction that passes its check before expiry and commits afterward. [Scheduled expiry evidence](scheduled-expiry.md)

The [cached authorization experiment](cached-authorization.md) adds an opt-in execution worker with a fixed lifetime for positive cached decisions. A cache miss takes the same grant lock as uncached execution. A hit uses an unexpired prior decision while the job transaction still protects the effect and ledger. This changes the revocation guarantee for that worker and leaves the existing execution path in place for the default experiment.

## Follow-up experiments

| Experiment | Factor to vary | Hypothesis |
| --- | --- | --- |
| Opt-in cloud identity | Substitute one provider identity adapter provisioned with OpenTofu while holding the job schedule constant | The provider’s own revocation confirmation and the decline in externally observed successes may occur at different times. Record both clocks and publish the provider observations separately. |
