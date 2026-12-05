# Duskline · Keycloak user logout

**Status** — complete. Provider pin `Keycloak 26.8.2`. Realm `duskline-oidc-injzqxbiybv365gxx63zbqtw62`.

The hypothesis was that a signed access token would remain valid under offline checks before its expiry, while introspection and the refresh grant would reflect removal of the online session. Each access path used the same original access token and a separate counter.

Access fingerprint `e9c9123b88e27ddd1de49c98`. Refresh fingerprint `c94ca9f4ed18ef5fe0a79916`. The provider issued the access token at 2026-12-05T15:39:11.000000Z with `exp` at 2026-12-05T15:41:11.000000Z.

Master discovery responded at 2026-12-05T15:39:10.415388Z.

Admin server information confirmed the provider version at 2026-12-05T15:39:10.524824Z. Fixture discovery and signing keys were ready at 2026-12-05T15:39:11.291793Z.

The coordinator sent `POST /admin/realms/{realm}/users/{user-id}/logout` at 2026-12-05T15:39:11.471587Z and recorded HTTP 204 at 2026-12-05T15:39:11.487587Z.

| Access validation | Observed after logout |
| --- | --- |
| offline | Allowed before logout and at every post-logout sample |
| introspection | Denied at every post-logout sample |

| Control | Before logout | After probes |
| --- | --- | --- |
| Original online session | Original visible, 1 online at 2026-12-05T15:39:11.415377Z | Original absent, 0 online at 2026-12-05T15:39:13.003580Z |
| Grant using the original refresh token | issued, HTTP 200 at 2026-12-05T15:39:11.404863Z | rejected, HTTP 400 at 2026-12-05T15:39:13.009579Z (`invalid_grant`) |

| Probe | Validation | Planned offset | Actual start offset | Request started UTC | Decision recorded UTC | Access decision | Verified effect | Counter |
| --- | --- | ---: | ---: | --- | --- | --- | --- | --- |
| 0 | offline | — | — | 2026-12-05T15:39:11.454831Z | 2026-12-05T15:39:11.454831Z | allowed (`signature_and_claims_valid`) | Committed | 0 → 1 |
| 0 | introspection | — | — | 2026-12-05T15:39:11.461076Z | 2026-12-05T15:39:11.470587Z | allowed (`provider_active`) HTTP 200 | Committed | 0 → 1 |
| 1 | offline | 0 ms | 0 ms | 2026-12-05T15:39:11.488415Z | 2026-12-05T15:39:11.488415Z | allowed (`signature_and_claims_valid`) | Committed | 1 → 2 |
| 1 | introspection | 0 ms | 4 ms | 2026-12-05T15:39:11.491678Z | 2026-12-05T15:39:11.497995Z | denied (`provider_inactive`) HTTP 200 | No effect | 1 → 1 |
| 2 | offline | 500 ms | 501 ms | 2026-12-05T15:39:11.989473Z | 2026-12-05T15:39:11.989473Z | allowed (`signature_and_claims_valid`) | Committed | 2 → 3 |
| 2 | introspection | 500 ms | 502 ms | 2026-12-05T15:39:11.990474Z | 2026-12-05T15:39:11.998473Z | denied (`provider_inactive`) HTTP 200 | No effect | 1 → 1 |
| 3 | offline | 1000 ms | 1000 ms | 2026-12-05T15:39:12.488504Z | 2026-12-05T15:39:12.488504Z | allowed (`signature_and_claims_valid`) | Committed | 3 → 4 |
| 3 | introspection | 1000 ms | 1002 ms | 2026-12-05T15:39:12.489652Z | 2026-12-05T15:39:12.495201Z | denied (`provider_inactive`) HTTP 200 | No effect | 1 → 1 |
| 4 | offline | 1500 ms | 1500 ms | 2026-12-05T15:39:12.987733Z | 2026-12-05T15:39:12.987733Z | allowed (`signature_and_claims_valid`) | Committed | 4 → 5 |
| 4 | introspection | 1500 ms | 1502 ms | 2026-12-05T15:39:12.989732Z | 2026-12-05T15:39:12.996066Z | denied (`provider_inactive`) HTTP 200 | No effect | 1 → 1 |

The final independent PostgreSQL snapshot at 2026-12-05T15:39:13.010334Z saw counter **5** for offline validation and **1** for introspection. Realm cleanup was `deleted`.

The experiment schedules 4 probes per path at 500 ms intervals for up to 8s after the logout reply. Actual offsets use process monotonic time from that reply. UTC event records use the coordinator clock, token claims use the provider clock, and observer snapshots use PostgreSQL statement time. The reply acknowledges the admin action. A timeline of bounded observations alone cannot locate a revocation instant or predict behavior of another provider or deployment.
