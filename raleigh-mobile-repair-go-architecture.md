# Raleigh Mobile Auto Repair
## Go application architecture and deployment guide

The Go version serves the public website and handles service requests from a single executable. It uses Go HTML templates, plain CSS, vanilla JavaScript, and PostgreSQL. The homeowner or driver selects a service, submits vehicle and contact details, and receives a reference number. Marvin is emailed the request, reviews it, and confirms availability separately.

**Source package** [raleigh-mobile-repair-go.zip](https://chatgpt.com/library?file_id=libfile_7d863dd91d5c8191bd32d2ed112134d9&account_id=personal)

## 1. Application architecture

```mermaid
sequenceDiagram
    participant B as Customer browser
    participant G as Go web server
    participant P as PostgreSQL
    B->>G: Open homepage or request form
    G-->>B: Render HTML and serve CSS and JavaScript
    B->>G: POST service request as JSON
    G->>G: Validate and normalize input
    alt Valid request
        G->>P: Insert or look up submission ID
        P-->>G: Saved row or existing receipt
        G-->>B: Return receipt or conflict
    else Invalid request
        G-->>B: Return HTTP error and field feedback
    end
```

| Layer | Implementation |
| --- | --- |
| Pages | Go’s `html/template` renders the homepage and request form from `page.html`. The pages share the header, footer, contact links, and branding. |
| Styling | `public/site.css` carries over the compiled stylesheet from the previous site. It preserves the navy-and-gold palette, sticky header, typography, and responsive layout. Edit the plain CSS directly. |
| Browser behavior | `public/request.js` handles pending state, form submission, errors, and receipt display. The browser calls the Go API on the same origin. |
| HTTP and configuration | Go’s `net/http` handles routing and response codes. Business phone and email are read at startup from environment variables. |
| Database | `pgxpool` connects to PostgreSQL. SQL uses bound parameters, and a unique index protects repeated submissions. |
| Build and packaging | Go embeds the HTML, assets, and SQL in one binary. The module declares Go 1.26 and pins `pgx/v5` at 5.13.0. The Docker build uses Go 1.26 and runs the binary as a non-root user on Debian. |

## 2. Source map

| File | Responsibility |
| --- | --- |
| `main.go` | Defines the API payload, validation, request persistence, routes, server startup, and migration command. |
| `page.html` | Shared page template with branches for the homepage and form. |
| `public/site.css` | Responsive layout, typography, colors, and controls. |
| `public/request.js` | Serializes form data, keeps a submission ID during retries, and renders the receipt or field errors. |
| `public/brand-mark.svg` | Logo and favicon. |
| `catalog.go` | All service wording, page addresses, and form options. Edit this to change service text. |
| `notify.go` | Emails each new request to the business and retries failed sends. |
| `limit.go` | Limits how many requests each visitor and the whole site can submit. |
| `.github/workflows/ci.yml` | Runs the automatic checks on GitHub. |
| `main_test.go` | Tests for limits, configuration, email, and the alert queue. |
| `migrations/001_initial.sql` | Creates or initializes the request schema, unique index, and runtime grants. |
| `migrations/004_request_details.sql` | Adds the customer's description of the problem. |
| `migrations/003_service_categories.sql` | Adds the service category codes. |
| `migrations/002_notifications.sql` | Adds alert tracking columns and the web role's permission to update only those columns. |
| `docker/create-web-role.sql` | Creates the application database login during first initialization of the PostgreSQL volume. |
| `GO_LIVE.md` | Step-by-step guide for the live server. |
| `compose.production.yaml` and `deploy/Caddyfile` | HTTPS and log limits for the live server. |
| `deploy/backup.sh` and `deploy/check-backup.sh` | Back up the database, and prove a backup restores. |
| `Dockerfile` and `compose.yaml` | Build the database and Go images and define the service startup order. |
| `go.mod` and `go.sum` | Declare dependencies and record module checksums. |
| `.env.example` | Documents Compose variables and notification settings. |

## 3. Local launch

Open Docker Desktop, extract the source ZIP, and open Terminal in the extracted `raleigh-mobile-repair-go` directory. Generate local credentials once. The commands preserve an existing `.env`.

```sh
if [ ! -e .env ]; then
  (
    umask 077
    set -C
    owner_password=$(openssl rand -hex 32) &&
    web_password=$(openssl rand -hex 32) &&
    {
      printf 'REPAIR_OWNER_PASSWORD=%s\n' "$owner_password"
      printf 'REPAIR_WEB_PASSWORD=%s\n' "$web_password"
      sed '/^REPAIR_.*_PASSWORD=/d' .env.example
    } > .env
  )
fi
```

Before starting, edit `.env` and set `BUSINESS_PHONE` and `BUSINESS_EMAIL`. Then either fill in the `SMTP_*` values, or set `NOTIFICATIONS=off` for local development. The site refuses to start when these are missing.

```sh
docker compose up --build -d
docker compose ps -a
```

Open [the homepage](http://localhost:3001/) or the [request form](http://localhost:3001/request). Docker maps the Mac’s loopback port 3001 to port 3000 in the web container. For later starts from the same folder, use `docker compose up -d`. Add `--build` after editing Go, HTML, CSS, JavaScript, or SQL because the binary embeds those files.

For development without Docker, use a reachable PostgreSQL instance. Run `go run . migrate` with the schema owner’s `DATABASE_URL`. Then run `go run .` with a connection for the application role that can read and insert request rows. The native Go server defaults to `127.0.0.1:3000`, so open [localhost:3000](http://localhost:3000/) unless you set `HTTP_ADDR`. Both modes run without `npm run dev`.

## 4. Docker infrastructure and configuration

| Service | Startup and access |
| --- | --- |
| `db` | Runs PostgreSQL 16. The `pg_isready` health check gates migration startup. It stores data in the Compose-managed `repair_data` volume and exposes no host database port. |
| `migrate` | Runs the Go binary with the `migrate` argument as `repair_owner`. It applies the embedded SQL inside a transaction with an advisory lock. Expected state is `Exited (0)`. |
| `web` | Starts after migration succeeds and connects as `repair_web`. That role receives schema and enum usage plus `SELECT` and `INSERT` on the request table, and `UPDATE` on the alert tracking columns only. |

| Variable | Purpose |
| --- | --- |
| `REPAIR_OWNER_PASSWORD`, `REPAIR_WEB_PASSWORD` | Separate local database credentials. The setup uses hex so the values can go into PostgreSQL URLs directly. Keep the deployed credentials with their volume. |
| `BUSINESS_PHONE`, `BUSINESS_EMAIL` | Customer-facing contact information. Required: the server will not start without them. Go reads them when it starts, so a container recreation applies changes without recompiling. |
| `NOTIFICATIONS`, `NOTIFY_EMAIL`, `SMTP_*` | Email alerts for new requests. `NOTIFICATIONS` is `email` by default, or `off` for local development. See `.env.example`. |
| `TRUST_PROXY` | Set to `true` in Compose. Reads the visitor address from the reverse proxy for spam limits. Defaults to `false` in a native run. |
| `LOCAL_WEB_PORT` | Host loopback port. Defaults to 3001. |
| `DATABASE_URL` | The PostgreSQL connection string supplied to each Go process. Compose builds it using the service name `db`. In a native run, set it explicitly. |
| `HTTP_ADDR` | Go listener address. Defaults to `127.0.0.1:3000` in a native run. The image sets `0.0.0.0:3000` inside the container. |

## 5. HTTP contract

| Route | Behavior |
| --- | --- |
| `GET /` | Renders the homepage and service cards. |
| `GET /services/{slug}` | Describes one service category, such as `/services/brakes`. |
| `GET /request?service=brake_service` | Opens the request form and preselects a recognized service. |
| `POST /api/v1/repair-requests` | Accepts JSON, validates it, and returns a receipt or JSON error. |
| `GET /healthz` | Returns `204` to indicate the HTTP process is responding. Use an intake check to verify persistence. |
| `GET /site.css`, `GET /request.js`, `GET /brand-mark.svg` | Serves the embedded frontend assets. |

Every field is required by the Go API except `details`, which holds up to 1,000 characters. A successful response contains `id` and `createdAt`. The first is the customer-facing reference and the second is a UTC timestamp.

```json
{
  "submissionId": "35ffc273-90df-44a9-a254-a375ecde7f95",
  "service": "brake_service",
  "fullName": "Example Customer",
  "email": "customer@example.com",
  "phone": "(919) 555-0123",
  "vehicle": "2018 Honda Accord",
  "city": "Raleigh",
  "details": "Grinding noise when I brake, started last week"
}
```

| Status | Meaning |
| --- | --- |
| `201 Created` | A new request was saved. |
| `200 OK` | An identical retry returned the original receipt. |
| `400 Bad Request` | The JSON is invalid, contains unknown fields, or includes more than one JSON value. |
| `409 Conflict` | The submission ID already belongs to a request with different details. |
| `413 Content Too Large` | The body exceeds 8 KiB. |
| `415 Unsupported Media Type` | The endpoint requires `application/json`. |
| `422 Unprocessable Content` | A field failed validation. The response includes a `fields` object with messages. |
| `429 Too Many Requests` | The visitor or the site has reached its submission limit. |
| `503 Service Unavailable` | The application could not save or retrieve the request. |

## 6. Code design and database behavior

1. **Render the form.** The Go service catalog supplies the homepage cards and form options. The codes are `suspension_steering`, `brake_service`, `fluids_maintenance`, `starting_electrical`, `tune_up`, and `inspection_diagnostics`. Two older codes stay in the database for past requests.
2. **Create a submission ID.** The browser generates a random UUID and keeps it in memory while the form is open. An unchanged retry reuses the ID. Editing the payload or reloading can produce a new ID.
3. **Validate at the API boundary.** HTML provides immediate feedback. Go validates the JSON and UUID, checks the service code and email, trims text, and applies field limits. Go converts North American numbers such as `(919) 555-0123` to `+19195550123`. This is a format check. The app uses a five-second context for persistence.
4. **Save once per submission ID.** PostgreSQL enforces uniqueness on `submission_id`. Go runs `INSERT ... ON CONFLICT DO NOTHING RETURNING ...`. When no row is inserted, a separate query retrieves the existing row and compares its details. It normalizes the stored phone before comparing, so earlier formatted numbers can match an equivalent retry.
5. **Return the receipt.** The browser displays the saved record’s ID and the manual follow-up message. It inserts values using `textContent`.

The table is `public.repair_requests`. It stores a database-generated UUID, the browser’s submission UUID, the service enum, contact details, vehicle, city, description, and creation timestamp. The phone column stays nullable for existing rows. The Go API requires it for new submissions. The migration can prepare a fresh database or run against the compatible table from the previous application. Its conditional DDL initializes the expected objects. For an existing database, verify the schema and test the migration against a restored copy before switching traffic.

## 7. Operation and release verification

| Check | Command or expected result |
| --- | --- |
| See container state | `docker compose ps -a` |
| Diagnose startup | `docker compose logs --tail=80 db migrate web` |
| Verify the HTTP listener | `curl -i http://localhost:3001/healthz` should return 204. |
| Verify intake | Send a synthetic request on the form, capture the receipt, and confirm the row exists in PostgreSQL. Retry the same JSON and expect 200 with the same receipt and one row. |
| Stop the local stack | `docker compose down` keeps the named volume. `docker compose down -v` deletes the local database volume and its requests. |
| Back up | Run `docker compose exec -T db pg_dump -U repair_owner -d raleigh_repair -Fc > raleigh-repair.dump`. Store the backup securely and test the restore against a separate database. |

The original Go package passed a Mac build, a Linux build, Docker Compose configuration validation, and an intake test against an embedded PostgreSQL instance. The intake test covered the migration, saved and normalized phone numbers, identical retries, and conflicting retries. Startup of the actual Docker containers and visual comparison in a browser remained pending at handoff.

## 8. Hostinger deployment

[GO_LIVE.md](GO_LIVE.md) has the full steps. `compose.production.yaml` adds a Caddy container that handles HTTPS and forwards to the app. The rest of this section covers using a different proxy.

On the KVM2, serve the application using the intended HTTPS hostname and keep PostgreSQL private. With a reverse proxy on the same host, route requests to the Go app’s loopback-published port. With a container-based proxy, attach the proxy to the appropriate network and route to the web service’s internal port 3000. Configure production credentials and real business contacts, retain the database volume, and verify one synthetic request end to end. HTTPS protects the contact details customers submit. Set the `Strict-Transport-Security` header in the proxy; the app sets the other security headers.

On a stop or restart, the app refuses new connections, gives open requests up to 10 seconds and an alert being sent up to 5 more, then exits. Unsent alerts are picked up after the restart.

The application currently supports manual service intake. New requests are emailed to the business. Customer confirmation emails, SMS, scheduling, deposits, and a staff inbox remain separate features.
