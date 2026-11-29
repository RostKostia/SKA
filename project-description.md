# Kerdos

**Kerdos** (κέρδος, Greek for "profit") is an invoicing and collections service built into the bank's app. It helps small businesses in Cyprus get paid on time and see cash gaps before they happen. You type one sentence, and AI turns it into an invoice. It is built on Claude, the Bank of Cyprus APIs and Jinius for e-invoicing.

Kerdos was built at the Bank of Cyprus Fintech Hackathon 7.0 (27–29 November 2026, IDEA Innovation Center, Nicosia), track #4: Fintech for SMEs & Entrepreneurship. The pitch and the business model are in [docs/pitch.md](docs/pitch.md).

## The problem

Cafés, tradespeople and freelancers rarely fail for lack of customers. They fail because money comes in later than it goes out:

- **Late payments.** Invoices go out over WhatsApp or on paper, clients pay 45–90 days late, and chasing them is awkward and slow.
- **Cash gaps.** Owners find out the account will go negative only when a payment already fails: rent, salaries, the 13th salary, insurance, the winter drop.

## What Kerdos does

1. **Invoice in one sentence.** "Invoice Kostas, 3 hours at €40" becomes an invoice. Claude reads the message, finds the client and fills in the lines.
2. **A proper invoice.** The invoice form puts a VAT rate on every line: 19, 9, 5 and 3%, 0%, and the exempt categories Jinius knows, with the exemption reason printed. VAT is rounded per line, as the database stores it. Serial numbers (`KRD-2026-0001`) are given per year and never reused.
3. **E-invoicing through Jinius.** The invoice is issued on Jinius with its PDF attached, then emailed with the same PDF and a pay link. A client who isn't on Jinius gets the email only. Every 15 minutes, and on **Sync with Jinius**, Kerdos sends what failed and brings back Jinius's status: approved, paid, rejected or voided. **Import from Jinius** brings in invoices already on Jinius, both issued and received. Several Jinius accounts can be used: the Invoices page shows the connected account's invoices.
4. **Chases payments for you.** Reminders start around the due date and get firmer each time (polite → firm → final). Each one carries the invoice PDF and the pay link. The owner sees every email sent and who owes what.
5. **Pays your bills.** A supplier's invoice opens in the same form, with **Pay now** or **Delay decision**. Paying takes the money off the balance and, once real payments are on, tells Jinius (OneBank, or "marked as paid" for the supplier to confirm).
6. **Rewards early payers.** A client who pays early earns stars. 100 stars buy a 2% discount, up to €50, on their next bill.
7. **Warns you before you go negative.** The forecast combines the bank balance, upcoming bills, and each unpaid invoice on the day *that client* usually pays: "In 12 days you'll be €800 negative." A spending estimate shows the monthly range per category.

## Value for the bank

