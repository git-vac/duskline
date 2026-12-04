# Duskline · scheduled expiry

**Policy under review** — No pending work may take effect at or after the scheduled expiry.

| Enforcement | Expected delayed effect | Observed delayed effect | Contract | Policy |
| --- | --- | --- | --- | --- |
| Authorize at enqueue · first handled after deadline | Applied | Applied | matched | violated |
| Revalidate at execution · first handled after deadline | No effect | No effect | matched | satisfied |
| Revalidate at execution · checked before deadline, resumed after | Applied | Applied | matched | violated |

The comparison tests one deliberately ordered job in each schedule and mode. Simulated offsets describe ordering and boundary behavior. The measurement supplies neither a real elapsed window nor a database commit timestamp.

**Database clock** — PostgreSQL clock_timestamp() in UTC. Event timestamps are sampled inside transactions. The observer reads committed state.

**Authorization clock** — Deterministic simulated UTC clock stored per run in PostgreSQL. A grant is valid only while authorization time is strictly before the deadline. The coordinator advances the clock from one microsecond before to the deadline and then to one microsecond after it. In the paused case it acknowledges the actual check before advancing the clock.

## Authorize at enqueue · first handled after deadline

Run `AEA3LCGYAOF4CJQGQ5CMGP6XMF`

Simulated deadline `2040-01-01T00:00:00.000000Z`.

| Seq | Predecessor | Recorded UTC | Simulated authorization time | Job | Principal | Component | Event | Outcome |
| ---: | ---: | --- | --- | --- | --- | --- | --- | --- |
| 79 | — | 2026-12-04 20:41:37.112510 | 2039-12-31T23:59:59.999999Z | ordinary | engineer | api | `grant_created` | active |
| 80 | 79 | 2026-12-04 20:41:37.116573 | 2039-12-31T23:59:59.999999Z | ordinary | engineer | api | `job_enqueued` | accepted |
| 81 | 80 | 2026-12-04 20:41:37.120895 | — | ordinary | engineer | worker | `job_dequeued` | processing |
| 82 | 81 | 2026-12-04 20:41:37.121119 | — | ordinary | engineer | worker | `execution_authorization` | carried |
| 83 | 82 | 2026-12-04 20:41:37.122425 | — | ordinary | engineer | worker | `job_finished` | applied |
| 84 | 83 | 2026-12-04 20:41:37.124192 | 2039-12-31T23:59:59.999999Z | delayed | engineer | api | `job_enqueued` | accepted |
| 85 | 84 | 2026-12-04 20:41:37.278345 | 2040-01-01T00:00:00.000000Z | delayed | engineer | coordinator | `deadline_reached` | expired |
| 86 | 85 | 2026-12-04 20:41:37.279571 | 2040-01-01T00:00:00.000000Z | at-deadline | engineer | api | `job_enqueue_denied` | expired |
| 87 | 86 | 2026-12-04 20:41:37.282059 | 2040-01-01T00:00:00.000001Z | delayed | engineer | coordinator | `clock_advanced` | expired |
| 88 | 87 | 2026-12-04 20:41:37.285551 | 2040-01-01T00:00:00.000001Z | delayed | engineer | coordinator | `worker_released` | expired_clock_visible |
| 89 | 88 | 2026-12-04 20:41:37.286343 | — | delayed | engineer | worker | `job_dequeued` | processing |
| 90 | 89 | 2026-12-04 20:41:37.286756 | — | delayed | engineer | worker | `execution_authorization` | carried |
| 91 | 90 | 2026-12-04 20:41:37.288400 | — | delayed | engineer | worker | `job_finished` | applied |
| 92 | 91 | 2026-12-04 20:41:37.290177 | 2040-01-01T00:00:00.000001Z | fresh | engineer | api | `job_enqueue_denied` | expired |

**Observer** — At 2026-12-04 20:41:37.290823 UTC the independent database snapshot read the following state.

- `target` counter is **2**.
- `unrelated` counter is **0**.
- The delayed job has an effect ledger entry showing **1 → 2**.

## Revalidate at execution · first handled after deadline

Run `YQ7BLK55ZVWCRYFD7XINQW7KVE`

Simulated deadline `2040-01-01T00:00:00.000000Z`.

