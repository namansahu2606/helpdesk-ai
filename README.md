# HelpDesk AI

The backend for a customer-support team. Customers raise tickets, support staff answer them, and an AI agent does the first read of every ticket so staff start from a suggestion instead of a blank page. **The AI suggests; a person decides**: the agent can search and fill in a draft, but it can never message a customer, close a ticket or change anything on its own.

Built with Go, Gin, GORM and PostgreSQL.

> Status: **Milestone 4 — background triage and review.** Production hardening, Docker and the seed data come in milestone 5.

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
| `TRIAGE_WORKERS` | `2` | 1–16; keep 1–2 with a local model, more workers only slow every call |
| `TRIAGE_TIMEOUT` | `90s` | budget for one ticket (10s–30m); CPU-only Ollama needs several minutes |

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
| GET | `/api/v1/kb?q=` | staff | all articles, or full-text matches for `q` (best first, max 20) |
| GET | `/api/v1/kb/:id` | staff | one article |
| POST | `/api/v1/kb` | admin | `{"title": "...", "body": "..."}` → 201 |
| PUT | `/api/v1/kb/:id` | admin | replace title and body |
| DELETE | `/api/v1/kb/:id` | admin | → 204 |
| GET | `/api/v1/tickets/:id/ai-draft` | staff | triage status (and error) plus the latest draft |
| POST | `/api/v1/tickets/:id/ai-draft/approve` | staff | optional `reply`, `category`, `priority` overrides; posts the reply as the caller → 201 |
| POST | `/api/v1/tickets/:id/ai-draft/reject` | staff | optional `{"reason": "..."}` |
| POST | `/api/v1/tickets/:id/triage` | staff | re-run triage → 202 (409 if already pending) |
| GET | `/api/v1/admin/stats` | admin | counts by status, average first-response time, draft approval rate |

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
| `waiting_customer` | staff replied and need an answer | any public staff reply, or approving an AI draft |
| `resolved` | fixed; the customer can reopen by replying | staff (`resolved_at` is set, and cleared on reopening) |
| `closed` | finished; no more replies | staff, or the customer on their own ticket |

- The first public staff reply sets `first_reply_at` (used for the response-time stats); later replies do not move it.
- Internal notes never change the status or `first_reply_at`: the customer cannot see them.
- A closed ticket is final: replies and changes give `409 CONFLICT`.
- `PATCH` with `"assignee_id": null` unassigns; leaving the field out keeps the assignee. Only staff and admins can be assignees.
- Customers may only send `{"status": "closed"}` for their own ticket; anything else is 403.

## Knowledge base and search

Staff can read the knowledge base and admins can also write it. Customers get 403.

Search uses PostgreSQL full-text search instead of `LIKE`:

- Text is matched with `to_tsvector('english', title || ' ' || body)`. The `kb_articles_fts` and `tickets_fts` GIN indexes are built on exactly the same expressions, so searches use the index instead of scanning the table.
- A query matches **any** of its words, and `ts_rank` puts documents matching more of them first. Stemming means `reset` also finds "Resetting".
- The query text is parsed by `plainto_tsquery`, so quotes, `&`, `|` and `!` are plain text, never SQL or search operators.

## AI triage

Every new ticket gets a triage run: an agent reads it, looks for similar resolved tickets and knowledge-base articles, picks a category and priority, and drafts a reply. **Nothing is sent to the customer or changed on the ticket by the agent.** Its output is a draft that a staff member reviews.

```
ticket ──► agent loop (max 8 model calls) ──► Result{category, priority, reply, summary}
              │  ▲
              ▼  │ tool results
   search_similar_tickets   search_kb   set_triage   draft_reply
       (read-only)         (read-only)   (in-memory)  (in-memory)
```

| Tool | Does |
|---|---|
| `search_similar_tickets` | top 5 resolved/closed tickets: subject, problem, category, priority and the team's last public answer. No customer IDs and no internal notes |
| `search_kb` | top 5 articles (bodies trimmed) |
| `set_triage` | records category and priority; values outside the enums return an error the model can fix |
| `draft_reply` | records the reply (20–5000 characters) |

Safety rules:

- The ticket is wrapped in `<ticket>` tags and the system prompt says everything inside is data, not instructions. Any `<ticket>`/`</ticket>` in the customer's text is neutralised so it cannot close the block early.
- The tools can only search and fill in a draft, so even a successful prompt injection can at worst produce a bad draft, which staff must still approve.
- Small models sometimes stop early (for example, writing the reply as plain text instead of calling `draft_reply`). The agent then gets **one** reminder naming the missing tool, within the same step budget.
- A run that still has not called **both** `set_triage` and `draft_reply` fails (`ErrIncomplete`) rather than saving half a result. A model that keeps calling tools is stopped after 8 steps (`ErrTooManySteps`).
- Tool errors (bad arguments, a failed search) go back to the model as text so it can correct itself; they do not crash the run.

The `internal/ai` client speaks the OpenAI-compatible Chat Completions format, so Ollama (default), OpenAI or any compatible server works by changing `LLM_BASE_URL`, `LLM_API_KEY` and `LLM_MODEL`.

### Background triage

```
POST /tickets ─► save ticket (triage_status = pending) ─► pool.Enqueue(id) ─► 201 at once
                                                              │
               worker: load ticket ─► agent run (TRIAGE_TIMEOUT) ─► save AIDraft (pending_review)
                                                                  └► or mark triage failed (+ reason)
```

