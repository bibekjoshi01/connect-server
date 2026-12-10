# Connect Server

Connect Server is a voice-calling backend built with Go and PostgreSQL. It provides
REST APIs for accounts and authentication, WebSocket call signaling, an encrypted
voice relay and optional Firebase push notifications for incoming calls.

Accounts have a permanent ten-digit Connect ID (CIDN). The server manages login,
sessions and recovery codes. Voice is encrypted by the endpoints; the server
relays encrypted bytes without receiving audio keys or plaintext audio.

## Requirements

- Go **1.26.11**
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