| Seq | Predecessor | Recorded UTC | Simulated authorization time | Job | Principal | Component | Event | Outcome |
| ---: | ---: | --- | --- | --- | --- | --- | --- | --- |
| 93 | — | 2026-12-04 20:41:37.292990 | 2039-12-31T23:59:59.999999Z | ordinary | engineer | api | `grant_created` | active |
| 94 | 93 | 2026-12-04 20:41:37.295970 | 2039-12-31T23:59:59.999999Z | ordinary | engineer | api | `job_enqueued` | accepted |
| 95 | 94 | 2026-12-04 20:41:37.296999 | — | ordinary | engineer | worker | `job_dequeued` | processing |
| 96 | 95 | 2026-12-04 20:41:37.297424 | 2039-12-31T23:59:59.999999Z | ordinary | engineer | worker | `execution_authorization` | valid |
| 97 | 96 | 2026-12-04 20:41:37.297871 | — | ordinary | engineer | worker | `job_finished` | applied |
| 98 | 97 | 2026-12-04 20:41:37.304978 | 2039-12-31T23:59:59.999999Z | delayed | engineer | api | `job_enqueued` | accepted |
| 99 | 98 | 2026-12-04 20:41:37.308540 | 2040-01-01T00:00:00.000000Z | delayed | engineer | coordinator | `deadline_reached` | expired |
| 100 | 99 | 2026-12-04 20:41:37.309247 | 2040-01-01T00:00:00.000000Z | at-deadline | engineer | api | `job_enqueue_denied` | expired |
| 101 | 100 | 2026-12-04 20:41:37.309894 | 2040-01-01T00:00:00.000001Z | delayed | engineer | coordinator | `clock_advanced` | expired |
| 102 | 101 | 2026-12-04 20:41:37.312013 | 2040-01-01T00:00:00.000001Z | delayed | engineer | coordinator | `worker_released` | expired_clock_visible |
| 103 | 102 | 2026-12-04 20:41:37.312718 | — | delayed | engineer | worker | `job_dequeued` | processing |
| 104 | 103 | 2026-12-04 20:41:37.313035 | 2040-01-01T00:00:00.000001Z | delayed | engineer | worker | `execution_authorization` | expired |
| 105 | 104 | 2026-12-04 20:41:37.313150 | — | delayed | engineer | worker | `job_finished` | denied |
| 106 | 105 | 2026-12-04 20:41:37.314037 | 2040-01-01T00:00:00.000001Z | fresh | engineer | api | `job_enqueue_denied` | expired |

**Observer** — At 2026-12-04 20:41:37.314604 UTC the independent database snapshot read the following state.

- `target` counter is **1**.
- `unrelated` counter is **0**.
- The delayed job has no effect ledger entry in this snapshot.

## Revalidate at execution · checked before deadline, resumed after

Run `7DPVPOTR53NPVLCIU2H2ODJ5MJ`

Simulated deadline `2040-01-01T00:00:00.000000Z`.

| Seq | Predecessor | Recorded UTC | Simulated authorization time | Job | Principal | Component | Event | Outcome |
| ---: | ---: | --- | --- | --- | --- | --- | --- | --- |
| 107 | — | 2026-12-04 20:41:37.317707 | 2039-12-31T23:59:59.999999Z | ordinary | engineer | api | `grant_created` | active |
| 108 | 107 | 2026-12-04 20:41:37.319258 | 2039-12-31T23:59:59.999999Z | ordinary | engineer | api | `job_enqueued` | accepted |
| 109 | 108 | 2026-12-04 20:41:37.320538 | — | ordinary | engineer | worker | `job_dequeued` | processing |
| 110 | 109 | 2026-12-04 20:41:37.320896 | 2039-12-31T23:59:59.999999Z | ordinary | engineer | worker | `execution_authorization` | valid |
| 111 | 110 | 2026-12-04 20:41:37.321494 | — | ordinary | engineer | worker | `job_finished` | applied |
| 112 | 111 | 2026-12-04 20:41:37.322576 | 2039-12-31T23:59:59.999999Z | delayed | engineer | api | `job_enqueued` | accepted |
| 113 | 112 | 2026-12-04 20:41:37.326076 | — | delayed | engineer | worker | `job_dequeued` | processing |
| 114 | 113 | 2026-12-04 20:41:37.326542 | 2039-12-31T23:59:59.999999Z | delayed | engineer | worker | `execution_authorization` | valid |
| 115 | 112 | 2026-12-04 20:41:37.362623 | 2039-12-31T23:59:59.999999Z | delayed | engineer | coordinator | `worker_check_confirmed` | valid |
| 116 | 115 | 2026-12-04 20:41:37.385000 | 2040-01-01T00:00:00.000000Z | delayed | engineer | coordinator | `deadline_reached` | expired |
| 117 | 116 | 2026-12-04 20:41:37.385834 | 2040-01-01T00:00:00.000001Z | delayed | engineer | coordinator | `clock_advanced` | expired |
| 118 | 117 | 2026-12-04 20:41:37.387097 | 2040-01-01T00:00:00.000001Z | delayed | engineer | coordinator | `worker_released` | expired_clock_visible |
| 119 | 118 | 2026-12-04 20:41:37.387812 | 2040-01-01T00:00:00.000001Z | delayed | engineer | worker | `worker_resumed` | continuing_checked_transaction |
| 120 | 119 | 2026-12-04 20:41:37.388286 | — | delayed | engineer | worker | `job_finished` | applied |
| 121 | 120 | 2026-12-04 20:41:37.389152 | 2040-01-01T00:00:00.000001Z | fresh | engineer | api | `job_enqueue_denied` | expired |

**Observer** — At 2026-12-04 20:41:37.389558 UTC the independent database snapshot read the following state.

- `target` counter is **2**.
- `unrelated` counter is **0**.
- The delayed job has an effect ledger entry showing **1 → 2**.
