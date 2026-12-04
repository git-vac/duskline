# Duskline

An engineer’s temporary grant expires at noon. A request accepted at 11:59 is still in a queue. Should the worker execute it at 12:01, and what evidence would show that it did?

Duskline is a proposed testbed for identity and platform engineers measuring the interval between a revocation decision and the last operation that succeeds. Each experiment declares where authorization must be checked and which clock supplies each timestamp.

**Status — design brief.** The first release targets a local, reproducible experiment.

## The first measurement

Give one principal temporary access to one synthetic resource. Submit work before expiry and pause the worker. Revoke the grant, release the worker, and inspect the resulting state through a separate observer. Compare authorization at enqueue time with revalidation at execution time. Include one valid grant and one unrelated tenant as controls.

The report should show grant, enqueue, revocation, dequeue, authorization decision and committed effect on one timeline. If polling observes success followed by denial, report the interval bounded by those observations. Missing events and clock uncertainty stay visible.

## Proposed architecture

- **Go** for a small CLI, API and worker. Interfaces for the clock and grant store allow deterministic boundary tests.
- **PostgreSQL** for grants, queued jobs and effects. A transactional queue keeps the first experiment reproducible with one stateful dependency.
- **Docker Compose** for the local topology and **OpenTelemetry** for correlating API and worker spans. Persist observed effects separately from traces.
- Add an opt-in **OpenTofu** environment and one cloud identity adapter after the local experiment is reproducible. Publish actual provider behavior separately from the local model.

## Release criterion

Another engineer can reproduce a delayed job, switch the enforcement point, and explain precisely why the outcome changed. Subsequent experiments can introduce cache expiry, retries and multiple workers one variable at a time.

[OpenTelemetry traces](https://opentelemetry.io/docs/concepts/signals/traces/)
