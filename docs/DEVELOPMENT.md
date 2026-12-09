# Development and deployment

Run all commands from the repository root, not from `docs/`.
This guide owns build, configuration, deployment, and test procedures.
See the [project overview](../README.md), [architecture and API reference](./LLM_WIKI.md), and [release history](./CHANGELOG.md).

## Navigation

- [Security invariants](#security-invariants)
- [Container deployment](#run-with-docker)
- [Self-signed HTTPS deployment](#run-docker-compose-with-self-signed-https)
- [Native development](#run-go-binary-directly)
- [Configuration](#configuration)
- [Tests](#how-to-reproduce-tests)

## Security invariants

These are baked in and not negotiable without changing what this is:

- **Local resources only.** All JS/CSS/fonts are served from `/static`. No
  CDN, no external URLs in rendered output.
- **Server never decrypts.** Password-protected shares stay encrypted at rest;
  only the browser decrypts them. A blank password stores a plain ZIP.
- **Encrypted downloads require POST and a password hash.** The server compares
  the canonical SHA-256 value against its separate verifier. Plain ZIPs use GET
  and are readable by anyone with the share link, even when unlisted.
- **Download responses have no artificial delay.**
  More than 10 failed password requests from one IP in one minute create a
  persistent 24-hour ban with random `-3600..18000` second jitter.
- **Every upload is zip-backed**, even a single file.
- **CSRF on browser-session mutations.** Stateless API calls cannot gain admin
  policy without a matching session-bound token.
- **Private ≠ encrypted.** Private means unlisted; the private key only
  discovers/lists private shares, it is not the encryption password.
- **Anonymous errors are generic.** Cap/disk failures never leak internal
  state to anonymous users.

Do not run an encrypted-only release against a store containing new plain ZIP
shares: its legacy cleanup treats those shares as unprotected and deletes them.

## Quick start

### Run with Docker

Use a configured `.env` file based on [`.env.example`](../.env.example), with
`ADMIN_PASSWORD` set for production. `APP_SECRET` is an optional override;
otherwise production startup generates a 256-bit secret once and stores it in
`DB_PATH.secret` (mode `0600`), beside the database on the persistent volume.
Keep that file with database backups and preserve it across restarts. Invalid,
inaccessible, or group/world-accessible key files stop startup instead of
silently rotating the key. Explicit `APP_SECRET` values always take precedence.

The default image omits the public API. To build an API-enabled image locally,
use `docker build --build-arg GO_BUILD_TAGS=api -t shareserver-api .`.
This is a compile-time choice, not a runtime environment setting.

The publish workflow builds both variants in parallel from the same revision and
installed version: `ghcr.io/parksnoopy/shareserver:vX.Y.Z` without the API, and
`ghcr.io/parksnoopy/shareserver:vX.Y.Z-api` with `GO_BUILD_TAGS=api`. The existing
`latest` tag continues to select the standard image; the old-UI workflow is
unchanged.

```sh
docker run --detach \
  --name shareserver \
  --restart unless-stopped \
  --env-file .env \
  --env DEBUG=false \
  --env ANUBIS_DIFFICULTY=4 \
  --env ANUBIS_USE_REMOTE_ADDRESS=false \
  --env DB_PATH=/app/data/shareserver.db \
  --env BLOB_DIR=/app/data/blobs \
  --publish 8080:8080 \
  --mount type=volume,source=shareserver-data,target=/app/data \
  ghcr.io/parksnoopy/shareserver:latest
```

The named volume persists the SQLite database and uploaded blobs. The image runs
as the non-root `shareserver` account (UID `100`, GID `101`). If you bind-mount
`/app/data`, make sure that account can write to it. The entrypoint preserves
configured secrets and supervises both processes:

```text
TLS proxy -> Anubis :8080 -> Shareserver 127.0.0.1:8081
```

The image bundles Anubis `v1.28.2`. In an API-enabled build its
[policy](../anubis-policy.yaml) bypasses only nonempty `/api/` subpaths, such as
`/api/v0/upload`. `/api/` itself,
all browser/admin pages, static assets, and unknown non-API routes require a
successful proof-of-work challenge, regardless of user agent. Anubis serves its
own challenge assets and verification endpoints without that challenge so clients
can complete it. Passing the challenge issues a cookie; it does not replace
Shareserver authentication, CSRF, HTTPS checks, body limits, or IP bans.
Without the `api` build tag, the launcher selects
[`anubis-policy-no-api.yaml`](../anubis-policy-no-api.yaml): `/api/` remains a
challenged browser landing page with an extinct-resident illustration, while
machine endpoints reach the backend's unconditional `404`. Browser
operations use `/upload` and `/s/{uuid}/download` with normal challenge coverage,
browser sessions, and CSRF protection for POSTs. Health probes use `/`, not an
optional API route.
Anubis responses to requests without an auth cookie must not clear that cookie, because a delayed or replayed favicon response can otherwise revoke a newly solved challenge and cause CSS/JavaScript requests to receive challenge HTML.
The bundled release includes the [upstream correction](https://github.com/TecharoHQ/anubis/pull/1828) without exempting application assets from proof-of-work.

The image rebuilds Anubis from the checksum-verified `v1.28.2` vendored source
archive with the small client patch in [`container/anubis`](../container/anubis).
It retains upstream workers, WASM, proof validation, and client-IP binding. The
`1.28.2-shareserver-recovery1` asset version prevents reuse of the old client.
After a calculation failure, the client offers Retry, waits for connectivity and
a successful uncached origin probe, then reloads the original URL to obtain a
fresh challenge (including after an IP change). Query strings and fragments are
preserved. Automatic reloads are capped at three per tab until a solution succeeds
or the user chooses Retry; blocked session storage allows manual retry only.
Origin probes back off to 30 seconds and have a 10-second request timeout.
The build stage additionally requires Go 1.27, Node.js/npm, and the upstream
locked frontend dependencies; none of those tools enter the runtime image.

`ANUBIS_DIFFICULTY` controls the fast SHA-256 challenge (default `4`, integer
`1..64`; larger values rapidly increase client work). The backend is fixed to
loopback port `8081` in the container even if `.env` contains an old `ADDR`.
Only port `8080` is exposed; Anubis health/metrics stay on `127.0.0.1:9090`.
Either process exiting stops the pair. The launcher derives a separate Anubis
signing seed from `APP_SECRET`, so solved cookies survive restarts while the
application secret remains unchanged. Explicit Anubis signing-key settings are
preserved. Explicit `HS512_SECRET` overrides must contain at least 64 bytes, as required by Anubis; the default derived Ed25519 seed is unaffected.
In-progress challenges remain in memory and must be retried after a
restart; multiple replicas need sticky routing or a shared challenge store.

The command above selects trusted-proxy mode. Restrict access to port `8080`
to the HTTPS proxy, which must replace incoming `X-Forwarded-For`, `X-Real-IP`,
and `X-Forwarded-Proto` headers with verified values. Without a trusted proxy,
use `ANUBIS_USE_REMOTE_ADDRESS=true`: the socket supplies
the client IP and Shareserver ignores forwarded HTTPS/IP claims. API operations
then reject plain HTTP, including spoofed `X-Forwarded-Proto: https` requests.
When this setting is empty/unset, the image selects forwarded-client-IP mode on
Railway (`RAILWAY_ENVIRONMENT_ID` present), socket-IP mode elsewhere. This avoids
binding a Railway browser's cookie to a changing ingress proxy address. Explicit
`true`/`false` always wins; existing Railway deployments with an explicit `true`
must clear it or set `false`. Railway supplies the verified `X-Real-IP` header.
Do not override the entrypoint with `/app/shareserver`; that bypasses Anubis.

### Run Docker Compose with self-signed HTTPS

The [Compose deployment](../deploy/docker-compose.yaml) uses the same production
`.env` configuration as above. Run the commands below from the repository root.
It publishes only HTTPS on port 8443; the
[Caddy proxy](../deploy/Caddyfile) shares the app's network namespace so the HTTP
gateway remains on loopback and forwarded HTTPS/client-IP headers are trusted.
It routes through Anubis on port `8080`, never directly to Shareserver on `8081`.
Docker Compose 2.17+, Bash, OpenSSL, and curl are required.

Run the [interactive deployment script](../deploy/deploy.sh) to choose the
certificate domain/IP, published HTTPS port (default 8443), and certificate
lifetime (default 365 days):

```sh
bash deploy/deploy.sh
```

The script requires the configured application `.env`, asks before applying
settings or replacing an existing certificate, and saves only public deployment
settings in the ignored `deploy/.env`. It preserves application credentials and
stored data, recreates the Compose containers to apply port/certificate changes,
and verifies HTTPS using the selected certificate before reporting success.
To prepare certificates/settings without Docker, use `--prepare-only`.
Subsequent manual Compose commands should load both environment files:

```sh
docker compose --env-file .env --env-file deploy/.env \
  -f deploy/docker-compose.yaml up -d
```

Alternatively, prepare everything manually. Generate a self-signed P-521
certificate for the hostname clients will use
(`localhost` below; replace it with your deployment hostname):

```sh
umask 077
mkdir -p data/tls
TLS_HOST=localhost
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:secp521r1 \
  -sha512 -nodes -days 365 \
  -subj "/CN=${TLS_HOST}" \
  -addext "subjectAltName=DNS:${TLS_HOST},IP:127.0.0.1,IP:::1" \
  -addext "basicConstraints=critical,CA:FALSE" \
  -addext "keyUsage=critical,digitalSignature" \
  -addext "extendedKeyUsage=serverAuth" \
  -keyout data/tls/server.key \
  -out data/tls/server.crt

export HTTPS_UID="$(id -u)" HTTPS_GID="$(id -g)"
docker compose --env-file .env -f deploy/docker-compose.yaml up -d
curl -fsSL --cacert data/tls/server.crt "https://${TLS_HOST}:${HTTPS_PORT:-8443}/"
```

Use `IP:<address>` in the certificate's Subject Alternative Name if clients
connect by a non-loopback IP address. Keep the private key private; the proxy
runs with the certificate owner's UID/GID and mounts certificates read-only.
Export `HTTPS_UID` and `HTTPS_GID` as shown for every Compose invocation, or
persist their values in `.env`.
Trust the certificate explicitly on each client: a self-signed certificate
encrypts traffic but is not automatically trusted by browsers. Do not disable
certificate verification as a deployment solution.

Set `HTTPS_PORT` to change the published port. Database and blobs persist in a
named volume, and certificates persist under the ignored `data/tls` directory.
For script-managed deployments, rerun `bash deploy/deploy.sh` and confirm
certificate replacement before expiry; saved port/hostname defaults are retained.
For manual deployments, regenerate the certificate and run
`docker compose --env-file .env -f deploy/docker-compose.yaml restart https`;
distribute the new certificate to clients and
preserve `APP_SECRET` and the data volume.

### Run Go binary directly

When changing the village drawing code or its translated labels, regenerate the checked-in artwork with `bun web/generate-village.mjs`.
The server renders the saved SVGs in the initial HTML and serves the saved frame stylesheet, so production does not need Bun or browser-side drawing code.

Upload and download progress use saved plaintext/encrypted journey drawings. Dots, flag, car,
lettering, and dashed road segments use the same seeded freehand primitives;
the road is wobbled before its dash pattern is applied. Car translation follows
phase completion and reported transfer bytes. Uploads reach the flag only after
server confirmation; downloads reach it after decryption (when needed) and
extraction. ZIP/cryptographic processing rocks in place instead of inventing byte
progress. In `web/static/css/app.css`, `--journey-shake-interval` defaults to
`0.5s` per tilt (`1s` per loop), independent of byte callbacks. Reduced-motion
preferences disable rocking and translation transitions.

Needs the Go toolchain declared in [the module](../go.mod) and a C toolchain
for cgo (`go-sqlite3`). Bun is needed for the client test suite, not server runtime.

```sh
# 1. build
go build -o shareserver ./cmd/shareserver

# 2. configure (copy and edit)
cp .env.example .env   # then set ADMIN_PASSWORD and any explicit overrides
mkdir -p data/blobs    # directory for DB_PATH and BLOB_DIR

# 3. run
./shareserver
# -> listening on 127.0.0.1:8081 (or ADDR from .env)
```

Show installed version without starting the server:

```sh
./shareserver --version
```

For local play you can skip `.env`: with `DEBUG=1` an ephemeral `APP_SECRET`
is generated and a default admin is created. Do **not** run `DEBUG=1` in
production — it logs a warning and uses a throwaway secret.

## Configuration

The [configuration loader](../internal/config/config.go) reads environment
variables and an optional local `.env` file; real environment variables win.
The table below corresponds to the [environment example](../.env.example):

| Var | Example/default | Purpose |
| --- | --- | --- |
| `DEBUG` | `true` | `1`/`true` allows an ephemeral secret + default admin; `0`/`false` requires `ADMIN_PASSWORD` and persists a missing application secret |
| `ADDR` | `127.0.0.1:8081` | native backend listen address; container startup fixes it to this loopback address |
| `ANUBIS_DIFFICULTY` | `4` | container proof-of-work difficulty, integer `1..64` |
| `ANUBIS_BIND` | `0.0.0.0:8080` | container gateway listener; Compose uses `127.0.0.1:8080` |
| `ANUBIS_USE_REMOTE_ADDRESS` | automatic | unset/empty selects `false` on Railway, `true` elsewhere; explicit `true` uses socket IP, `false` trusts a restricted TLS proxy; Compose sets `false` |
| `DB_PATH` | `data/shareserver.db` | SQLite path |
| `BLOB_DIR` | `data/blobs` | where uploaded blobs are stored |
| `APP_SECRET` | unset | Optional HMAC key override; production generates/reuses `DB_PATH.secret` when empty |
| `ADMIN_USER` | commented out | initial admin username |
| `ADMIN_PASSWORD` | commented out | initial admin password; accepted only from runtime configuration |
| `MAX_UPLOAD_BYTES` | `314572800` | per-blob upload limit |
| `STORAGE_CAP_BYTES` | `419430400` | global stored-blob cap |
| `TRUST_PROXY_HEADERS` | `true` | trust `X-Forwarded-For`/`X-Real-IP`/`X-Forwarded-Proto` from a verified local or Railway proxy |
| `TZ` | `Asia/Shanghai` | timezone for purge scheduling and display |

The `ANUBIS_*` variables are read by the container entrypoint from its process
environment (Docker `--env-file` or Compose), not by the Go dotenv loader.
Native binary execution does not start Anubis. The entrypoint derives
`TRUST_PROXY_HEADERS` from `ANUBIS_USE_REMOTE_ADDRESS`; do not use the native
proxy-trust variable to select container gateway mode.

The browser derives the admin authorization value before login submission;
plaintext `ADMIN_PASSWORD` remains accepted only from runtime configuration.

## How to reproduce (tests)

Tests are split by runtime; no shell test runner is required.

```sh
go test ./...
go test -tags api ./...
bun test
```

For the native integration of the container supervisor/policy, provide absolute
paths to a built Shareserver binary and the Anubis `v1.28.2` executable:

```sh
ANUBIS_BINARY=/absolute/path/to/anubis \
SHARESERVER_BINARY=/absolute/path/to/shareserver \
  go test ./internal/test -run '^TestContainerGateway$' -count=1
```

This opt-in test owns ports `8080`, `8081`, and `9090`. It checks challenge
coverage, API bypass, difficulty, a solved proof-of-work/cookie flow with late anonymous-response replay, proxy
security, and supervisor shutdown with real processes. It is not an image-build
test; container-engine build/start verification is a separate deployment gate.
To exercise the API-enabled gateway, build the supplied binary with `-tags api`
and also add `-tags api` to the gateway test command. Keep the binary and test
build tags aligned; the default run verifies that disabled API paths return 404.

This runs:

1. **`go test ./...`** — unit and route-level [server tests](../internal/test/) for
   Ent-backed metadata, uploads, sessions, expiry/404 pages, password-gated
   payload downloads, API rate limits, localization, and storage reconciliation.
2. **`bun test`** — [client-side tests](../web/test/) for Progress state,
   text normalization, encryption metadata bounds, and mobile-safe download
   filenames.

Storage integrity keeps the blob directory and database in sync: archive and
admin pages reconcile both sides before rendering, a missing blob removes its
database row, and a stored file with no database row is deleted from disk.
Admins can select multiple Shares and remove each selected pair in one action.
