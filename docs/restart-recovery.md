# Session recovery after resource restart

The single-instance resource can continue to enforce a confirmed logout after losing its process memory. The relying party verifies the signed Keycloak 26.8.2 back-channel logout and binds it to the enrolled issuer, subject, and session. In this experiment it sets the invalidation time on that exact PostgreSQL row and waits for a successful `COMMIT` with `synchronous_commit=local` and `fsync` enabled before acknowledging the callback. If PostgreSQL fails to acknowledge the commit, the relying party returns HTTP 503 and leaves the notification ID available for a repeated delivery. The database row keeps its original invalidation time on repeated writes. [Back-channel verification](backchannel-logout.md) · [PostgreSQL WAL settings](https://www.postgresql.org/docs/17/runtime-config-wal.html#RUNTIME-CONFIG-WAL-SETTINGS)

The coordinator, relying party, PostgreSQL, Keycloak, and independent reader stay running. The CLI starts the resource as a child executable and sends private requests over its stdin and stdout pipes. The child validates access tokens and writes the synthetic effects. After both users commit pre-logout work, the coordinator waits for the genuine callback, the admin reply, the target-only provider session change, and an independent read of the durable PostgreSQL row. The original resource reloads its session state, and the observer verifies that the logged-out session is already denied before the process is killed. The coordinator waits for its exit and starts a fresh process with empty memory. The database session rows and effect ledger survive. The replacement retrieves public signing keys from Keycloak and loads both stored sessions from one PostgreSQL snapshot. The tokens used for all probes are the originals and remain in private process memory and pipes. Only token fingerprints appear in the report.

The harness deliberately withholds the replacement’s startup load until it has sent one request for each subject. While recovery is pending, the resource returns `unavailable` and writes no effects. An incomplete session snapshot or unavailable signing keys prevents readiness. Once ready, authorization uses offline validation and the recovered session state. The logged-out session receives a confirmed denial and the still-valid unrelated session can commit again. Probe timestamps come from the resource clock. PostgreSQL records the invalidation and independent read timestamps on its own clock. Each ledger probe independently checks the counter and effect IDs before and after the request.

The experiment serializes requests around the original resource’s reload and the process restart. The sampled enforcement contract starts at recovery readiness. Live refresh latency, callback redelivery across relying-party failures, provider or database restarts, and propagation to replicas remain unmeasured. The interval between process exit and replacement boot is unsampled. [Measured timeline](restart-example/comparison.md) · [Structured evidence](restart-example/comparison.json)

## Reproduce the result

Follow the [local Keycloak setup](keycloak-logout.md#run-with-compose) through the build step, then run the restart experiment in the private Compose network. Each run creates a fresh realm. Give each invocation a different callback container name.

```sh
docker compose run --rm --name duskline-rp-restart-first -e DUSKLINE_BACKCHANNEL_HOST=duskline-rp-restart-first oidc experiment --scenario restart --out /results/restart-first
docker compose run --rm --name duskline-rp-restart-second -e DUSKLINE_BACKCHANNEL_HOST=duskline-rp-restart-second oidc experiment --scenario restart --out /results/restart-second
docker compose run --rm oidc inspect --run RESOURCE_RUN_ID
docker compose --profile oidc down --volumes
```

Use the `subjects.target.run_id` and `subjects.control.run_id` from each `comparison.json` to re-read the `session_offline` ledgers. The target should have committed probe `[0]` and the control should have committed `[0, 1, 3]`. The checked-in report comes from the same CLI against native Keycloak 26.8.2 and PostgreSQL 17.12. CI reruns the experiment in the pinned containers.
