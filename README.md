# HelpDesk AI

The backend for a customer-support team. Customers raise tickets, support staff answer them, and an AI agent does the first read of every ticket so staff start from a suggestion instead of a blank page. **The AI suggests; a person decides**: the agent can search and fill in a draft, but it can never message a customer, close a ticket or change anything on its own.

Built with Go, Gin, GORM and PostgreSQL.

> Status: **Milestone 2 — tickets and conversation.** The knowledge base and the AI agent come in the next milestones.

## Roles

| Role | Who | Can |
|---|---|---|
| `customer` | anyone who registers | raise tickets, see and reply on their own tickets |
| `staff` | the support team | the whole queue, assign, reply, internal notes, status changes, review AI drafts |
| `admin` | the team lead | everything staff can, plus manage users and roles, the knowledge base and stats |

"Agent" always means the AI agent; human support people are called staff.

`POST /auth/register` always creates a **customer**, whatever the request body says. Only an admin can make someone staff or admin, and the first admin is created from the command line, never through the public API.

## Setup

Requirements: Go 1.27.4+ and PostgreSQL 16 (Docker is easiest).

```bash
docker run --name helpdesk-db -e POSTGRES_USER=helpdesk -e POSTGRES_PASSWORD=change-me \
  -e POSTGRES_DB=helpdesk -p 5432:5432 -d postgres:16
docker exec helpdesk-db createdb -U helpdesk helpdesk_test      # for the tests

cp .env.example .env            # then set DATABASE_URL and a random JWT_SECRET
go run ./cmd/api                # applies migrations, listens on :8080
```

Create the first admin (an existing account with that email is promoted instead):

```bash
ADMIN_PASSWORD='a-long-password' go run ./cmd/createadmin -name "Meera" -email meera@example.com
```

Without `ADMIN_PASSWORD` the password is read from standard input, which keeps it out of the shell history.

## Settings

| Variable | Default | |
|---|---|---|
| `APP_ENV` | `development` | `production` switches logs to JSON |
| `PORT` | `8080` | |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `DATABASE_URL` | required | |
| `JWT_SECRET` | required | at least 32 characters |
| `LLM_BASE_URL` | `http://localhost:11434/v1` | any OpenAI-compatible API (Ollama, OpenAI, Gemini) |
| `LLM_API_KEY` | empty | ignored by Ollama; keep a real key in `.env`, never in git |
| `LLM_MODEL` | `llama3.1:8b` | must support tool calling |
| `TRIAGE_WORKERS` | `2` | 1–16 |

Invalid settings stop the API at startup with every problem listed.

## Endpoints so far

| Method | Path | Who | Does |
|---|---|---|---|
| POST | `/api/v1/auth/register` | public | create a customer account → 201 |
| POST | `/api/v1/auth/login` | public | access token (15 min) + refresh token (7 days) |
| POST | `/api/v1/auth/refresh` | public | rotate: the old refresh token stops working |
| POST | `/api/v1/auth/logout` | public | revoke a refresh token → 204 |
| GET | `/api/v1/auth/me` | logged in | the current user |
| GET | `/api/v1/admin/users` | admin | list users |
| PATCH | `/api/v1/admin/users/:id/role` | admin | `{"role":"staff"}`; admins cannot change their own role |
| POST | `/api/v1/tickets` | customer | raise a ticket → 201 (staff and admins get 403) |
| GET | `/api/v1/tickets` | logged in | customers: their own, newest first. Staff: the queue, see below |
| GET | `/api/v1/tickets/:id` | owner or staff | the ticket with its messages |
| POST | `/api/v1/tickets/:id/messages` | owner or staff | `{"body": "..."}`; staff may add `"internal": true` |
| PATCH | `/api/v1/tickets/:id` | staff (customers: close own) | any of `status`, `priority`, `category`, `assignee_id` |

Protected routes need `Authorization: Bearer <access_token>`. The token is verified (HS256 only, expiry required) and then the user is **loaded from the database on every request**, so a role change or a deleted account takes effect immediately rather than when the token expires.