- Invoices and payments flow through Jinius and BoC accounts.
- The bank earns a small fee on each invoice paid through a Kerdos payment link, like card acquiring (a working assumption, see [docs/pitch.md](docs/pitch.md#business-model)).
- Business clients stay, because their invoicing lives in the bank's app.
- It brings new SME clients to BoC.

## How it fits together

```mermaid
flowchart LR
  owner["Business owner<br/>chat, invoices, dashboard"] --> web["Frontend<br/>Next.js, web/"]
  client["Client<br/>email with PDF and pay link"] --> web
  web -->|JSON API| api["Backend<br/>Go, backend/"]
  api --> db[("PostgreSQL<br/>db/")]
  api -->|"consent, balance, statement"| boc["Bank of Cyprus<br/>PSD2 APIs"]
  api -->|"e-invoices, PDFs, statuses, import"| jinius["Jinius<br/>Integrations API v3"]
  api -->|"reads chat messages"| claude["Claude API"]
  api -->|"invoices, reminders, receipts"| mail["Email<br/>SMTP / Gmail"]
```

- **Database:** the business rules live in PostgreSQL views, functions and checks: overdue status, reminders due, the forecast, which payments count, stars. The API and the tests use the same rules. Details: [`db/README.md`](db/README.md). The data model and the decisions behind it: [`docs/data-model.md`](docs/data-model.md).
- **Backend:** a Go JSON API that owns all logic and every integration. Each outside service sits behind an interface with a mock, so the app works even when a sandbox is down. Its endpoint table in [`backend/README.md`](backend/README.md) is the contract, and `web/lib/api/types.ts` mirrors its JSON.
- **Frontend:** a Next.js app in `web/` that only shows what the backend returns ([`web/README.md`](web/README.md)).
- **Settings:** only through environment variables, every one listed in [`.env.example`](.env.example). No secrets in the repo.

## Quick start

You need Docker and Node.js 20+. Go is optional: the `api` service below runs the backend in a Go container.

**0. Settings.** Create `db/.env` (never commit it):

```
KERDOS_DB_PASSWORD=<choose a password>
KERDOS_DB_PORT=5433
```

`KERDOS_DB_PORT` is the port on your computer (default 5432). Use **5433** whenever something else already holds 5432, such as another PostgreSQL installed on the laptop, and use the same port in `KERDOS_DATABASE_URL`. A `.env` in the repo root is read by the backend too (copy it from `.env.example`). Leave `SMTP_*` and `KERDOS_BANK` unset for the demo, or real emails go out to the sample clients' addresses.

```sh
# 1. Database: start, create the schema, load the demo data
docker compose -f db/compose.yaml --env-file db/.env up -d db
docker compose -f db/compose.yaml --env-file db/.env run --rm migrate up
docker compose -f db/compose.yaml --env-file db/.env exec -T db   psql -U kerdos -d kerdos -v ON_ERROR_STOP=1 --single-transaction < db/seed/sample.sql

# 2. Backend on http://localhost:8080 (first start downloads Go modules, about a minute)
docker compose -f db/compose.yaml --env-file db/.env --profile app up -d api
curl http://localhost:8080/healthz          # {"ok":true,"db":"ok",...}
#    or, with Go 1.22+ installed: cd backend && go run ./cmd/kerdos-api  (needs KERDOS_DATABASE_URL)

# 3. Frontend on http://localhost:3000
cd web
npm install
npm run dev
```

No keys are needed: the bank, Jinius, email and chat parsing all have working mocks. Add `ANTHROPIC_API_KEY`, the `SMTP_*` settings, `KERDOS_BANK=boc` with the `BOC_*` settings, or a Jinius client id and secret (in `.env` or on the Account page) to switch the real ones on.

**Updating an existing database:** run the `migrate up` command from step 1 again. It applies the new migrations and keeps your data.

**Sign-in.** By default (`KERDOS_AUTH=dev`) there is no sign-in: everyone acts as the owner, which keeps the curl commands above simple. Set `KERDOS_AUTH=accounts` in `.env` and restart the backend to require accounts. The first person to open the app creates the owner account; the owner invites the others from the Team page. Add `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET` for "Continue with Google". With accounts on, the curl commands need a session: sign in with `POST /api/auth/login` and send the `kerdos_session` cookie back.

On Windows PowerShell, several of these commands need small changes: see [Windows (PowerShell)](#windows-powershell) below.

### Try it

In the app's Chat, send "Invoice Kostas €120". Then press **Remind now** on an overdue invoice (Debtors or Invoices page), and open the Reminders page to see the email. To write an invoice line by line, use **New invoice** on the Invoices page. Two demo controls are only in the API: `curl -X POST localhost:8080/api/demo/skip -d '{"days":3}'` moves time forward, and `curl -X POST localhost:8080/api/demo/reset` restores the sample data. Every step as an API call: [`backend/README.md`](backend/README.md#the-demo-through-the-api).

## Windows (PowerShell)

The commands in these READMEs are written for bash (macOS, Linux, Git Bash, WSL). In Windows PowerShell, change them like this. Run everything from the repo root unless a step says `cd backend`, and make sure Docker Desktop is running first.

| In bash | In PowerShell | Why |
|---|---|---|
| A trailing `\` continues the line | Write it on one line, or end the line with a backtick `` ` `` | `\` is an ordinary character in PowerShell |
| `command < file.sql` | `cmd /c "command < path\file.sql"` | PowerShell has no `<`. `cmd` passes the file through byte for byte, so `€` and Greek letters survive |
| `curl -X POST … -d '…'` | `Invoke-RestMethod -Method Post …` (below), or `curl.exe` | `curl` is an alias for `Invoke-WebRequest`, which takes different options |
| `NAME=value command` | `$env:NAME = "value"; command` | There are no inline environment variables. The variable stays set until you close that window |
| `cp .env.example .env` | `Copy-Item .env.example .env` | |

### Database and backend

```powershell
docker compose -f db/compose.yaml --env-file db/.env up -d db
docker compose -f db/compose.yaml --env-file db/.env run --rm migrate up
cmd /c "docker compose -f db/compose.yaml --env-file db/.env exec -T db psql -U kerdos -d kerdos -v ON_ERROR_STOP=1 --single-transaction < db\seed\sample.sql"
cmd /c "docker compose -f db/compose.yaml --env-file db/.env exec -T db psql -U kerdos -d kerdos -v ON_ERROR_STOP=1 < db\tests\demo_story.sql"
docker compose -f db/compose.yaml --env-file db/.env --profile app up -d api
Invoke-RestMethod http://localhost:8080/healthz
```

The seed command prints a line per statement (`INSERT 0 1`, `DO` and so on). If you see `ERROR`, it stopped and changed nothing, because it runs as one transaction. The demo test should end with `ALL DEMO STORY CHECKS PASSED`.

### The demo through the API

```powershell
$api = 'http://localhost:8080'
$h = @{ Method = 'Post'; ContentType = 'application/json; charset=utf-8' }

Invoke-RestMethod @h -Uri "$api/api/demo/reset"
(Invoke-RestMethod "$api/api/forecast").headline                     # In 12 days you'll be €800 negative.
(Invoke-RestMethod @h -Uri "$api/api/chat" -Body '{"text":"Invoice Kostas €120"}').messages[-1].text
(Invoke-RestMethod @h -Uri "$api/api/demo/skip" -Body '{"days":3}').messages | Select-Object role, text
$kostas = (Invoke-RestMethod "$api/api/invoices").invoices | Where-Object source -eq 'chat' | Select-Object -First 1
Invoke-RestMethod "$api/api/pay/$($kostas.pay_token)"                 # the client's page
Invoke-RestMethod @h -Uri "$api/api/pay/$($kostas.pay_token)"         # "Pay now"
```

- Keep `charset=utf-8`: without it, Windows PowerShell sends `€` in the wrong encoding.
- Add `| ConvertTo-Json -Depth 6` to see a whole reply instead of `@{…}`.
- With real curl, call `curl.exe`, escape the inner quotes, and leave out `€`, which curl can garble in arguments: `curl.exe -X POST localhost:8080/api/chat -H "Content-Type: application/json" -d '{\"text\":\"Invoice Kostas 120\"}'`

### Tests

```powershell
cd backend
go test ./...
docker compose -f ../db/compose.yaml --env-file ../db/.env exec -T db createdb -U kerdos kerdos_test
cmd /c "docker compose -f ../db/compose.yaml --env-file ../db/.env exec -T db psql -U kerdos -d kerdos_test -v ON_ERROR_STOP=1 < ..\db\migrations\000001_init.up.sql"
$env:KERDOS_TEST_DATABASE_URL = "postgres://kerdos:<password from db/.env>@127.0.0.1:<KERDOS_DB_PORT>/kerdos_test?sslmode=disable"
go test ./internal/httpapi/
```

### Other things that trip people up on Windows

- **Writing `.env` files.** In Windows PowerShell 5.1, `echo … > file` and `Out-File` save UTF-16, which Docker Compose and the backend can't read. Edit `.env` and `db/.env` in GoLand or VS Code (UTF-8), or use `Set-Content -Encoding ascii`.
- **Port 5432 is already taken.** A locally installed PostgreSQL often holds it (check with `Get-NetTCPConnection -LocalPort 5432`). Leave that one alone: set `KERDOS_DB_PORT=5433` in `db/.env` and use `:5433` in `KERDOS_DATABASE_URL`.
- **"running scripts is disabled on this system" from `npm`.** PowerShell's execution policy blocks `npm.ps1`. Run `npm.cmd install` and `npm.cmd run dev`, or allow local scripts once with `Set-ExecutionPolicy -Scope CurrentUser RemoteSigned`.
- **A firewall prompt every time you `go run`.** `go run` builds to a new temporary path, and listening on all interfaces (`:8080`) makes Windows ask again. Use the `api` container, set `KERDOS_HTTP_ADDR=127.0.0.1:8080` in `.env`, or build once with `go build ./cmd/kerdos-api` and run `.\kerdos-api.exe`.
- **"error during connect … dockerDesktopLinuxEngine".** Docker Desktop isn't running: start it and wait for the engine to be ready.
- **The database rejects the password.** Make sure `db/.env` has no stray spaces. If it was saved with Windows line endings, switch it to LF (bottom-right corner of the editor) and restart the database container.

## Integrations

Every integration has a mock behind the same interface, so the app keeps working when a service is down.

| Service | What Kerdos uses it for | Status | Settings |
|---|---|---|---|
| **Claude** | Reads chat messages ("Invoice Kostas €120") through tool use | Works with a key. Any failure falls back to the rule-based parser | `ANTHROPIC_API_KEY`, `ANTHROPIC_MODEL` |
| **Jinius** (BoC B2B platform, Integrations API v3) | Issuing e-invoices with their PDF, status sync, importing issued and received invoices, telling Jinius a bill was paid, finding the company's details | Works on the integration environment. Connect an account on the Account page (client id and secret, stored encrypted), or put the keys in `.env` as a fallback. Details: [docs/jinius.md](docs/jinius.md) | `JINIUS_BASE_URL`, `JINIUS_CLIENT_ID`, `JINIUS_CLIENT_SECRET`, `KERDOS_TOKEN_KEY` |
| **Bank of Cyprus** PSD2 sandbox ([portal](https://developer.bankofcyprus.com)) | Consent, accounts, balance, statement. Incoming payments are matched to invoices by number | The client is built and tested against the documentation's samples. In the sandbox, the consent screen stops at the OTP step. How to connect: [backend/README.md](backend/README.md#connecting-the-boc-sandbox) | `KERDOS_BANK=boc`, `BOC_*` |
| **Email** | Invoices with their PDF, reminders, receipts, the owner's summary | Real over SMTP (tested with Gmail and an app password), or only logged when `SMTP_HOST` is empty. A failed email says why and can be retried | `SMTP_*` |
| **Paying** | The client paying an invoice; the owner paying a bill | Simulated for now (`KERDOS_MOCK_PAYMENTS=1`, the default): no Jinius call, only the balance moves. With `0`, bills are paid through Jinius | `KERDOS_MOCK_PAYMENTS` |

## Status

| Part | State |
|---|---|
| Database schema, sample data, rules | Done. Checked by `db/tests/` |
| Backend API: chat, invoices, e-invoicing, reminders, bills, stars, forecast, estimate | Working. Covered by unit tests and end-to-end tests through the API, with a fake Jinius |
| Frontend: overview, chat, invoices in both directions with the invoice form and PDF, debtors, forecast, estimate, reminders, account and team | Working |
| Accounts: email and password or Google sign-in, an owner and invited members | Working with `KERDOS_AUTH=accounts` (the default, `dev`, has no sign-in) |
| Import and export: CSV, Google Sheets | Working (Google Sheets needs Google sign-in and `KERDOS_TOKEN_KEY`) |
| Live mode | **Go live** on the Invoices page removes the sample invoices and refuses mock invoices from then on |
| The client's pay page in the web app | Not built: the backend's `GET/POST /api/pay/{token}` is ready. Pay links in emails show `KERDOS_PAY_LINK_URL` (default `https://pay.kerdos.cy`, a placeholder address) |
| Real payments | Simulated. Neither BoC payment initiation nor Jinius OneBank is connected yet |
| Several Jinius accounts | The Invoices page and the Jinius actions follow the connected account; the dashboard and forecast still show all invoices together |

All names, amounts and dates in the sample data are made up.

## Where the rest lives

```
backend/    Go API. backend/README.md: settings, the endpoint table (the API contract), emails, tests, code layout
web/        Next.js frontend. web/README.md: run, pages
db/         PostgreSQL schema (migrations), sample data, tests. db/README.md: setup, conventions, what the database computes
docs/       pitch.md (pitch and business model), jinius.md (the Jinius integration), data-model.md (data model and decisions), testing.md, google-signin.md
.env.example      every setting, with comments (copy to .env, never commit .env)
```

## Licence

Released under [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/), as the hackathon rules require.
