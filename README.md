# Connect Server

Install Go 1.26.11, Python 3.10+, Make and PostgreSQL. Start PostgreSQL manually.

From the repository root:

```bash
make env
```

Edit `.env` using [.env.example](.env.example) as the reference:

Keep those files in `certs/`; only `.gitkeep` is tracked. HTTPS clients must trust
the certificate's CA and matching hostname/IP. Production and remote PostgreSQL
connections require verified TLS (`sslmode=verify-full`); local development may
use `sslmode=disable`.

## Run

Apply migrations before the first run and after adding migrations:

```bash
make migrate
make run
```

In development, open `http://127.0.0.1:8080/healthz` (adjust for your configured
address).

In development, open [Swagger UI](http://127.0.0.1:8080/docs) to explore and try
the account and operational APIs.

## Commands

```bash
make help                 # List all commands
make run                  # Start the API using .env
make migrate              # Apply migrations
make migrate ARGS=status  # Show migration status
make build                # Build executables in .build/
make release              # Build a Linux deployment archive for Nginx/systemd
make check                # Formatting, vet, unit tests and builds
make format               # Format Go code
make integration          # Requires an empty local connect_test database
make security             # Dependency scan; requires network access
```

## Development

- `src/`: API and migration entry points, accounts, database, configuration and HTTP code.
- `scripts/`: environment loader and its tests.
- `tests/`: PostgreSQL and HTTP/HTTPS integration tests.
- `contracts/`: canonical OpenAPI definitions shared with the client team.
- `infra/`: reference configuration for future services.
