# Duskline · logout propagation to two replicas

Provider `Keycloak 26.8.2`. Each realm uses two simultaneously running resource processes. The coordinator holds one delivery until it has independently checked both replicas' effects.

## Run 1 · held replica-b

Realm `duskline-oidc-replicas-ub26nvoz3e2qxvsjrjhvvqmcsi`. Status **complete**. Callback `verified`. Realm cleanup `deleted`.

Callback verified at 2026-12-06T21:55:58.292813Z. PostgreSQL commit acknowledged at 2026-12-06T21:55:58.293814Z. Callback accepted at 2026-12-06T21:55:58.293814Z. Admin returned HTTP 204 at 2026-12-06T21:55:58.302207Z.

Barrier held at 2026-12-06T21:55:58.317663Z. Released at 2026-12-06T21:55:58.321662Z. Both visibility acknowledgments recorded at 2026-12-06T21:55:58.321662Z.

| Replica | PID | Delivery received UTC | Invalidation visible UTC | Last target success | First target denial |
| --- | --- | --- | --- | --- | --- |
| replica-a | 11000 | 2026-12-06T21:55:58.317663Z | 2026-12-06T21:55:58.317663Z | 0 at 2026-12-06T21:55:58.269813Z | 1 at 2026-12-06T21:55:58.317663Z |
| replica-b | 24520 | 2026-12-06T21:55:58.321662Z | 2026-12-06T21:55:58.321662Z | 1 at 2026-12-06T21:55:58.319665Z | 2 at 2026-12-06T21:55:58.323661Z |

| Replica | Checkpoint | Target decision and effect | Control decision and effect |
| --- | --- | --- | --- |
| replica-a | 0 · `before_logout` | allowed · Committed | allowed · Committed |
| replica-a | 1 · `one_replica_applied` | denied · No effect | allowed · Committed |
| replica-a | 2 · `both_replicas_applied` | denied · No effect | allowed · Committed |
| replica-b | 0 · `before_logout` | allowed · Committed | allowed · Committed |
| replica-b | 1 · `one_replica_applied` | allowed · Committed | allowed · Committed |
| replica-b | 2 · `both_replicas_applied` | denied · No effect | allowed · Committed |

- replica-a target ledger `oidc-replicas-ub26nvoz3e2qxvsjrjhvvqmcsi-target-replica-a` committed probes `[0]`.
- replica-a control ledger `oidc-replicas-ub26nvoz3e2qxvsjrjhvvqmcsi-control-replica-a` committed probes `[0 1 2]`.
- replica-b target ledger `oidc-replicas-ub26nvoz3e2qxvsjrjhvvqmcsi-target-replica-b` committed probes `[0 1]`.
- replica-b control ledger `oidc-replicas-ub26nvoz3e2qxvsjrjhvvqmcsi-control-replica-b` committed probes `[0 1 2]`.

## Run 2 · held replica-a

Realm `duskline-oidc-replicas-zustr7aij5azswv7a6rkzefp6a`. Status **complete**. Callback `verified`. Realm cleanup `deleted`.

Callback verified at 2026-12-06T21:56:00.524986Z. PostgreSQL commit acknowledged at 2026-12-06T21:56:00.526031Z. Callback accepted at 2026-12-06T21:56:00.526031Z. Admin returned HTTP 204 at 2026-12-06T21:56:00.532030Z.

Barrier held at 2026-12-06T21:56:00.547739Z. Released at 2026-12-06T21:56:00.552701Z. Both visibility acknowledgments recorded at 2026-12-06T21:56:00.552701Z.

| Replica | PID | Delivery received UTC | Invalidation visible UTC | Last target success | First target denial |
| --- | --- | --- | --- | --- | --- |
| replica-a | 34620 | 2026-12-06T21:56:00.552701Z | 2026-12-06T21:56:00.552701Z | 1 at 2026-12-06T21:56:00.548268Z | 2 at 2026-12-06T21:56:00.553229Z |
| replica-b | 34140 | 2026-12-06T21:56:00.547739Z | 2026-12-06T21:56:00.547739Z | 0 at 2026-12-06T21:56:00.510019Z | 1 at 2026-12-06T21:56:00.551119Z |

| Replica | Checkpoint | Target decision and effect | Control decision and effect |
| --- | --- | --- | --- |
| replica-a | 0 · `before_logout` | allowed · Committed | allowed · Committed |
| replica-a | 1 · `one_replica_applied` | allowed · Committed | allowed · Committed |
| replica-a | 2 · `both_replicas_applied` | denied · No effect | allowed · Committed |
| replica-b | 0 · `before_logout` | allowed · Committed | allowed · Committed |
| replica-b | 1 · `one_replica_applied` | denied · No effect | allowed · Committed |
| replica-b | 2 · `both_replicas_applied` | denied · No effect | allowed · Committed |

- replica-a target ledger `oidc-replicas-zustr7aij5azswv7a6rkzefp6a-target-replica-a` committed probes `[0 1]`.
- replica-a control ledger `oidc-replicas-zustr7aij5azswv7a6rkzefp6a-control-replica-a` committed probes `[0 1 2]`.
- replica-b target ledger `oidc-replicas-zustr7aij5azswv7a6rkzefp6a-target-replica-b` committed probes `[0]`.
- replica-b control ledger `oidc-replicas-zustr7aij5azswv7a6rkzefp6a-control-replica-b` committed probes `[0 1 2]`.

After the first replica acknowledged visibility and while the barrier still held delivery to the second, the delivered replica denied the target while the held replica committed its probe. After both visibility acknowledgments, both denied the target and both controls committed.

Decision bounds span observed probes. The artificial handoff and unsampled gaps leave production propagation time unmeasured. Coordinator and resource timestamps use the same host clock, and the barrier fixes their causal order. PostgreSQL timestamps are reported separately.
