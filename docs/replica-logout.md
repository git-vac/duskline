# Logout propagation to two replicas

A confirmed Keycloak logout becomes enforceable on each resource replica when that replica applies the durable invalidation to its local session view. Each run enrolls the same target and an unrelated control into `replica-a` and `replica-b`, two concurrently running processes with independent session views. Each validates the original signed access tokens offline and writes its own PostgreSQL effect ledger. The relying party verifies the real callback and commits the target-only invalidation using the same durability contract as the restart experiment. The coordinator separately confirms the admin response, the callback, the stored invalidation, and the provider session state. [Restart durability and provider setup](restart-recovery.md)

After both baseline probes have committed, a barrier withholds one replica’s delivery while the other receives the target session and its stored invalidation version over private pipes. Delivery prompts that process to read PostgreSQL and apply the matching committed invalidation locally. Both child processes record receipt and visibility separately. The held replica keeps its pre-logout view even though PostgreSQL already records the logout. The coordinator probes both subjects on both replicas and reads their ledgers before releasing the barrier. A final checkpoint follows both visibility acknowledgments. The second fresh realm reverses the held replica. Probes and delivery use bounded waits. Missing process, ledger, or matching session evidence leaves the case inconclusive.

| Checkpoint and probe ID | Target on first replica | Target on held replica | Unrelated control on both |
| --- | --- | --- | --- |
| Before logout · 0 | Committed | Committed | Committed |
| One replica applied · 1 | Denied, no effect | Committed | Committed |
| Both replicas applied · 2 | Denied, no effect | Denied, no effect | Committed |

The first replica’s last observed success and first confirmed denial were probes 0 and 1. The held replica’s bounds were probes 1 and 2, and its probe 1 committed after the confirmed logout. In each run the middle checkpoint witnesses differing enforcement after the first visibility acknowledgment and before barrier release. After both acknowledgments the independent observer saw no subsequent target effect and both control effects committed at the final checkpoint. The bounds describe these observations. The hold is deliberate, and gaps between probes are unsampled. The same host clock records coordinator and resource events, the barrier establishes their causal order, and PostgreSQL recording times remain separate. Production latency, background broadcast behavior, and application-level request concurrency remain unmeasured. [Measured comparison](replica-example/comparison.md) · [Structured evidence](replica-example/comparison.json)

## Run and inspect

Follow the [local Keycloak setup](keycloak-logout.md#run-with-compose) through the build step. One invocation runs both fresh realms. Choose a unique callback container name if you repeat the command.

```sh
docker compose run --rm --name duskline-rp-replicas -e DUSKLINE_BACKCHANNEL_HOST=duskline-rp-replicas oidc experiment --scenario replicas --out /results/replicas
docker compose run --rm oidc inspect --run RESOURCE_RUN_ID
docker compose --profile oidc down --volumes
```

Each `cases[].replicas.*.ledgers.*.run_id` identifies a replica and subject. Compare the `session_offline.effect_probe_ids` from the independent inspect command with the probe IDs in the report. The generated example uses native Keycloak 26.8.2 and PostgreSQL 17.12. CI uses the pinned containers and rereads all eight ledgers. The report contains fingerprints and synthetic identifiers.
