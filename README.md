# Xiaomi Heater Monitor

A single Go service that polls Xiaomi heaters through the Xiaomi Cloud API,
stores measurements in SQLite, and serves an authenticated dashboard, charts,
and logs.

The application is intentionally small:

- one Go binary
- one SQLite database
- one HTTP server
- two background goroutines: collector and log pruner
- no Home Assistant, MQTT, InfluxDB, Grafana, or external services

## What it does

- Authenticates to Xiaomi Cloud with `pass_token` + `user_id`.
- Discovers devices through the Xiaomi home/room APIs.
- Monitors only the supported heater model: `zhimi.heater.mc2a`.
- Polls every `COLLECTOR_INTERVAL`.
- Reads `is_on`, target temperature, and current temperature.
- Inserts one measurement per heater per successful poll.
- Serves a local dashboard with current state and historical charts.
- Serves a separate logs page with newest entries first.
- Requires one shared dashboard password.
- Stores everything durable in SQLite.

## Architecture

```text
cmd/monitor/main.go
  ├─ internal/config        env configuration
  ├─ internal/logging       slog -> stderr + SQLite
  ├─ internal/store         SQLite schema and queries
  ├─ internal/collector     polling goroutine
  ├─ internal/pruner        log retention goroutine
  ├─ internal/web           auth, HTML, JSON APIs, static assets
  └─ xiaomi                 Xiaomi cloud client
       └─ xiaomi/heater     heater model/properties
```

There are no package globals for services. `main` constructs the database,
logger, Xiaomi client, collector, pruner, and web server, then passes them to
each other.

All durable application state is in SQLite. The Xiaomi client keeps its current
tokens in memory, and auth state is exposed through
`Client.ReauthRequired()`; there is no duplicated auth flag in the database.

### Runtime goroutines

1. **Collector** — immediate poll, then one poll per interval. A credential
   update triggers an immediate refresh.
2. **Log pruner** — deletes logs older than `LOG_RETENTION`.
3. **HTTP server** — dashboard, APIs, settings, logs, health.

The process handles `SIGINT`/`SIGTERM`, shuts the HTTP server down with
`HTTP_SHUTDOWN_TIMEOUT`, and waits for the background workers.

## How a poll works

1. If `xiaomi.Client.ReauthRequired()` is true, update collector status and
   stop for this tick.
2. Discover devices when requested/needed.
3. Load heater devices from SQLite.
4. Call `heater.ReadStates(ctx, client, dids, heater.DefaultProps)`.
5. Insert one measurement per heater into `measurements`.
6. Update `collector_status`.

No change detection and no snapshots. The database receives one row per
heater per successful minute.

If a poll fails:

- no fake `off` or `0` measurement is written
- `collector_status.last_error` is updated
- `cloud_connected` becomes false
- the next tick retries

If Xiaomi rejects the passToken:

- `xiaomi.ErrReauthRequired` is returned
- the dashboard shows “Xiaomi authentication required”
- the settings page accepts a new `pass_token` + `user_id`

The short-lived service token is refreshed automatically by the client and the
request is retried once.

## Project layout

```text
cmd/
  monitor/main.go        application wiring
  xiaomi/main.go         standalone smoke-test CLI

internal/
  config/                caarlos0/env configuration
  credentials/           AES-256-GCM credential encryption
  logging/               slog fanout and SQLite log handler
  store/                 SQLite schema and queries
  collector/             polling and discovery
  control/               target-temperature hold policy
  pruner/                log retention
  web/
    auth.go              shared-password auth, session cookie, CSRF
    handlers.go          HTML pages and JSON APIs
    server.go            routes, middleware, templates
    templates/           embedded HTML templates
    static/              embedded CSS, JS, Chart.js

xiaomi/
  README.md              Xiaomi protocol/client details
  client.go              auth, signing, HTTP, device discovery
  heater/                heater model and readable properties
```

See `xiaomi/README.md` for the Xiaomi protocol details and how to add another
device model.

## Configuration

Configuration comes from environment variables and is parsed with
`github.com/caarlos0/env`. `cmd/monitor` also loads `.env` with
`github.com/joho/godotenv`; shell values take precedence.

### Required

```text
APP_PASSWORD_HASH     bcrypt hash of the dashboard password
SESSION_SECRET        at least 32 random characters
DB_ENCRYPTION_KEY     base64-encoded 32-byte AES key
```

### Optional

