# Duskline · session recovery after resource restart

Keycloak 26.8.2, realm `duskline-oidc-restart-xma5th2esmivrrqbne7kgrp63t`. Status **complete**. Callback `verified`. Realm cleanup `deleted`.

| Event | Coordinator or resource UTC |
| --- | --- |
| Original resource process booted (PID 33100) | 2026-12-06T21:36:55.376657Z |
| Original resource ready from stored session state | 2026-12-06T21:36:55.530128Z |
| Administrator requested user logout | 2026-12-06T21:36:55.566364Z |
| Relying party received Keycloak callback | 2026-12-06T21:36:55.577369Z |
| Relying party verified the target session binding | 2026-12-06T21:36:55.577369Z |
| PostgreSQL acknowledged a local synchronous commit | 2026-12-06T21:36:55.578336Z |
| Relying party accepted logout, then replied HTTP 200 | 2026-12-06T21:36:55.578336Z |
| Administrator received HTTP 204 | 2026-12-06T21:36:55.585558Z |
| Independent PostgreSQL read saw only the target invalidated | 2026-12-06T21:36:55.586073Z |
| Original resource reloaded the invalidation | 2026-12-06T21:36:55.606147Z |
| Original resource termination observed | 2026-12-06T21:36:55.610227Z |
| Replacement resource process booted (PID 10660) | 2026-12-06T21:36:55.630144Z |
| Replacement resource ready after reading both stored sessions | 2026-12-06T21:36:55.676222Z |

PostgreSQL recorded the invalidation inside the transaction at 2026-12-06T21:36:55.578938Z. The commit acknowledgment above marks durability.

| Checkpoint | Subject | Decision UTC | Decision | Independent effect | Counter |
| --- | --- | --- | --- | --- | --- |
| before_logout | target | 2026-12-06T21:36:55.561153Z | allowed (`signature_and_restored_session_valid`) | Committed | 0 → 1 |
| before_logout | control | 2026-12-06T21:36:55.565364Z | allowed (`signature_and_restored_session_valid`) | Committed | 0 → 1 |
| after_commit_before_exit | target | 2026-12-06T21:36:55.606674Z | denied (`durable_session_invalidated`) | No effect | 1 → 1 |
| after_commit_before_exit | control | 2026-12-06T21:36:55.607203Z | allowed (`signature_and_restored_session_valid`) | Committed | 1 → 2 |
| after_boot_before_recovery | target | 2026-12-06T21:36:55.630144Z | unavailable (`session_recovery_unavailable`) | No effect | 1 → 1 |
| after_boot_before_recovery | control | 2026-12-06T21:36:55.630665Z | unavailable (`session_recovery_unavailable`) | No effect | 2 → 2 |
| after_recovery | target | 2026-12-06T21:36:55.676222Z | denied (`durable_session_invalidated`) | No effect | 1 → 1 |
| after_recovery | control | 2026-12-06T21:36:55.677224Z | allowed (`signature_and_restored_session_valid`) | Committed | 2 → 3 |

- target ledger `oidc-restart-xma5th2esmivrrqbne7kgrp63t-target` had committed probe IDs `[0]`.
- control ledger `oidc-restart-xma5th2esmivrrqbne7kgrp63t-control` had committed probe IDs `[0, 1, 3]`.

Only the resource process restarted. Keycloak, the relying party, PostgreSQL, and the independent observer stayed up. The harness held recovery until both startup probes finished.
