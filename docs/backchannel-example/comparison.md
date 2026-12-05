# Duskline · Keycloak back-channel logout

Provider pin `Keycloak 26.8.2`. Both variants use real signed callbacks and two independently authenticated subjects. The delayed variant holds the validated notification at the handoff from the relying party to the resource server.

| Variant | Target session-aware effect after admin reply | Target session-aware effect after callback receipt | Target session-aware effect after local invalidation | Control after local invalidation |
| --- | --- | --- | --- | --- |
| immediate | No effect | No effect | No effect | Committed |
| delayed | Committed | Committed | No effect | Committed |

An offline signature remains useful for authentication. Session-aware authorization additionally depends on receiving, validating, and applying the logout. The callback and the administrator response can overlap the same probe interval. The event and request timestamps show the observed order. The interval between events is unsampled.

## immediate

Realm `duskline-oidc-backchannel-nc4q2ku2lmfjukzqlln3wfu5ps`. Status **complete**.

Master discovery at 2026-12-05T20:45:49.081114Z. Callback listener bound at 2026-12-05T20:45:48.750352Z. Fixture sessions and signing keys ready at 2026-12-05T20:45:52.359680Z.

Callback state `verified`. Callback attempts 1 and validation rejections 0. Replay result `duplicate_ignored`. Realm cleanup `deleted`.

Admin logout sent at 2026-12-05T20:45:52.503628Z. Reply HTTP 204 at 2026-12-05T20:45:52.749530Z.

Logout token fingerprint `08b0138866007f52d1dfcd0f`. The relying party received it at 2026-12-05T20:45:52.648696Z and closed the `target` session at 2026-12-05T20:45:52.648696Z before replying HTTP 200.

Resource-server invalidation visible at 2026-12-05T20:45:52.648696Z, 0 ms after callback receipt. The configured simulated handoff delay was 0 ms.

| Subject | Resource run | Access fingerprint | Provider expiry | Session before | Session after |
| --- | --- | --- | --- | --- | --- |
| target | `oidc-backchannel-nc4q2ku2lmfjukzqlln3wfu5ps-target` | `cc30fe4a4d58e52ceee01df7` | 2026-12-05T20:47:52.000000Z | Original visible, 1 online at 2026-12-05T20:45:52.113946Z | Original absent, 0 online at 2026-12-05T20:45:52.836938Z |
| control | `oidc-backchannel-nc4q2ku2lmfjukzqlln3wfu5ps-control` | `ffe873d9c1e919f08b23822f` | 2026-12-05T20:47:52.000000Z | Original visible, 1 online at 2026-12-05T20:45:52.351378Z | Original visible, 1 online at 2026-12-05T20:45:52.849416Z |