```text
APP_LISTEN_ADDR=:8080
APP_LOG_LEVEL=info

SESSION_TTL=720h
COOKIE_SECURE=true
LOGIN_MAX_ATTEMPTS=5
LOGIN_WINDOW=5m

DB_PATH=./data/heater.db
DB_BUSY_TIMEOUT=5s
DB_MAX_OPEN_CONNS=1

COLLECTOR_INTERVAL=60s
XIAOMI_TIMEOUT=30s

LOG_RETENTION=168h
LOG_PRUNE_INTERVAL=1h

HTTP_READ_HEADER_TIMEOUT=5s
HTTP_READ_TIMEOUT=15s
HTTP_WRITE_TIMEOUT=30s
HTTP_IDLE_TIMEOUT=60s
HTTP_SHUTDOWN_TIMEOUT=10s

TRUST_FORWARDED_FOR=false
REQUEST_ID_HEADER=X-Request-Id
```

`COOKIE_SECURE` defaults to `true`. Use HTTPS, or set it to `false` for local
HTTP development. Behind a reverse proxy, set `TRUST_FORWARDED_FOR=true` only
if the proxy strips/overwrites `X-Forwarded-For`.

## Generate `.env` secrets

```bash
# Dashboard password hash for APP_PASSWORD_HASH
go run ./cmd/monitor -hash-password 'your dashboard password'

# 32-character alphanumeric secret for SESSION_SECRET
openssl rand -base64 32 | tr -dc 'a-zA-Z0-9' | head -c 32; echo

# 32-byte base64 key for DB_ENCRYPTION_KEY
openssl rand -base64 32
```

Example `.env`:

```dotenv
APP_PASSWORD_HASH='$2a$10$...'
SESSION_SECRET=replace-with-generated-32-char-secret
DB_ENCRYPTION_KEY=replace-with-generated-base64-key
```

Values containing `$` must be single-quoted. Otherwise the dotenv loader tries
to expand them as variables. This applies especially to `APP_PASSWORD_HASH`,
because bcrypt hashes contain `$`.

Keep `DB_ENCRYPTION_KEY` as the base64 value; it must decode to exactly
32 bytes. Do not reuse `SESSION_SECRET` as an encryption key.

`.env`, `auth.json`, and `data/` are git-ignored.

## Run locally

```bash
cd miheatermonitor

go run ./cmd/monitor -hash-password 'your dashboard password'
# put the hash and generated secrets in .env

go run ./cmd/monitor
```

Open `http://localhost:8080`.

First use:

1. Sign in with the dashboard password.
2. Open **Settings**.
3. Paste `pass_token` and `user_id` from a logged-in
   `account.xiaomi.com` browser session.
4. Save. The service validates the credentials, discovers heaters, encrypts
   the values with AES-256-GCM, and starts collecting.

## Docker

Build:

```bash
cd miheatermonitor
docker build -t miheatermonitor .
```

Run:

```bash
docker run --rm \
  -p 3030:3030 \
  --env-file .env \
  -v $(pwd)/data:/data \
  miheatermonitor
```

## Database

SQLite is opened with WAL mode, foreign keys, and `DB_BUSY_TIMEOUT`.

Tables:

```text
xiaomi_credentials   id=1, encrypted_blob, updated_at
devices              did, name, model, home/room, online, updated_at
measurements         did, ts, available, is_on, target_temperature, current_temperature
collector_status     id=1, last_poll_at, last_success_at, last_error, cloud_connected
logs                 id, ts, level, message, attrs
```

- `xiaomi_credentials` contains only encrypted `{pass_token,user_id}`.
- Measurements are not pruned.
- Chart queries aggregate larger ranges at query time.

Backup:

```bash
# stop the container first
docker stop <container>
docker run --rm \
  -v heater-data:/data \
  -v "$PWD":/backup \
  alpine:3.24.4 \
  sh -c 'cp /data/heater.db /backup/heater.db'
```

Keep `DB_ENCRYPTION_KEY` with the backup if you need to recover the stored
Xiaomi credentials. If the key is lost, the application cannot decrypt the
credential row.

## Xiaomi credentials

The settings page accepts exactly:

```json
{
  "pass_token": "...",
  "user_id": "..."
}
```

The values are validated with a temporary Xiaomi client before saving. If
validation fails, the previous credentials are left untouched.

The stored credentials are encrypted with AES-256-GCM. The client:
- exchanges the passToken for `ssecurity` and `serviceToken`
- refreshes the service token automatically on an auth error
- reports `ErrReauthRequired` when the passToken itself is rejected
- detects the API region from `p_idc`

Heater properties:

```text
prop.2.1   is_on               boolean
prop.2.5   target_temperature  decimal
prop.4.7   current_temperature decimal
```

Values are read through `device/batchdevicedatas`, which preserves decimals.
`miotspec/prop/get` is not used for temperatures because it rounds them.

## Web app

