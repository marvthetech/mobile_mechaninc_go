# Raleigh Mobile Auto Repair in Go

Go serves the homepage, request form, static assets and JSON API from one binary. The browser uses HTML, CSS and vanilla JavaScript. The included CSS is the compiled stylesheet from the existing site, so it carries forward the navy and gold palette, sticky header, current typography and responsive layout without a frontend build step.

To put the site on a live server, follow [GO_LIVE.md](GO_LIVE.md).

## Run with Docker Compose

From this folder, generate local database credentials once. Preserve `.env` with its matching database volume.

```sh
umask 077
(set -C
  owner_password=$(openssl rand -hex 32) &&
  web_password=$(openssl rand -hex 32) &&
  {
    printf 'REPAIR_OWNER_PASSWORD=%s\n' "$owner_password"
    printf 'REPAIR_WEB_PASSWORD=%s\n' "$web_password"
    sed '/^REPAIR_.*_PASSWORD=/d' .env.example
  } > .env
)
```

Before starting, edit `.env` and set `BUSINESS_PHONE` and `BUSINESS_EMAIL`. Then either fill in the `SMTP_*` values, or set `NOTIFICATIONS=off` for local development. The site refuses to start when these are missing.

```sh
docker compose up --build -d
docker compose ps -a
```

Open [the request form](http://localhost:3001/request). The migration task exits successfully before the app starts. The new database uses its own named volume. To reuse an existing database, point the migration command to its owner connection and keep the web account limited to reading and inserting repair requests. Use a PostgreSQL URL without Prisma-only query options such as `schema=public`.

## Run with Go and PostgreSQL

Set `DATABASE_URL` to a PostgreSQL connection. Use an owner connection for `go run . migrate`. For `go run .`, use a web connection with schema usage and SELECT and INSERT on `public.repair_requests`. The server listens on `127.0.0.1:3000` by default. Set `HTTP_ADDR` to change it. `BUSINESS_PHONE`, `BUSINESS_EMAIL` and the notification settings listed in `.env.example` are required for the server, but not for `migrate`. Go does not read `.env` itself, so export the values first.

Run the tests with `go test ./...`. The database test is skipped unless `TEST_OWNER_DATABASE_URL` and `TEST_WEB_DATABASE_URL` point to an empty, disposable database that already has a `repair_web` role.

## Changing the services

All service wording is in `catalog.go`. Edit it and rebuild with `docker compose up --build -d`. The homepage cards, description pages and form options all update from that file. Adding a new category also needs a database migration, explained at the top of the file.

## Intake behavior

The request form posts the existing camelCase payload to `POST /api/v1/repair-requests`. The Go API requires a phone, accepts North American formatting, and stores the number as `+1` followed by ten digits. The first submission returns 201 and a receipt. An identical retry returns 200 with the same receipt. Different details with the same submission ID return 409. The optional `details` field holds up to 1,000 characters. Invalid fields return 422 and field-specific messages. Existing rows can still have a NULL phone.

## New request alerts

Each new request is emailed to `NOTIFY_EMAIL`, or to `BUSINESS_EMAIL` when that is blank. Replying to the alert writes to the customer. The request is saved first, so a mail outage never loses it: failed sends are logged and retried after 1 minute, doubling to once an hour, including after a restart. In rare cases an alert can arrive twice. Requests saved before this feature was installed are not emailed.

The mail connection must be encrypted. Port 465 uses TLS, and other ports require STARTTLS. Many providers need an app password rather than your normal one. Providers that only allow OAuth sign-in will not work.

To list requests whose alert has not been sent:

```sh
docker compose exec db psql -U repair_owner -d raleigh_repair -c "SELECT id, created_at, notify_attempts FROM repair_requests WHERE notified_at IS NULL"
```

## Spam limits

Each visitor can send 5 requests at once, then one every 2 minutes. The whole site accepts 60 at once, then one every 30 seconds. Extra requests get a 429 response and a message to call or email. The counts are kept in memory, so they reset on restart. This slows abuse but is not a CAPTCHA.

Compose sets `TRUST_PROXY=true`, so the reverse proxy must report the visitor's address. Caddy does this by default. For nginx, add `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`. Without it, all visitors share one limit. Only enable `TRUST_PROXY` when visitors cannot reach the app directly. If a CDN sits in front of the proxy, configure the proxy to pass on the visitor's real address.

## Existing databases

The migration targets the existing `public.repair_requests` table and can initialize a fresh PostgreSQL 16 database. If connecting this version to previously deployed data, back it up and check the migration against a restored copy before switching traffic. Use HTTPS when serving the form beyond localhost, because it carries customer contact details.

## Automatic checks

GitHub runs `.github/workflows/ci.yml` on every pull request and on `main`. It checks formatting, runs the tests against PostgreSQL 16, scans for known vulnerabilities, and starts the Docker stack to submit a request, restart it, and try the live-server setup, including HTTPS, backup and restore.
