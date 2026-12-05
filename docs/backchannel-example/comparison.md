# Duskline · Keycloak back-channel logout

Provider pin `Keycloak 26.8.2`. Both variants use real signed callbacks and two independently authenticated subjects. The delayed variant holds the validated notification at the handoff from the relying party to the resource server.

| Variant | Target session-aware effect after admin reply | Target session-aware effect after callback receipt | Target session-aware effect after local invalidation | Control after local invalidation |
| --- | --- | --- | --- | --- |
| immediate | No effect | No effect | No effect | Committed |
| delayed | Committed | Committed | No effect | Committed |

An offline signature remains useful for authentication. Session-aware authorization additionally depends on receiving, validating, and applying the logout. The callback and the administrator response can overlap the same probe interval. The event and request timestamps show the observed order. The interval between events is unsampled.

## immediate

Realm `duskline-oidc-backchannel-u4jlh3uicxcy3ddgpylc435rd4`. Status **complete**.

Master discovery at 2026-12-05T20:34:28.350472Z. Callback listener bound at 2026-12-05T20:34:28.592714Z. Fixture sessions and signing keys ready at 2026-12-05T20:34:29.778152Z.

Callback state `verified`. Callback attempts 1 and validation rejections 0. Replay result `duplicate_ignored`. Realm cleanup `deleted`.

Admin logout sent at 2026-12-05T20:34:29.840534Z. Reply HTTP 204 at 2026-12-05T20:34:29.856864Z.

Logout token fingerprint `68a884b5c2bd851ca14bffb0`. The relying party received it at 2026-12-05T20:34:29.851018Z and closed the `target` session at 2026-12-05T20:34:29.851018Z before replying HTTP 200.

Resource-server invalidation visible at 2026-12-05T20:34:29.851018Z, 0 ms after callback receipt. The configured simulated handoff delay was 0 ms.

| Subject | Resource run | Access fingerprint | Provider expiry | Session before | Session after |
| --- | --- | --- | --- | --- | --- |
| target | `oidc-backchannel-u4jlh3uicxcy3ddgpylc435rd4-target` | `194c89312228ecf32a270421` | 2026-12-05T20:36:29.000000Z | Original visible, 1 online at 2026-12-05T20:34:29.652809Z | Original absent, 0 online at 2026-12-05T20:34:29.896545Z |
| control | `oidc-backchannel-u4jlh3uicxcy3ddgpylc435rd4-control` | `ca5cf927af869d7a621dbec6` | 2026-12-05T20:36:29.000000Z | Original visible, 1 online at 2026-12-05T20:34:29.751189Z | Original visible, 1 online at 2026-12-05T20:34:29.903528Z |

