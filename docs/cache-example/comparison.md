# Duskline · cached authorization after revocation

The worker-local cache holds positive decisions for a fixed 8 simulated seconds from the successful check, capped by the grant deadline. Probes run every 2 simulated seconds. The paired revocation runs warm at time zero and revoke at +2 seconds from warm-up. The first post-revocation probe shares the revocation’s simulated timestamp and follows independent confirmation of the commit.

| Variant | Last observed committed success | First observed denial | Sampled transition | Contract | Policy |
| --- | --- | --- | --- | --- | --- |
| uncached | None observed | +0 s | Denied by +0 s | matched | satisfied |
| cached | +4 s | +6 s | (+4 s, +6 s] | matched | violated |
| grant_ceiling | — | — | Grant expiry control | matched | satisfied |

Summary offsets are relative to confirmed revocation in simulated time. `violated` means an independently observed probe committed after revocation, or at or after the grant deadline in the ceiling control. A cache hit is an authorization decision. The independent database observer verifies effects from job status, ledger, and protected state. Sampling bounds describe this controlled workload. Estimating a real service or provider’s revocation window would require provider-specific evidence and a real-time experiment.

## uncached

Run `JRLMA7U3YOXUNA6LUNGSZDGQNA`.

The first probe was denied, and every later sampled job was denied.

Grant deadline `2040-01-01T01:00:00.000000Z`.

| Seq | Predecessor | Recorded UTC | Simulated time | Job | Event | Outcome | Source |
| ---: | ---: | --- | --- | --- | --- | --- | --- |
| 1210 | 1209 | 2026-12-05T10:14:09.382313Z | 2040-01-01T00:00:00.000000Z | `ordinary` | `execution_authorization` | valid | database |
| 1212 | 1211 | 2026-12-05T10:14:09.534620Z | 2040-01-01T00:00:00.000000Z | `ordinary` | `job_observed` | committed | — |
| 1214 | 1213 | 2026-12-05T10:14:09.560121Z | 2040-01-01T00:00:02.000000Z | `delayed` | `grant_revoked` | recorded | — |
| 1215 | 1214 | 2026-12-05T10:14:09.561716Z | 2040-01-01T00:00:02.000000Z | `delayed` | `revocation_confirmed` | visible | — |
| 1216 | 1215 | 2026-12-05T10:14:09.564133Z | 2040-01-01T00:00:02.000000Z | `fresh` | `job_enqueue_denied` | revoked | — |
| 1217 | 1216 | 2026-12-05T10:14:09.565356Z | 2040-01-01T00:00:02.000000Z | `unrelated-scope` | `scope_probe` | out_of_scope | database |
| 1219 | 1218 | 2026-12-05T10:14:09.566345Z | 2040-01-01T00:00:02.000000Z | `cold` | `execution_authorization` | revoked | database |
| 1221 | 1220 | 2026-12-05T10:14:09.569582Z | 2040-01-01T00:00:02.000000Z | `cold` | `job_observed` | no_effect | — |

| Job | Offset from revocation | Simulated authorization time | Source | Decision | Cached until | Observed effect | Observer evidence recorded UTC |
| --- | ---: | --- | --- | --- | --- | --- | --- |
| `probe-02s` | +0 s | 2040-01-01T00:00:02.000000Z | database | revoked | — | No effect | 2026-12-05T10:14:09.572833Z |
| `probe-04s` | +2 s | 2040-01-01T00:00:04.000000Z | database | revoked | — | No effect | 2026-12-05T10:14:09.577923Z |
| `probe-06s` | +4 s | 2040-01-01T00:00:06.000000Z | database | revoked | — | No effect | 2026-12-05T10:14:09.591682Z |
| `probe-08s` | +6 s | 2040-01-01T00:00:08.000000Z | database | revoked | — | No effect | 2026-12-05T10:14:09.596798Z |
| `probe-10s` | +8 s | 2040-01-01T00:00:10.000000Z | database | revoked | — | No effect | 2026-12-05T10:14:09.601591Z |

Final snapshot at 2026-12-05T10:14:09.602061Z. Target counter **1**. Unrelated tenant counter **0**.

## cached

Run `ZUQ3YBYL3YF4O7BLUSWBLDI6YB`.

The sampled transition falls after the last committed success and at or before the first observed denial.

Grant deadline `2040-01-01T01:00:00.000000Z`.

