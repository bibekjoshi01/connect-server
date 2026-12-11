# Connect Server

Connect Server is a voice-calling backend built with Go and PostgreSQL. It provides
REST APIs for accounts and authentication, WebSocket call signaling, an encrypted
voice relay and optional Firebase push notifications for incoming calls.

Accounts have a permanent ten-digit Connect ID (CIDN). The server manages login,
sessions and recovery codes. Voice is encrypted by the endpoints; the server
relays encrypted bytes without receiving audio keys or plaintext audio.

## Requirements

- Go **1.26.12**
- Python **3.10+** and Make
- PostgreSQL, installed and running

## Quick start

```bash
git clone https://github.com/bibekjoshi01/connect-server.git
cd connect-server
make env
```

Create a database once. Open `psql -d postgres` as a PostgreSQL administrator and run:

```sql
CREATE ROLE connect LOGIN;
\password connect
CREATE DATABASE connect_db OWNER connect;
\q
```

Edit `.env` with your database password (URL-encode any special characters):

```dotenv
APP_ENV=development
API_LISTEN_ADDR=127.0.0.1:8080
DATABASE_URL=postgres://connect:YOUR_URL_ENCODED_PASSWORD@127.0.0.1:5432/connect_db?sslmode=disable
```

Leave the `FCM_*` settings empty unless you need incoming-call push notifications.
All settings are listed in [.env.example](.env.example).

Apply migrations, then start:

```bash
make migrate
make run
```

The server listens at `http://127.0.0.1:8080`. Stop with `Ctrl+C`.
Apply migrations again after updates that add migrations.

- [Swagger UI](http://127.0.0.1:8080/docs) — explore the REST APIs (development only).
- [Health](http://127.0.0.1:8080/healthz) — process status.
- [Readiness](http://127.0.0.1:8080/readyz) — database and schema status.

Local development uses loopback HTTP. Remote access requires HTTPS; see
[deployment](docs/deploy.md) for Nginx/systemd and Firebase setup.

## Run with Docker

Use OrbStack, Linux Docker Engine, or Docker Desktop with host networking enabled.
Go, Python and a host PostgreSQL installation are not needed for this option.

Create `.env` from `.env.example` if it does not exist. Generate a password with
`openssl rand -hex 24` and set `POSTGRES_PASSWORD` in `.env` to that value.
Compose supplies the API's database URL automatically.

```bash
docker compose build api
docker compose run --rm api /app/connect-migrate up
docker compose up -d api
curl --fail http://127.0.0.1:8080/readyz
```

The migration command also starts PostgreSQL and waits for its health check.
PostgreSQL uses `127.0.0.1:55432` (override with `POSTGRES_PORT`); the API uses
`127.0.0.1:8080`. Stop any native API already using that port. Incoming push is
disabled in this local configuration.

```bash
docker compose logs -f api postgres       # Follow logs
docker compose exec postgres psql -U connect -d connect_db
docker compose down                      # Stop containers; retain database data
```

Database files persist in the `postgres_data` named volume. Do not use
`docker compose down -v` unless you intend to delete the database. The PostgreSQL
password initializes a new volume only; changing `.env` does not change the
password of an existing database. Migrations remain explicit after updates.

## Folders

```text
src/
  api/               Server entry point
  accounts/          Authentication, profiles, recovery and PostgreSQL
  signaling/         WebSocket call control and encrypted media relay
  push/              Firebase Cloud Messaging delivery
  config/            Environment settings
  database/          PostgreSQL connections
  migrate/           Migration command entry point
  migrations/        Embedded SQL migrations
  httpserver/        HTTP server, Swagger UI and health endpoints
  transport/         Unix sockets and trusted proxy headers
  observability/     Metrics and authentication events
contracts/           Canonical REST and signaling protocols
scripts/             Development and release helpers
tests/               Database and server integration tests
docs/                Development and deployment guides
infra/               coturn reference configuration
certs/               Local TLS certificates and keys (ignored by Git)
.build/              Generated binaries and release archives
```

## Commands

```bash
make help                 # List all commands
make run                  # Start the server using .env
make migrate              # Apply database migrations
make migrate ARGS=status  # Show migration status
make build                # Build API and migration binaries in .build/
make check                # Formatting, vet, unit tests and builds
make integration          # Requires a separate empty local connect_test database
make release              # Build a Linux deployment archive
```

See [development](docs/development.md) for testing and architecture details.
Keep `.env`, credentials and private keys out of version control.