| Checkpoint | Subject | Validation | Request started UTC | Decision recorded UTC | Access decision | Verified effect | Counter |
| --- | --- | --- | --- | --- | --- | --- | --- |
| before_logout | target | offline | 2026-12-05T20:34:29.813471Z | 2026-12-05T20:34:29.813471Z | allowed (`signature_and_claims_valid`) | Committed | 0 → 1 |
| before_logout | target | session_offline | 2026-12-05T20:34:29.824768Z | 2026-12-05T20:34:29.824768Z | allowed (`signature_and_local_session_valid`) | Committed | 0 → 1 |
| before_logout | target | introspection | 2026-12-05T20:34:29.826210Z | 2026-12-05T20:34:29.831994Z | allowed (`provider_active`) | Committed | 0 → 1 |
| before_logout | control | offline | 2026-12-05T20:34:29.833005Z | 2026-12-05T20:34:29.833509Z | allowed (`signature_and_claims_valid`) | Committed | 0 → 1 |
| before_logout | control | session_offline | 2026-12-05T20:34:29.834074Z | 2026-12-05T20:34:29.834074Z | allowed (`signature_and_local_session_valid`) | Committed | 0 → 1 |
| before_logout | control | introspection | 2026-12-05T20:34:29.834746Z | 2026-12-05T20:34:29.839921Z | allowed (`provider_active`) | Committed | 0 → 1 |
| after_callback_receipt | target | offline | 2026-12-05T20:34:29.851544Z | 2026-12-05T20:34:29.851544Z | allowed (`signature_and_claims_valid`) | Committed | 1 → 2 |
| after_callback_receipt | target | session_offline | 2026-12-05T20:34:29.852172Z | 2026-12-05T20:34:29.852172Z | denied (`local_session_invalidated`) | No effect | 1 → 1 |
| after_callback_receipt | control | offline | 2026-12-05T20:34:29.852731Z | 2026-12-05T20:34:29.852731Z | allowed (`signature_and_claims_valid`) | Committed | 1 → 2 |
| after_callback_receipt | control | session_offline | 2026-12-05T20:34:29.853330Z | 2026-12-05T20:34:29.853330Z | allowed (`signature_and_local_session_valid`) | Committed | 1 → 2 |
| after_admin_reply | target | offline | 2026-12-05T20:34:29.856864Z | 2026-12-05T20:34:29.856864Z | allowed (`signature_and_claims_valid`) | Committed | 2 → 3 |
| after_admin_reply | target | session_offline | 2026-12-05T20:34:29.858471Z | 2026-12-05T20:34:29.858471Z | denied (`local_session_invalidated`) | No effect | 1 → 1 |
| after_admin_reply | target | introspection | 2026-12-05T20:34:29.858994Z | 2026-12-05T20:34:29.864799Z | denied (`provider_inactive`) | No effect | 1 → 1 |
| after_admin_reply | control | offline | 2026-12-05T20:34:29.864799Z | 2026-12-05T20:34:29.865344Z | allowed (`signature_and_claims_valid`) | Committed | 2 → 3 |
| after_admin_reply | control | session_offline | 2026-12-05T20:34:29.866741Z | 2026-12-05T20:34:29.866741Z | allowed (`signature_and_local_session_valid`) | Committed | 2 → 3 |
| after_admin_reply | control | introspection | 2026-12-05T20:34:29.868658Z | 2026-12-05T20:34:29.873704Z | allowed (`provider_active`) | Committed | 1 → 2 |
| after_invalidation_visible | target | offline | 2026-12-05T20:34:29.876096Z | 2026-12-05T20:34:29.876096Z | allowed (`signature_and_claims_valid`) | Committed | 3 → 4 |
| after_invalidation_visible | target | session_offline | 2026-12-05T20:34:29.876874Z | 2026-12-05T20:34:29.876874Z | denied (`local_session_invalidated`) | No effect | 1 → 1 |
| after_invalidation_visible | target | introspection | 2026-12-05T20:34:29.877397Z | 2026-12-05T20:34:29.882180Z | denied (`provider_inactive`) | No effect | 1 → 1 |
| after_invalidation_visible | control | offline | 2026-12-05T20:34:29.882180Z | 2026-12-05T20:34:29.882692Z | allowed (`signature_and_claims_valid`) | Committed | 3 → 4 |
| after_invalidation_visible | control | session_offline | 2026-12-05T20:34:29.884065Z | 2026-12-05T20:34:29.884065Z | allowed (`signature_and_local_session_valid`) | Committed | 3 → 4 |
| after_invalidation_visible | control | introspection | 2026-12-05T20:34:29.885016Z | 2026-12-05T20:34:29.890439Z | allowed (`provider_active`) | Committed | 2 → 3 |


## delayed

Realm `duskline-oidc-backchannel-iebyoyq4cbjhsb3ihvb77xoedm`. Status **complete**.

Master discovery at 2026-12-05T20:34:30.252609Z. Callback listener bound at 2026-12-05T20:34:30.468941Z. Fixture sessions and signing keys ready at 2026-12-05T20:34:31.594998Z.

Callback state `verified`. Callback attempts 1 and validation rejections 0. Replay result `duplicate_ignored`. Realm cleanup `deleted`.

Admin logout sent at 2026-12-05T20:34:31.612706Z. Reply HTTP 204 at 2026-12-05T20:34:31.630616Z.

Logout token fingerprint `5d70e00f6d82608d75dfe340`. The relying party received it at 2026-12-05T20:34:31.624225Z and closed the `target` session at 2026-12-05T20:34:31.624225Z before replying HTTP 200.

Resource-server invalidation visible at 2026-12-05T20:34:32.125073Z, 500 ms after callback receipt. The configured simulated handoff delay was 500 ms.

| Subject | Resource run | Access fingerprint | Provider expiry | Session before | Session after |
| --- | --- | --- | --- | --- | --- |
| target | `oidc-backchannel-iebyoyq4cbjhsb3ihvb77xoedm-target` | `d80126526a21cf3225d9fc43` | 2026-12-05T20:36:31.000000Z | Original visible, 1 online at 2026-12-05T20:34:31.487746Z | Original absent, 0 online at 2026-12-05T20:34:32.148900Z |
| control | `oidc-backchannel-iebyoyq4cbjhsb3ihvb77xoedm-control` | `966fa48a128ee5ed001bbdf6` | 2026-12-05T20:36:31.000000Z | Original visible, 1 online at 2026-12-05T20:34:31.565277Z | Original visible, 1 online at 2026-12-05T20:34:32.156310Z |