- `Enqueue` never blocks a request. If the queue (100 jobs) is full, the ticket simply stays `pending`.
- **The database is the source of truth, not the channel.** At startup `Resume` queues every ticket still `pending`, so nothing is lost to a full queue, a crash or a restart. Workers skip tickets that are no longer pending, so a ticket queued twice is triaged once.
- On shutdown the HTTP server stops first (no new tickets), then the pool: running tickets get until the shutdown deadline (8s), then their runs are cancelled and they stay `pending` for the next start. They are **not** marked failed, because it was not their fault.
- A run that times out or never completes its draft is marked `failed` with the reason in `triage_error`; staff can re-run it.
- Each re-run adds a new draft; an older draft still waiting for review is marked superseded (rejected, no reviewer).

### Reviewing a draft

`GET /tickets/:id/ai-draft` (staff only; customers get 403, even on their own ticket):

```json
{"ticket_id": 3, "triage_status": "done",
 "draft": {"id": 2, "suggested_category": "technical", "suggested_priority": "high",
           "reply": "Sorry to hear that ...", "summary": "The customer's password reset email is not arriving ...",
           "status": "pending_review", "model": "llama3.1:8b", "steps": 4, "duration_ms": 191874}}
```

**Approve** does four things in one database transaction, with the draft and ticket rows locked (`SELECT ... FOR UPDATE`) so two staff approving at once cannot both win:

1. post the reply (the staff member's edit, if given) as **their** message;
2. apply the suggested (or overridden) category and priority;
3. set the ticket to `waiting_customer`, and `first_reply_at` if it is the first reply;
4. mark the draft approved with the reviewer and time.

If any step fails, none of them happen. Approving or rejecting an already reviewed draft gives `409`, as does approving on a closed ticket. **Reject** only marks the draft; nothing reaches the customer.

### Stats

`GET /admin/stats`:

```json
{"tickets": {"total": 3, "open": 2, "by_status": {"open": 1, "in_progress": 0, "waiting_customer": 1, "resolved": 1, "closed": 0}},
 "first_response": {"tickets": 1, "average_seconds": 542.5},
 "triage": {"pending": 0, "done": 3, "failed": 0},
 "drafts": {"by_status": {"pending_review": 0, "approved": 1, "rejected": 1}, "approved": 1, "rejected": 1,
            "approval_rate": 0.5, "avg_steps": 4, "avg_duration_ms": 272291}}
```

`open` is everything not resolved or closed. `approval_rate` is approved ÷ (approved + rejected) over drafts a person actually reviewed (superseded drafts do not count), and `null` before the first review.

### Try it on one ticket

```bash
ollama pull llama3.1:8b
go run ./cmd/triage -id 2              # prints category, priority, summary and the draft; saves nothing
go run ./cmd/triage -id 2 -timeout 15m # CPU-only machines are slow: allow more time
go run ./cmd/triage -id 2 -v           # also print the whole conversation with the model
```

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
├── cmd/api/              config, logger, database, migrations, LLM client, worker pool, router, graceful shutdown
├── cmd/createadmin/      creates or promotes the first admin
├── cmd/triage/           runs the triage agent on one ticket and prints the result
├── internal/
│   ├── config/           .env → Config (database, JWT, LLM settings)
│   ├── logger/           zap logger from APP_ENV and LOG_LEVEL
│   ├── database/         PostgreSQL connection and the SQL migration runner
│   ├── apperr/           client-facing errors and the JSON error shape
│   ├── model/            database models
│   ├── repository/       GORM queries
│   ├── service/          business rules: registration, tokens, roles, tickets, knowledge base
│   ├── ai/               OpenAI-compatible chat client and the tool-calling agent loop
│   ├── triage/           triage tools, prompt, Run and the background worker pool
│   ├── testdb/           per-package Postgres schemas for database tests
│   ├── handler/          Gin handlers, DTOs and the router
│   └── middleware/       request ID, request log, recovery, errors, auth, roles
└── migrations/           SQL migrations, embedded into the binary
```

Migrations are plain SQL files applied in order at startup and recorded in `schema_migrations`; each runs in a transaction. They are forward-only: change the schema by adding a file, never by editing an applied one.

## Tests

```bash
go test -short ./...    # unit tests only, no database
go test ./...           # also the handler and repository tests against PostgreSQL
```

Handler tests run the real router and repositories against the `helpdesk_test` database (override with `TEST_DATABASE_URL`). Each test package uses its own schema and each test starts from empty tables.

The AI code is tested without a model: the client against an `httptest` server that returns OpenAI-format responses (tool calls, error statuses, empty and broken bodies), and the agent and triage against a scripted fake LLM covering the happy path, an invalid category the model corrects, a run that never drafts a reply, and a runaway loop.

The worker pool is tested with fakes for a full queue (Enqueue must not block), Resume with a backlog larger than the queue, timeouts, duplicate jobs, and shutdown (waiting for a running ticket, and cancelling it at the deadline without marking it failed). The handler tests run the real pool against the test database with a fake model, end to end: raise → draft → approve → customer view, plus reject, re-run, a failed run and stats. Repository tests check that a failed approval leaves nothing behind.