| Seq | Predecessor | Recorded UTC | Simulated time | Job | Event | Outcome | Source |
| ---: | ---: | --- | --- | --- | --- | --- | --- |
| 1255 | 1254 | 2026-12-05T10:14:09.905231Z | 2040-01-01T00:00:00.000000Z | `ordinary` | `execution_authorization` | valid | cache_miss |
| 1257 | 1256 | 2026-12-05T10:14:09.910513Z | 2040-01-01T00:00:00.000000Z | `ordinary` | `job_observed` | committed | — |
| 1259 | 1258 | 2026-12-05T10:14:09.912594Z | 2040-01-01T00:00:02.000000Z | `delayed` | `grant_revoked` | recorded | — |
| 1260 | 1259 | 2026-12-05T10:14:09.916544Z | 2040-01-01T00:00:02.000000Z | `delayed` | `revocation_confirmed` | visible | — |
| 1261 | 1260 | 2026-12-05T10:14:09.917465Z | 2040-01-01T00:00:02.000000Z | `fresh` | `job_enqueue_denied` | revoked | — |
| 1262 | 1261 | 2026-12-05T10:14:09.918433Z | 2040-01-01T00:00:02.000000Z | `unrelated-scope` | `scope_probe` | out_of_scope | cache_miss |
| 1264 | 1263 | 2026-12-05T10:14:09.919499Z | 2040-01-01T00:00:02.000000Z | `cold` | `execution_authorization` | revoked | cache_miss |
| 1266 | 1265 | 2026-12-05T10:14:09.928855Z | 2040-01-01T00:00:02.000000Z | `cold` | `job_observed` | no_effect | — |

| Job | Offset from revocation | Simulated authorization time | Source | Decision | Cached until | Observed effect | Observer evidence recorded UTC |
| --- | ---: | --- | --- | --- | --- | --- | --- |
| `probe-02s` | +0 s | 2040-01-01T00:00:02.000000Z | cache_hit | valid | 2040-01-01T00:00:08.000000Z | Applied | 2026-12-05T10:14:09.934256Z |
| `probe-04s` | +2 s | 2040-01-01T00:00:04.000000Z | cache_hit | valid | 2040-01-01T00:00:08.000000Z | Applied | 2026-12-05T10:14:09.938093Z |
| `probe-06s` | +4 s | 2040-01-01T00:00:06.000000Z | cache_hit | valid | 2040-01-01T00:00:08.000000Z | Applied | 2026-12-05T10:14:09.945400Z |
| `probe-08s` | +6 s | 2040-01-01T00:00:08.000000Z | cache_miss | revoked | — | No effect | 2026-12-05T10:14:09.952208Z |
| `probe-10s` | +8 s | 2040-01-01T00:00:10.000000Z | cache_miss | revoked | — | No effect | 2026-12-05T10:14:09.958064Z |

Final snapshot at 2026-12-05T10:14:09.958729Z. Target counter **4**. Unrelated tenant counter **0**.

## grant_ceiling

Run `7M5EM6S2U6OSNUASBEUASXFJO6`.

Grant deadline `2040-01-01T00:00:04.000000Z`.

| Seq | Predecessor | Recorded UTC | Simulated time | Job | Event | Outcome | Source |
| ---: | ---: | --- | --- | --- | --- | --- | --- |
| 1297 | 1296 | 2026-12-05T10:14:09.976640Z | 2040-01-01T00:00:00.000000Z | `ordinary` | `execution_authorization` | valid | cache_miss |
| 1299 | 1298 | 2026-12-05T10:14:09.980500Z | 2040-01-01T00:00:00.000000Z | `ordinary` | `job_observed` | committed | — |

| Job | Offset from warm-up | Simulated authorization time | Source | Decision | Cached until | Observed effect | Observer evidence recorded UTC |
| --- | ---: | --- | --- | --- | --- | --- | --- |
| `probe-02s` | +2 s | 2040-01-01T00:00:02.000000Z | cache_hit | valid | 2040-01-01T00:00:04.000000Z | Applied | 2026-12-05T10:14:09.987226Z |
| `probe-04s` | +4 s | 2040-01-01T00:00:04.000000Z | cache_miss | expired | — | No effect | 2026-12-05T10:14:09.992126Z |
| `probe-06s` | +6 s | 2040-01-01T00:00:06.000000Z | cache_miss | expired | — | No effect | 2026-12-05T10:14:10.109060Z |

Final snapshot at 2026-12-05T10:14:10.109785Z. Target counter **2**. Unrelated tenant counter **0**.