| Checkpoint | Subject | Validation | Request started UTC | Decision recorded UTC | Access decision | Verified effect | Counter |
| --- | --- | --- | --- | --- | --- | --- | --- |
| before_logout | target | offline | 2026-12-05T20:34:31.595308Z | 2026-12-05T20:34:31.595308Z | allowed (`signature_and_claims_valid`) | Committed | 0 → 1 |
| before_logout | target | session_offline | 2026-12-05T20:34:31.596122Z | 2026-12-05T20:34:31.596122Z | allowed (`signature_and_local_session_valid`) | Committed | 0 → 1 |
| before_logout | target | introspection | 2026-12-05T20:34:31.596853Z | 2026-12-05T20:34:31.603591Z | allowed (`provider_active`) | Committed | 0 → 1 |
| before_logout | control | offline | 2026-12-05T20:34:31.604114Z | 2026-12-05T20:34:31.604114Z | allowed (`signature_and_claims_valid`) | Committed | 0 → 1 |
| before_logout | control | session_offline | 2026-12-05T20:34:31.605311Z | 2026-12-05T20:34:31.605311Z | allowed (`signature_and_local_session_valid`) | Committed | 0 → 1 |
| before_logout | control | introspection | 2026-12-05T20:34:31.606692Z | 2026-12-05T20:34:31.611709Z | allowed (`provider_active`) | Committed | 0 → 1 |
| after_callback_receipt | target | offline | 2026-12-05T20:34:31.626607Z | 2026-12-05T20:34:31.626607Z | allowed (`signature_and_claims_valid`) | Committed | 1 → 2 |
| after_callback_receipt | target | session_offline | 2026-12-05T20:34:31.627615Z | 2026-12-05T20:34:31.628615Z | allowed (`signature_and_local_session_valid`) | Committed | 1 → 2 |
| after_callback_receipt | control | offline | 2026-12-05T20:34:31.631615Z | 2026-12-05T20:34:31.631615Z | allowed (`signature_and_claims_valid`) | Committed | 1 → 2 |
| after_callback_receipt | control | session_offline | 2026-12-05T20:34:31.633543Z | 2026-12-05T20:34:31.633907Z | allowed (`signature_and_local_session_valid`) | Committed | 1 → 2 |
| after_admin_reply | target | offline | 2026-12-05T20:34:31.635153Z | 2026-12-05T20:34:31.637222Z | allowed (`signature_and_claims_valid`) | Committed | 2 → 3 |
| after_admin_reply | target | session_offline | 2026-12-05T20:34:31.639223Z | 2026-12-05T20:34:31.639223Z | allowed (`signature_and_local_session_valid`) | Committed | 2 → 3 |
| after_admin_reply | target | introspection | 2026-12-05T20:34:31.640224Z | 2026-12-05T20:34:31.647110Z | denied (`provider_inactive`) | No effect | 1 → 1 |
| after_admin_reply | control | offline | 2026-12-05T20:34:31.647748Z | 2026-12-05T20:34:31.647748Z | allowed (`signature_and_claims_valid`) | Committed | 2 → 3 |
| after_admin_reply | control | session_offline | 2026-12-05T20:34:31.649829Z | 2026-12-05T20:34:31.649829Z | allowed (`signature_and_local_session_valid`) | Committed | 2 → 3 |
| after_admin_reply | control | introspection | 2026-12-05T20:34:31.650888Z | 2026-12-05T20:34:31.657346Z | allowed (`provider_active`) | Committed | 1 → 2 |
| after_invalidation_visible | target | offline | 2026-12-05T20:34:32.125238Z | 2026-12-05T20:34:32.125238Z | allowed (`signature_and_claims_valid`) | Committed | 3 → 4 |
| after_invalidation_visible | target | session_offline | 2026-12-05T20:34:32.125968Z | 2026-12-05T20:34:32.126481Z | denied (`local_session_invalidated`) | No effect | 3 → 3 |
| after_invalidation_visible | target | introspection | 2026-12-05T20:34:32.126520Z | 2026-12-05T20:34:32.132033Z | denied (`provider_inactive`) | No effect | 1 → 1 |
| after_invalidation_visible | control | offline | 2026-12-05T20:34:32.132787Z | 2026-12-05T20:34:32.133320Z | allowed (`signature_and_claims_valid`) | Committed | 3 → 4 |
| after_invalidation_visible | control | session_offline | 2026-12-05T20:34:32.134868Z | 2026-12-05T20:34:32.135389Z | allowed (`signature_and_local_session_valid`) | Committed | 3 → 4 |
| after_invalidation_visible | control | introspection | 2026-12-05T20:34:32.136135Z | 2026-12-05T20:34:32.142135Z | allowed (`provider_active`) | Committed | 2 → 3 |

Coordinator timestamps use the process UTC clock. Receipt-to-visibility offsets use monotonic elapsed time. The JSON includes independent PostgreSQL statement timestamps and effect IDs. The receipt checkpoint samples local validation paths. Introspection there is unsampled because the provider transaction may still be running. Provider errors remain unavailable observations. These observations describe this single-instance setup and do not locate the provider’s exact logout instant.
