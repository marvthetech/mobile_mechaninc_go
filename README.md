# Raleigh Mobile Auto Repair in Go

Go serves the homepage, request form, static assets and JSON API from one binary. The browser uses HTML, CSS and vanilla JavaScript. The included CSS is the compiled stylesheet from the existing site, so it carries forward the navy and gold palette, sticky header, current typography and responsive layout without a frontend build step.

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
docker compose up --build -d
docker compose ps -a
```

Open [the request form](http://localhost:3001/request). The migration task exits successfully before the app starts. The new database uses its own named volume. To reuse an existing database, point the migration command to its owner connection and keep the web account limited to reading and inserting repair requests. Use a PostgreSQL URL without Prisma-only query options such as `schema=public`.

## Run with Go and PostgreSQL

Set `DATABASE_URL` to a PostgreSQL connection. Use an owner connection for `go run . migrate`. For `go run .`, use a web connection with schema usage and SELECT and INSERT on `public.repair_requests`. The server listens on `127.0.0.1:3000` by default. Set `HTTP_ADDR` to change it. Set `BUSINESS_PHONE` and `BUSINESS_EMAIL` before starting the server to use real contact details.

## Intake behavior

The request form posts the existing camelCase payload to `POST /api/v1/repair-requests`. The Go API requires a phone, accepts North American formatting, and stores the number as `+1` followed by ten digits. The first submission returns 201 and a receipt. An identical retry returns 200 with the same receipt. Different details with the same submission ID return 409. Invalid fields return 422 and field-specific messages. Existing rows can still have a NULL phone. Follow-up remains manual.

The migration targets the existing `public.repair_requests` table and can initialize a fresh PostgreSQL 16 database. If connecting this version to previously deployed data, back it up and check the migration against a restored copy before switching traffic. Use HTTPS when serving the form beyond localhost so the browser can generate submission IDs.