Authentication is a single shared password:

- bcrypt hash from `APP_PASSWORD_HASH`
- signed session cookie (HMAC-SHA256)
- `HttpOnly`, `SameSite=Lax`, `Secure` when enabled
- CSRF token in authenticated forms
- login rate limiting by IP
- no registration and no user table

Dashboard:

- current heater cards
- global `6h / 24h / 7d / 30d` selector
- one chart per heater
- four chart series: Available, On, Target, Current
- Available and On use a right-hand 0/1 stepped axis
- temperatures use the left-hand °C axis, defaulting to 10–30 °C and expanding
  if a value falls outside that range
- status refresh every 30 seconds

Logs:

- separate `/logs` page
- newest first
- initial page loads the latest 200 entries
- browser polls `/api/logs?after=<id>` every 3 seconds
- HTTP request events come from `github.com/bancek/events/v2`
- log retention is enforced by the pruner

## Routes

```text
GET  /health
POST /login
POST /logout

GET  /                          dashboard
GET  /logs                      logs
GET  /settings/xiaomi           Xiaomi credentials form
POST /settings/xiaomi           validate, encrypt, save, refresh collector

GET  /api/heaters
GET  /api/heaters/{did}/history
GET  /api/system/status
GET  /api/logs?after=<id>
GET  /static/*
```

Unauthenticated HTML GETs render the password form in place.
Unauthenticated API requests return `401`.

## Security notes

- `pass_token` is equivalent to the Xiaomi account password.
- Credentials are encrypted at rest and are never shown after saving.
- Tokens, session IDs, and credential values are never logged.
- Use HTTPS in production.
- Bind the container to localhost and put a TLS reverse proxy in front.
- Rotate `SESSION_SECRET` to invalidate all sessions.
- Change `APP_PASSWORD_HASH` and restart to change the dashboard password.
  Existing session cookies remain valid until expiry or until
  `SESSION_SECRET` is rotated.
- Logs contain HTTP metadata such as method, path, status, duration, IP, and
  user agent; they do not contain request bodies.

## Development

```bash
go test -count=1 ./...
go vet ./...
```

Useful commands:

```bash
# Generate a dashboard password hash
go run ./cmd/monitor -hash-password 'password'

# Standalone Xiaomi smoke test
go run ./cmd/xiaomi -auth auth.json -devices -data

# Write to one heater; -did is always required
go run ./cmd/xiaomi -auth auth.json -did <did> -off
go run ./cmd/xiaomi -auth auth.json -did <did> -on
go run ./cmd/xiaomi -auth auth.json -did <did> -target 21
go run ./cmd/xiaomi -auth auth.json -did <did> -on -target 22

# Hold a target by raising the target when the room gets cold
go run ./cmd/xiaomi -auth auth.json -did <did> -hold 20
```

The hold loop keeps the heater on and only changes the target:

```text
room < 19.5  -> target 22
room >= 21   -> target 20
```

Offsets are configurable with `-hold-low`, `-hold-boost`, and `-hold-high`;
`-hold-interval` defaults to `30s`. It stops on Ctrl-C. The policy lives in
`internal/control` so the same logic can also run inside the service.

Writes always read the resulting state back, because the cloud can acknowledge
a write without applying it. The CLI prints `accepted` immediately, then polls
until the device reports the new state (`-wait`, default `15s`; `-wait=0`
disables waiting).

The standalone CLI uses `auth.json` with only `pass_token` and `user_id`.
The web service uses the settings page and SQLite instead.

## Troubleshooting

**Login keeps returning to the form**
- If using plain HTTP, set `COOKIE_SECURE=false`.
- Otherwise access the app through HTTPS.

**Xiaomi authentication required**
- The passToken is missing, expired, or rejected.
- Open Settings and paste fresh `pass_token` + `user_id`.

**No heaters discovered**
- Check `/logs` for Xiaomi errors.
- Only `zhimi.heater.mc2a` is supported by the heater package.
- Verify the account has heaters visible in Mi Home.

**Cloud disconnected**
- Check the last error on the dashboard or `/api/system/status`.
- The collector retries on the next tick.

**Wrong password after editing `.env`**
- Regenerate `APP_PASSWORD_HASH` and restart.
- Remember to single-quote the bcrypt hash in `.env`.

## Current scope

- The web service is read-only. The standalone CLI can set power and target
  temperature; closed-loop control and schedules are not implemented yet.
- Only the `zhimi.heater.mc2a` model.
- One shared dashboard password, no multi-user accounts.
- Measurement history is kept indefinitely.

## License

Released under the [MIT License](LICENSE).

Copyright © 2026 Luka Zakrajšek.