Passwords are hashed with bcrypt (cost 12). Refresh tokens are 32 random bytes; only their SHA-256 hash is stored, and each one is consumed with `DELETE ... RETURNING`, so it works exactly once even under concurrent requests.

## Tickets

### What customers see

Customers only ever see their own tickets. Asking for someone else's ticket returns **404, not 403**, so nobody can probe which ticket IDs exist. Customers get a separate response shape that leaves out staff-only fields (`priority`, `assignee_id`, `triage_status`, `customer_id`), and internal notes are removed in the service **and** skipped again when the customer DTO is built:

```json
{"id": 12, "subject": "Password reset", "body": "...", "status": "waiting_customer", "category": "account",
 "messages": [{"id": 31, "body": "Hi Asha, reset emails can land in spam...", "from": "support", "created_at": "..."}]}
```

### The staff queue

`GET /tickets` for staff and admins returns every ticket, **most urgent first** (`urgent`, `high`, `medium`, `low`), then oldest first within a priority. Filters can be combined:

| Query | Meaning |
|---|---|
| `status`, `priority`, `category` | exact match; unknown values give 400 |
| `assignee=me` / `assignee=unassigned` | tickets assigned to the caller / to nobody |
| `page`, `limit` | 1-based page, `limit` 1–100 (default 20) |

```json
{"items": [...], "page": 1, "limit": 20, "total": 42}
```

### Status rules

| Status | Meaning | Set by |
|---|---|---|
| `open` | new, nobody has replied | creating a ticket; a customer reply on a resolved ticket reopens it |
| `in_progress` | staff are working on it | staff; a customer answering a `waiting_customer` ticket |
| `waiting_customer` | staff replied and need an answer | any public staff reply (and, later, approving an AI draft) |
| `resolved` | fixed; the customer can reopen by replying | staff (`resolved_at` is set, and cleared on reopening) |
| `closed` | finished; no more replies | staff, or the customer on their own ticket |

- The first public staff reply sets `first_reply_at` (used for the response-time stats); later replies do not move it.
- Internal notes never change the status or `first_reply_at`: the customer cannot see them.
- A closed ticket is final: replies and changes give `409 CONFLICT`.
- `PATCH` with `"assignee_id": null` unassigns; leaving the field out keeps the assignee. Only staff and admins can be assignees.
- Customers may only send `{"status": "closed"}` for their own ticket; anything else is 403.

## Errors

Every error has the same shape:

```json
{"code": "VALIDATION_FAILED", "message": "Request body is invalid", "details": {"email": "must be a valid email address"}}
```

| Status | `code` |
|---|---|
| 400 | `VALIDATION_FAILED`, `INVALID_JSON` |
| 401 | `UNAUTHORIZED`, `INVALID_CREDENTIALS` |
| 403 | `FORBIDDEN` |
| 404 | `NOT_FOUND` |
| 409 | `CONFLICT` (email already registered, ticket is closed) |
| 500 | `INTERNAL` (details are logged with the request ID, never sent) |

## Layout

```
helpdesk-ai/
├── cmd/api/              config, logger, database, migrations, router, graceful shutdown
├── cmd/createadmin/      creates or promotes the first admin
├── internal/
│   ├── config/           .env → Config (database, JWT, LLM settings)
│   ├── logger/           zap logger from APP_ENV and LOG_LEVEL
│   ├── database/         PostgreSQL connection and the SQL migration runner
│   ├── apperr/           client-facing errors and the JSON error shape
│   ├── model/            database models
│   ├── repository/       GORM queries
│   ├── service/          business rules: registration, tokens, roles, ticket access and status
│   ├── handler/          Gin handlers, DTOs and the router
│   └── middleware/       request ID, request log, recovery, errors, auth, roles
└── migrations/           SQL migrations, embedded into the binary
```

Migrations are plain SQL files applied in order at startup and recorded in `schema_migrations`; each runs in a transaction. They are forward-only: change the schema by adding a file, never by editing an applied one.

## Tests

```bash
go test -short ./...    # unit tests only, no database
go test ./...           # also the handler tests against PostgreSQL
```

Handler tests run the real router and repositories against the `helpdesk_test` database (override with `TEST_DATABASE_URL`). Each test package uses its own schema and each test starts from empty tables.
