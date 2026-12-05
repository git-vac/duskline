# Local Keycloak user logout

This experiment compares offline JWT validation and live introspection for one original Keycloak 26.8.2 access token. Each allowed probe increments a synthetic PostgreSQL counter. In the measured run, both paths allowed the baseline probe. All four later offline probes committed and all four introspection probes returned HTTP 200 with `active:false`, with no additional effects on that counter. [Measured timeline](oidc-example/comparison.md) · [JSON evidence](oidc-example/comparison.json)

## Run with Compose

From the repository root, generate a throwaway bootstrap password in the shell that will run Compose.

```sh
export DUSKLINE_KEYCLOAK_ADMIN_PASSWORD=$(openssl rand -hex 24)
```

In PowerShell, use `$env:DUSKLINE_KEYCLOAK_ADMIN_PASSWORD = [guid]::NewGuid().ToString('N')`.

```sh
docker compose --profile oidc up -d db keycloak
docker compose build oidc
docker compose run --rm oidc experiment --scenario oidc --out /results/oidc-first
docker compose run --rm oidc experiment --scenario oidc --out /results/oidc-second
docker compose run --rm oidc inspect --run RUN_ID
docker compose --profile oidc down --volumes
```

Use a `run_id` from either JSON report. `inspect` reads the stored counters and effect IDs from PostgreSQL, including after the disposable Keycloak realm has been removed. Teardown removes the local Compose services and the database volume. The exported `results/` files remain available. Clear the shell’s disposable password after teardown.

The optional Compose profile uses an image pinned by tag and digest. Its services communicate on the Compose network with no published ports. The experiment accepts that Keycloak origin or a loopback IP for a native run. The bootstrap admin and the direct grant serve only to prepare the synthetic realm. The session client and confidential introspection client have separate generated secrets. The session client maps the introspection client into the access token audience, which is required for Keycloak’s introspection audience check. The tool verifies master discovery, the admin-reported provider version, and fixture discovery and signing keys before sampling. The CLI bounds startup to 90 seconds and individual HTTP calls to 3 seconds. [Keycloak OIDC endpoints](https://www.keycloak.org/securing-apps/oidc-layers) · [Keycloak audience validation](https://www.keycloak.org/docs/26.8.2/upgrading/index.html#token-introspection-now-validates-audience-claim)

## What the controls show

| State | Before logout | Observed after logout |
| --- | --- | --- |
| Signed access token, offline | Accepted and effect committed | Same token accepted at each probe, with four further effects |
| Signed access token, introspection | HTTP 200 `active:true` and effect committed | HTTP 200 `active:false` at each probe, with the baseline effect still the only one |
| Original refresh token | Refresh grant issued an access token | Refresh grant returned HTTP 400 `invalid_grant` |
| Original online user session | Original session visible in admin session listing | Original session absent in admin session listing |

The supported action was `POST /admin/realms/{realm}/users/{user-id}/logout`. The admin API documents it as removing the selected user’s sessions and notifying applicable clients. The coordinator records the HTTP 204 reply as the sampling reference. Keycloak documents session logout and token revocation policies as separate operations. In this experiment, the offline verifier continues to use the realm’s preloaded JWKS and validates RS256, issuer, audience, subject, token type, authorized party, and time claims on every call. Introspection authorizes only an active response with matching resource claims. Transport errors, authentication errors, and malformed responses are unavailable outcomes. [Keycloak Admin REST API](https://www.keycloak.org/docs-api/26.8.2/rest-api/index.html) · [Keycloak session administration](https://www.keycloak.org/docs/26.8.2/server_admin/index.html#_user-sessions)

The refresh grant uses the same original online refresh token before and after logout. The fixture disables rotation and requests `openid`, leaving out `offline_access`. Any access token created by a refresh is discarded. The access probes always use the original access token. Exports contain only truncated SHA-256 fingerprints, the access token’s issue and expiry times, statuses, and synthetic database state. [Keycloak refresh tokens and rotation](https://www.keycloak.org/docs/26.8.2/server_admin/index.html#_refresh_token_rotation)

## Clock and scope of the measurement

The coordinator plans four pairs at 0, 500, 1000, and 1500 ms after the admin reply, with an eight-second monotonic sampling budget. Both actual request offsets and UTC request and decision times are recorded. The pairs are sequential and can start later than planned. The JWT’s `iat` and `exp` originate from Keycloak. PostgreSQL supplies UTC-converted statement times for the independent read of counters and effect IDs after each request. Completed runs require the decisions to be recorded before natural access-token expiry.

The result reports what the original token and session did during this bounded window on one local provider version. The first inactive response is evidence that Keycloak had reported denial by that response time. Behavior between the admin reply and that first check is unsampled. Longer runs, cluster propagation, other logout flows, and other providers have separate measurement conditions.

## Native verification

The published sample uses the official Keycloak 26.8.2 Windows distribution, OpenJDK 21, Go 1.26.11, and local PostgreSQL 17.12. Keycloak listened only on `127.0.0.1:55880`, with a generated bootstrap password and `--hostname=http://127.0.0.1:55880`. The Compose workflow runs the pinned container twice and inspects both resulting resources.

```powershell
$env:DUSKLINE_DATABASE_URL = 'postgres://duskline@127.0.0.1:55439/postgres?sslmode=disable'
$env:DUSKLINE_TEST_DATABASE_URL = $env:DUSKLINE_DATABASE_URL
$env:DUSKLINE_KEYCLOAK_URL = 'http://127.0.0.1:55880'
$env:DUSKLINE_KEYCLOAK_ADMIN_USERNAME = 'lab-admin'
go build -trimpath -o duskline.exe ./cmd/duskline
.\duskline.exe init
.\duskline.exe experiment --scenario oidc --out docs/oidc-example
.\duskline.exe experiment --scenario oidc --out results/oidc-second
foreach ($dir in @('docs/oidc-example', 'results/oidc-second')) {
    $report = Get-Content -Raw -LiteralPath "$dir/comparison.json" | ConvertFrom-Json
    .\duskline.exe inspect --run $report.run_id
}
go test -count=1 -v ./...
go vet ./...
```