| Checkpoint | Subject | Validation | Request started UTC | Decision recorded UTC | Access decision | Verified effect | Counter |
| --- | --- | --- | --- | --- | --- | --- | --- |
| before_logout | target | offline | 2026-12-05T20:45:52.447391Z | 2026-12-05T20:45:52.447391Z | allowed (`signature_and_claims_valid`) | Committed | 0 → 1 |
| before_logout | target | session_offline | 2026-12-05T20:45:52.452982Z | 2026-12-05T20:45:52.453486Z | allowed (`signature_and_local_session_valid`) | Committed | 0 → 1 |
| before_logout | target | introspection | 2026-12-05T20:45:52.458465Z | 2026-12-05T20:45:52.484971Z | allowed (`provider_active`) | Committed | 0 → 1 |
| before_logout | control | offline | 2026-12-05T20:45:52.487656Z | 2026-12-05T20:45:52.487656Z | allowed (`signature_and_claims_valid`) | Committed | 0 → 1 |
| before_logout | control | session_offline | 2026-12-05T20:45:52.490947Z | 2026-12-05T20:45:52.490947Z | allowed (`signature_and_local_session_valid`) | Committed | 0 → 1 |
| before_logout | control | introspection | 2026-12-05T20:45:52.492301Z | 2026-12-05T20:45:52.502863Z | allowed (`provider_active`) | Committed | 0 → 1 |
| after_callback_receipt | target | offline | 2026-12-05T20:45:52.649697Z | 2026-12-05T20:45:52.649697Z | allowed (`signature_and_claims_valid`) | Committed | 1 → 2 |
| after_callback_receipt | target | session_offline | 2026-12-05T20:45:52.656674Z | 2026-12-05T20:45:52.656674Z | denied (`local_session_invalidated`) | No effect | 1 → 1 |
| after_callback_receipt | control | offline | 2026-12-05T20:45:52.656674Z | 2026-12-05T20:45:52.657189Z | allowed (`signature_and_claims_valid`) | Committed | 1 → 2 |
| after_callback_receipt | control | session_offline | 2026-12-05T20:45:52.660768Z | 2026-12-05T20:45:52.661768Z | allowed (`signature_and_local_session_valid`) | Committed | 1 → 2 |
| after_admin_reply | target | offline | 2026-12-05T20:45:52.764042Z | 2026-12-05T20:45:52.765042Z | allowed (`signature_and_claims_valid`) | Committed | 2 → 3 |
| after_admin_reply | target | session_offline | 2026-12-05T20:45:52.768043Z | 2026-12-05T20:45:52.768043Z | denied (`local_session_invalidated`) | No effect | 1 → 1 |
| after_admin_reply | target | introspection | 2026-12-05T20:45:52.769042Z | 2026-12-05T20:45:52.779563Z | denied (`provider_inactive`) | No effect | 1 → 1 |
| after_admin_reply | control | offline | 2026-12-05T20:45:52.780110Z | 2026-12-05T20:45:52.780110Z | allowed (`signature_and_claims_valid`) | Committed | 2 → 3 |
| after_admin_reply | control | session_offline | 2026-12-05T20:45:52.780634Z | 2026-12-05T20:45:52.781146Z | allowed (`signature_and_local_session_valid`) | Committed | 2 → 3 |
| after_admin_reply | control | introspection | 2026-12-05T20:45:52.781828Z | 2026-12-05T20:45:52.790399Z | allowed (`provider_active`) | Committed | 1 → 2 |
| after_invalidation_visible | target | offline | 2026-12-05T20:45:52.791757Z | 2026-12-05T20:45:52.792264Z | allowed (`signature_and_claims_valid`) | Committed | 3 → 4 |
| after_invalidation_visible | target | session_offline | 2026-12-05T20:45:52.795270Z | 2026-12-05T20:45:52.795270Z | denied (`local_session_invalidated`) | No effect | 1 → 1 |
| after_invalidation_visible | target | introspection | 2026-12-05T20:45:52.795798Z | 2026-12-05T20:45:52.805980Z | denied (`provider_inactive`) | No effect | 1 → 1 |
| after_invalidation_visible | control | offline | 2026-12-05T20:45:52.808693Z | 2026-12-05T20:45:52.808693Z | allowed (`signature_and_claims_valid`) | Committed | 3 → 4 |
| after_invalidation_visible | control | session_offline | 2026-12-05T20:45:52.812467Z | 2026-12-05T20:45:52.812467Z | allowed (`signature_and_local_session_valid`) | Committed | 3 → 4 |
| after_invalidation_visible | control | introspection | 2026-12-05T20:45:52.815224Z | 2026-12-05T20:45:52.824092Z | allowed (`provider_active`) | Committed | 2 → 3 |


## delayed

Realm `duskline-oidc-backchannel-sabwlb223hdoe44qzrip7ykltr`. Status **complete**.

Master discovery at 2026-12-05T20:45:54.254538Z. Callback listener bound at 2026-12-05T20:45:48.750352Z. Fixture sessions and signing keys ready at 2026-12-05T20:45:56.016670Z.

Callback state `verified`. Callback attempts 1 and validation rejections 0. Replay result `duplicate_ignored`. Realm cleanup `deleted`.

Admin logout sent at 2026-12-05T20:45:56.092519Z. Reply HTTP 204 at 2026-12-05T20:45:56.115305Z.

Logout token fingerprint `560f933537fe6156133c1046`. The relying party received it at 2026-12-05T20:45:56.107495Z and closed the `target` session at 2026-12-05T20:45:56.107495Z before replying HTTP 200.

Resource-server invalidation visible at 2026-12-05T20:45:56.608568Z, 501 ms after callback receipt. The configured simulated handoff delay was 500 ms.

| Subject | Resource run | Access fingerprint | Provider expiry | Session before | Session after |
| --- | --- | --- | --- | --- | --- |
| target | `oidc-backchannel-sabwlb223hdoe44qzrip7ykltr-target` | `0b614915ff61a1f098d1b955` | 2026-12-05T20:47:55.000000Z | Original visible, 1 online at 2026-12-05T20:45:55.835831Z | Original absent, 0 online at 2026-12-05T20:45:56.760353Z |
| control | `oidc-backchannel-sabwlb223hdoe44qzrip7ykltr-control` | `939e3eadcf2ee26f32e5970f` | 2026-12-05T20:47:55.000000Z | Original visible, 1 online at 2026-12-05T20:45:55.997927Z | Original visible, 1 online at 2026-12-05T20:45:56.766882Z |

