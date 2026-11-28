# Testing

One command runs every test, offline:

```
bash scripts/test.sh        # on Windows, from Git Bash
```

It takes about 45 seconds. The first run is slower (about 100 seconds) because Go compiles the standard library once; the compiled result is kept in a Docker volume, `kerdos_gocache`.

## What the command needs

- Docker running, with `db/.env` set up as in `db/README.md`.
- Node, with `npm install` done in `web/`.
- No internet. Jinius, Google, the Bank of Cyprus and the mail server are fakes inside the tests, so no test sends a real email or calls a real service.

It uses its own database, `kerdos_test`, which it drops and rebuilds from `db/migrations/` on every run. Your `kerdos` database and its data are never touched.

## What runs

| Part | Where | What it covers |
|---|---|---|
| Go unit tests | `backend/internal/*/…_test.go` | Parsing, money, reminders schedule, encryption, the Jinius token client, passwords, the BoC client, SMTP against a fake mail server |
| Go API tests | `backend/internal/httpapi/*_test.go`, `backend/internal/app/*_test.go` | The real HTTP routes against PostgreSQL. Jinius is `jinius.Mock` or a fake token server (`httptest`), so payments, declarations, Jinius connection and reminders run without the real service |
| Web unit tests | `web/lib/**/*.test.ts`, `web/tests/*.test.ts` | Formatting, the HTTP client, chart maths, theme, reminder forms, contrast of the colours |
| Page smoke tests | `web/tests/smoke.test.ts` | One test per main page: overview, invoices, receivables, forecast, reminders, reminder chat, team, account, sign in. Each page is rendered on the server against a fake backend and must show its data, not an error |

`go vet` runs first, so a vet warning fails the run.

### The page smoke tests

`web/tests/fakeBackend.ts` is a stand-in for the Go API: a `fetch` that answers each endpoint with JSON typed by `lib/api/types.ts`. The page goes through the real HTTP client, so a page that asks for an endpoint the fake doesn't know gets a 404 and fails. To cover a new page, add its endpoints to `answers` and one `it(...)` to `smoke.test.ts` that renders it and checks for a piece of its data.

## Running one part

```
npm --prefix web test                                   # all web tests
npm --prefix web exec vitest run tests/smoke.test.ts    # only the page smoke tests

# Go, against the test database that scripts/test.sh built (the password is in db/.env):
cd backend
KERDOS_TEST_DATABASE_URL="postgres://kerdos:<password>@127.0.0.1:5432/kerdos_test?sslmode=disable" go test -p 1 ./internal/app/ -run Jinius
```

Without `KERDOS_TEST_DATABASE_URL`, the Go tests that need PostgreSQL are skipped. `-p 1` matters: the packages share one test database, so they must not run at the same time.

## What is not tested

- Anything against the real Jinius, Google or Bank of Cyprus. The Jinius client's field mapping is still a TODO (see `backend/README.md`), so it is covered only against `jinius.Mock` and a fake token endpoint.
- Buttons that send real email (Remind, cancel) in the browser: the mailer is real SMTP when configured. The same code paths run in the Go tests against a fake mail server.
- Layout and looks. The smoke tests check content, not pixels.
