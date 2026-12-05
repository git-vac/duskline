# Architecture decision · back-channel logout and offline requests

Use offline JWT validation plus a local session check when the resource’s enforcement contract starts at **local invalidation visibility**. The resource uses preloaded JWKS for signature and claim checks and an in-memory session view for authorization. The relying party verifies Keycloak’s logout token, closes its enrolled session, and sends the session key to that view. In the single-instance model, an allowing check holds a read lock until its PostgreSQL effect commits. An invalidation takes the write lock. Once invalidation is visible, later requests for that session are denied and cannot commit the synthetic effect.

The contract depends on successful notification and handoff. In the delayed case, an administrator received HTTP 204 and the relying party had already closed its session, while the resource still committed requests using the stale view. Systems that require a decision from live provider state must account for provider availability and may use introspection for that requirement. This experiment establishes the local boundary without measuring durable delivery, restart recovery, or propagation to multiple instances. [Measured comparison](backchannel-example/comparison.md) · [Structured evidence](backchannel-example/comparison.json)

## Provider mechanism and validation

Keycloak 26.8.2 sends the signed callback from its admin user logout flow to the OpenID Connect client attached to the session. The fixture authenticates two different users to the same confidential session client in a fresh realm. The target user’s admin logout removes that user’s sessions. The unrelated user keeps a separate session. The fixture turns off front-channel logout and configures `backchannel.logout.url` and `backchannel.logout.session.required` on the session client. The callback endpoint is the relying party, while the distinct resource client retains its existing access-token audience and introspection role. [Keycloak logout settings](https://www.keycloak.org/docs/26.8.2/server_admin/index.html#_oidc-logout) · [Keycloak Admin REST API](https://www.keycloak.org/docs-api/26.8.2/rest-api/index.html) · [Pinned callback implementation](https://github.com/keycloak/keycloak/blob/26.8.2/services/src/main/java/org/keycloak/services/managers/ResourceAdminManager.java)

The listener verifies RS256, the realm issuer, the relying-party audience, time claims, the logout event, and the absence of `nonce`. Keycloak’s pinned profile supplies the `logout+jwt` header, `Logout` payload type, `jti`, `sub`, and `sid`. An exact issuer, subject, and session key must match a session enrolled from a verified access token. The access path still requires its own access-token type and resource audience. The relying party deduplicates `jti` within the isolated realm and treats an already closed session idempotently. The harness rechecks the genuine received envelope once in memory and verifies that the local invalidation timestamp is unchanged. The exports contain fingerprints and synthetic state. [OpenID Back-Channel Logout §2.6](https://openid.net/specs/openid-connect-backchannel-1_0.html) · [Pinned token claims and signing](https://github.com/keycloak/keycloak/blob/26.8.2/services/src/main/java/org/keycloak/jose/jws/DefaultTokenManager.java)

## Checkpoints and delays

| Checkpoint | Sampled paths | What it establishes |
| --- | --- | --- |
| Before admin logout | Offline, introspection, session-aware offline | Each subject and validation path can commit the baseline increment. |
| After the genuine callback is received | Offline and session-aware offline | Both local paths are sampled against the current resource view. The admin transaction may still be running, so introspection is left unsampled here. |
| After the admin response | Offline, introspection, session-aware offline | The paths are compared after the administrator has a reply. Callback and reply timestamps record their actual ordering. |
| After local invalidation is visible | Offline, introspection, session-aware offline | The target’s session-aware request is denied and the control still commits. |

The immediate case applies the invalidation before the relying party replies. The delayed case holds the already authenticated handoff for at least 500 ms after callback receipt and until the two earlier checkpoints finish. This is a simulated delay **from the relying party to the resource server**. Keycloak sends the real callback normally in both cases. The coordinator gives the reply, callback, and checkpoints eight seconds in total, with a three-second deadline on each probe. Callback and reply events can overlap a probe, and gaps between recorded observations remain unsampled. UTC timestamps use the coordinator clock, receipt-to-visibility duration uses its monotonic clock, and the independent PostgreSQL observer records statement timestamps, counters, and effect ledger IDs. The measured contract starts at local visibility. The provider-side logout instant is unsampled.

Missing or rejected callbacks are reported separately from resource decisions. An introspection outage is unavailable evidence. A valid local session can still authorize while the handoff is pending. A confirmed session-aware denial requires a matching invalidation and an independent read showing the probe had no committed effect.

In the first Compose verification, Keycloak returned HTTP 204 and its session query found no target session, but the callback listener observed zero attempts in the second realm. The session-aware path still committed after the response while introspection denied. The run was inconclusive for local invalidation. Subsequent comparisons keep one listener across the two realm-specific routes. [Initial Compose verification](https://github.com/git-vac/duskline/actions/runs/47566359962/job/145818897083)

## Run and inspect

Use the [local Keycloak setup](keycloak-logout.md#run-with-compose) through the build step, then run the comparison twice. Each invocation uses a distinct container name as its callback host on the Compose network and keeps one listener active across its two realm-specific callback paths. This gives Keycloak a stable destination within each invocation. The optional profile publishes neither service to the host. A native run uses an ephemeral loopback callback port.

```sh
docker compose run --rm --name duskline-rp-first -e DUSKLINE_BACKCHANNEL_HOST=duskline-rp-first oidc experiment --scenario backchannel --out /results/backchannel-first
docker compose run --rm --name duskline-rp-second -e DUSKLINE_BACKCHANNEL_HOST=duskline-rp-second oidc experiment --scenario backchannel --out /results/backchannel-second
docker compose run --rm oidc inspect --run RESOURCE_RUN_ID
docker compose --profile oidc down --volumes
```

Use any `subjects.*.run_id` from the JSON report for inspection. Each comparison creates two fresh realms, removes them after probing, and leaves the independent PostgreSQL effect ledgers available until teardown. The checked-in example comes from the native Keycloak 26.8.2 distribution with OpenJDK 21, Go 1.26.11, and local PostgreSQL 17.12. CI uses the pinned container and repeats both variants with fresh realms.