| Checkpoint | Subject | Validation | Request started UTC | Decision recorded UTC | Access decision | Verified effect | Counter |
| --- | --- | --- | --- | --- | --- | --- | --- |
| before_logout | target | offline | 2026-12-05T20:45:56.016670Z | 2026-12-05T20:45:56.016670Z | allowed (`signature_and_claims_valid`) | Committed | 0 → 1 |
| before_logout | target | session_offline | 2026-12-05T20:45:56.017669Z | 2026-12-05T20:45:56.017669Z | allowed (`signature_and_local_session_valid`) | Committed | 0 → 1 |
| before_logout | target | introspection | 2026-12-05T20:45:56.021110Z | 2026-12-05T20:45:56.029595Z | allowed (`provider_active`) | Committed | 0 → 1 |
| before_logout | control | offline | 2026-12-05T20:45:56.050334Z | 2026-12-05T20:45:56.050334Z | allowed (`signature_and_claims_valid`) | Committed | 0 → 1 |
| before_logout | control | session_offline | 2026-12-05T20:45:56.062235Z | 2026-12-05T20:45:56.062235Z | allowed (`signature_and_local_session_valid`) | Committed | 0 → 1 |
| before_logout | control | introspection | 2026-12-05T20:45:56.063342Z | 2026-12-05T20:45:56.076349Z | allowed (`provider_active`) | Committed | 0 → 1 |
| after_callback_receipt | target | offline | 2026-12-05T20:45:56.110686Z | 2026-12-05T20:45:56.110686Z | allowed (`signature_and_claims_valid`) | Committed | 1 → 2 |
| after_callback_receipt | target | session_offline | 2026-12-05T20:45:56.116674Z | 2026-12-05T20:45:56.117201Z | allowed (`signature_and_local_session_valid`) | Committed | 1 → 2 |
| after_callback_receipt | control | offline | 2026-12-05T20:45:56.126909Z | 2026-12-05T20:45:56.126909Z | allowed (`signature_and_claims_valid`) | Committed | 1 → 2 |
| after_callback_receipt | control | session_offline | 2026-12-05T20:45:56.144894Z | 2026-12-05T20:45:56.144894Z | allowed (`signature_and_local_session_valid`) | Committed | 1 → 2 |
| after_admin_reply | target | offline | 2026-12-05T20:45:56.152243Z | 2026-12-05T20:45:56.153278Z | allowed (`signature_and_claims_valid`) | Committed | 2 → 3 |
| after_admin_reply | target | session_offline | 2026-12-05T20:45:56.169485Z | 2026-12-05T20:45:56.170000Z | allowed (`signature_and_local_session_valid`) | Committed | 2 → 3 |
| after_admin_reply | target | introspection | 2026-12-05T20:45:56.186747Z | 2026-12-05T20:45:56.195832Z | denied (`provider_inactive`) | No effect | 1 → 1 |
| after_admin_reply | control | offline | 2026-12-05T20:45:56.196361Z | 2026-12-05T20:45:56.196361Z | allowed (`signature_and_claims_valid`) | Committed | 2 → 3 |
| after_admin_reply | control | session_offline | 2026-12-05T20:45:56.214228Z | 2026-12-05T20:45:56.214228Z | allowed (`signature_and_local_session_valid`) | Committed | 2 → 3 |
| after_admin_reply | control | introspection | 2026-12-05T20:45:56.224962Z | 2026-12-05T20:45:56.232808Z | allowed (`provider_active`) | Committed | 1 → 2 |
| after_invalidation_visible | target | offline | 2026-12-05T20:45:56.608568Z | 2026-12-05T20:45:56.608568Z | allowed (`signature_and_claims_valid`) | Committed | 3 → 4 |
| after_invalidation_visible | target | session_offline | 2026-12-05T20:45:56.616437Z | 2026-12-05T20:45:56.616437Z | denied (`local_session_invalidated`) | No effect | 3 → 3 |
| after_invalidation_visible | target | introspection | 2026-12-05T20:45:56.616958Z | 2026-12-05T20:45:56.622682Z | denied (`provider_inactive`) | No effect | 1 → 1 |
| after_invalidation_visible | control | offline | 2026-12-05T20:45:56.622682Z | 2026-12-05T20:45:56.623227Z | allowed (`signature_and_claims_valid`) | Committed | 3 → 4 |
| after_invalidation_visible | control | session_offline | 2026-12-05T20:45:56.656607Z | 2026-12-05T20:45:56.656607Z | allowed (`signature_and_local_session_valid`) | Committed | 3 → 4 |
| after_invalidation_visible | control | introspection | 2026-12-05T20:45:56.709119Z | 2026-12-05T20:45:56.714363Z | allowed (`provider_active`) | Committed | 2 → 3 |

Coordinator timestamps use the process UTC clock. Receipt-to-visibility offsets use monotonic elapsed time. The JSON includes independent PostgreSQL statement timestamps and effect IDs. The receipt checkpoint samples local validation paths. Introspection there is unsampled because the provider transaction may still be running. Provider errors remain unavailable observations. These observations describe this single-instance setup and do not locate the provider’s exact logout instant.
