# Duskline · explicit revocation

**Policy under review** — No pending work may take effect after revocation.

| Enforcement | Expected delayed effect | Observed delayed effect | Contract | Policy |
| --- | --- | --- | --- | --- |
| Authorize at enqueue | Applied | Applied | matched | violated |
| Revalidate at execution | No effect | No effect | matched | satisfied |

One intentionally ordered delayed job per mode. The comparison establishes causal order and committed state for those jobs. A last-success time or an estimate of the revocation window would require repeated, timed probes.

**Clock** — PostgreSQL clock_timestamp() in UTC. Event timestamps are sampled inside transactions. The worker release follows commit acknowledgement and an independent read of the revocation. Each predecessor identifies a causal dependency.

## Authorize at enqueue

Run `FH5UYAJBCJG5REB6A2XNUOMOX6`

| Seq | Predecessor | Recorded UTC | Job | Principal | Component | Event | Outcome |
| ---: | ---: | --- | --- | --- | --- | --- | --- |
| 80 | — | 2026-12-04 20:09:54.511901 | ordinary | engineer | api | `grant_created` | active |
| 81 | 80 | 2026-12-04 20:09:54.524164 | ordinary | engineer | api | `job_enqueued` | accepted |
| 82 | 81 | 2026-12-04 20:09:54.830157 | ordinary | engineer | worker | `job_dequeued` | processing |
| 83 | 82 | 2026-12-04 20:09:54.830433 | ordinary | engineer | worker | `execution_authorization` | carried |
| 84 | 83 | 2026-12-04 20:09:54.831849 | ordinary | engineer | worker | `job_finished` | applied |
| 85 | 84 | 2026-12-04 20:09:54.878779 | delayed | engineer | worker | `worker_paused` | waiting |
| 86 | 85 | 2026-12-04 20:09:54.880032 | delayed | engineer | api | `job_enqueued` | accepted |
| 87 | 86 | 2026-12-04 20:09:54.884697 | delayed | engineer | api | `grant_revoked` | recorded |
| 88 | 87 | 2026-12-04 20:09:54.886324 | delayed | engineer | coordinator | `worker_released` | revocation_visible |
| 89 | 88 | 2026-12-04 20:09:54.887067 | delayed | engineer | worker | `job_dequeued` | processing |
| 90 | 89 | 2026-12-04 20:09:54.887267 | delayed | engineer | worker | `execution_authorization` | carried |
| 91 | 90 | 2026-12-04 20:09:54.887781 | delayed | engineer | worker | `job_finished` | applied |
| 92 | 91 | 2026-12-04 20:09:54.890509 | fresh | engineer | api | `job_enqueue_denied` | revoked |

**Observer** — At 2026-12-04 20:09:54.892180 UTC the independent database snapshot read the following state.

- `target` counter is **2**.
- `unrelated` counter is **0**.
- The delayed job has an effect ledger entry showing **1 → 2**.

## Revalidate at execution

Run `K2WJ6QJD6TOQEQRBYO6P5COL45`

| Seq | Predecessor | Recorded UTC | Job | Principal | Component | Event | Outcome |
| ---: | ---: | --- | --- | --- | --- | --- | --- |
| 93 | — | 2026-12-04 20:09:54.894121 | ordinary | engineer | api | `grant_created` | active |
| 94 | 93 | 2026-12-04 20:09:54.895830 | ordinary | engineer | api | `job_enqueued` | accepted |
| 95 | 94 | 2026-12-04 20:09:54.897881 | ordinary | engineer | worker | `job_dequeued` | processing |
| 96 | 95 | 2026-12-04 20:09:54.898269 | ordinary | engineer | worker | `execution_authorization` | valid |
| 97 | 96 | 2026-12-04 20:09:54.898754 | ordinary | engineer | worker | `job_finished` | applied |
| 98 | 97 | 2026-12-04 20:09:54.901146 | delayed | engineer | worker | `worker_paused` | waiting |
| 99 | 98 | 2026-12-04 20:09:54.903105 | delayed | engineer | api | `job_enqueued` | accepted |
| 100 | 99 | 2026-12-04 20:09:54.905303 | delayed | engineer | api | `grant_revoked` | recorded |
| 101 | 100 | 2026-12-04 20:09:54.908994 | delayed | engineer | coordinator | `worker_released` | revocation_visible |
| 102 | 101 | 2026-12-04 20:09:54.910136 | delayed | engineer | worker | `job_dequeued` | processing |
| 103 | 102 | 2026-12-04 20:09:54.910450 | delayed | engineer | worker | `execution_authorization` | revoked |
| 104 | 103 | 2026-12-04 20:09:54.910807 | delayed | engineer | worker | `job_finished` | denied |
| 105 | 104 | 2026-12-04 20:09:54.912006 | fresh | engineer | api | `job_enqueue_denied` | revoked |

**Observer** — At 2026-12-04 20:09:54.914139 UTC the independent database snapshot read the following state.

- `target` counter is **1**.
- `unrelated` counter is **0**.
- The delayed job has no effect ledger entry in this snapshot.
