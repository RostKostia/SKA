# Kerdos backend (Go prototype)

A JSON API over the PostgreSQL schema in [`../db`](../db). It runs the whole demo with mock adapters, so it needs no keys: chat invoicing, reminders, the cash forecast, "Get €800 now" and the client's pay page. Claude, real email (SMTP) and the BoC sandbox switch on through settings.

Go 1.22+, standard library plus one dependency (`github.com/jackc/pgx/v5`, the PostgreSQL driver).

## Run it

1. Start the database and load the sample data, as in [`db/README.md`](../db/README.md) (start, migrate, seed).
2. Copy `.env.example` to `.env` in the repo root, and set `KERDOS_DATABASE_URL` with your `KERDOS_DB_PASSWORD`.
3. From `backend/`:

   ```sh
   go mod tidy                # first time only: downloads pgx and writes go.sum
   go run ./cmd/kerdos-api    # listens on :8080
   ```

4. Check: `curl http://localhost:8080/healthz` should give `{"ok":true,"db":"ok",...}`.

The API reads `.env` from `backend/` or the repo root. Real environment variables win.

## The demo through the API

```sh
curl -X POST localhost:8080/api/demo/reset                         # same story every rehearsal
curl localhost:8080/api/forecast                                    # "In 12 days you'll be €800 negative."
# first open an invoice's campaign (its chat): curl -X POST localhost:8080/api/invoices/<id>/campaign   (then post to /api/campaigns/<campaign id>/chat)
curl -X POST localhost:8080/api/campaigns/<campaign id>/chat -d '{"text":"Remind now"}'
curl -X POST localhost:8080/api/demo/skip -d '{"days":3}'           # deposit arrives, Andreas gets a firm reminder
curl -X POST localhost:8080/api/financing/offers                    # €800 against Kostas, Elena and Andreas
curl -X POST localhost:8080/api/financing/offers/<offer id>/accept  # the warning clears
curl localhost:8080/api/pay/<pay token>                             # the client's page (token is in the invoice's payment_link_url)
curl -X POST localhost:8080/api/pay/<pay token>                     # "Pay now"
```

On Windows PowerShell, see [Windows (PowerShell)](../project-description.md#windows-powershell) in the project description: commands with `<` need `cmd /c`, and `curl` needs `Invoke-RestMethod` or `curl.exe`.

## Settings

| Variable | Default | What it does |
|---|---|---|
| `KERDOS_DATABASE_URL` | `postgres://kerdos:kerdos@127.0.0.1:5432/kerdos?sslmode=disable` | The database |
| `KERDOS_HTTP_ADDR` | `:8080` | Where the API listens |
| `KERDOS_PUBLIC_URL` | `http://localhost:3000` | The frontend. Pay links point to `<this>/pay/<token>`; BoC consent returns to `<this>/settings` (not built in the web app yet) |
| `KERDOS_DEMO` | `1` | Enables `/api/demo/skip` and `/api/demo/reset`. Set it to `0` outside the demo |
| `KERDOS_SEED_FILE` | `../db/seed/sample.sql` | What reset loads |
| `KERDOS_MOCKUP_DIR` | `../mockup` | The clickable mockup, served at `/mockup/` (and `/` redirects there) when the folder exists. `off` turns it off |
| `KERDOS_AUTH` | `dev` | `dev`: no sign-in, every request acts as the owner (handy for curl and tests). `accounts`: sign-in required, see [Accounts and sign-in](#accounts-and-sign-in) |
| `KERDOS_WORKER_INTERVAL` | `1m` | How often the worker queues due reminders and sends emails |
| `KERDOS_MOCK_FINANCING_FEE_BP` | `150` | The sample fee on simulated offers (1.5%) |
| `ANTHROPIC_API_KEY` | empty | When set, Claude reads chat messages. Empty, or any failure, falls back to the rule-based parser |
| `ANTHROPIC_MODEL` | `claude-haiku-5-5` | |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASSWORD`, `SMTP_FROM` | empty, `587` | Real email. For Gmail use `smtp.gmail.com` with an app password. Empty means emails are only logged. A send gives up after 10 s to connect, 30 s in all |
| `KERDOS_BANK` | `mock` | `boc` uses the BoC sandbox, with the `BOC_*` settings below |
| `BOC_BASE_URL`, `BOC_CLIENT_ID`, `BOC_CLIENT_SECRET`, `BOC_REDIRECT_URI` | sandbox URL | `BOC_REDIRECT_URI` must be `http://localhost:8080/api/bank/callback`, registered exactly like that on the BoC portal |
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | empty | "Continue with Google". Empty means email and password only |
| `JINIUS_BASE_URL` | `https://api.integration.platform.cy` | Jinius's integration environment |
| `JINIUS_PRODUCTION_URL` | empty | Jinius's production API address. The integration guide does not publish it, so production can be chosen only when this is set |
| `GOOGLE_REDIRECT_URI` | `http://localhost:8080/api/auth/google/callback` | Must be listed exactly like that under the Google client's authorized redirect URIs |
| `KERDOS_TOKEN_KEY` | empty | 32 random bytes in base64 (`openssl rand -base64 32`). Encrypts the stored Google Drive access and each user's Jinius client secret. Empty means no export to Google Sheets and nobody can connect a Jinius account. Changing it means each owner connects Google Drive again |

## Endpoints

All bodies are JSON. Money is in integer cents (`*_cents`) and dates are `YYYY-MM-DD`. Errors look like `{"error":{"code":"…","message":"…"}}`, with codes such as `not_found`, `no_shortfall`, `already_reminded_today`, `already_decided` and `not_failed`.

| Method and path | What it does |
|---|---|
| `GET /healthz` | Database, bank, mailer and demo status |
| `GET /api/auth/status` | **Public.** `mode` (`dev` or `accounts`), `needs_setup` (nobody can sign in yet), `google`, and the signed-in `user` or null |
| `POST /api/auth/signup {name, email, password, invite}` | **Public.** Creates an account and signs in. Needs an invitation token, except for the very first account, which becomes the owner |
| `POST /api/auth/login {email, password}` · `POST /api/auth/logout` | **Public.** Sign in (wrong passwords are rate-limited) and out. Signing in sets the `kerdos_session` cookie |
| `GET /api/auth/google/start?return_to=&invite=` · `POST /api/auth/google/start {return_to, invite}` | **Public.** Continue with Google: a redirect, or `{url}`. `return_to` must be on `KERDOS_PUBLIC_URL` or this server |
| `GET /api/auth/google/callback` | **Public.** Google comes back here; the browser then goes to `return_to?login_code=…`, or `?auth_error=…&auth_message=…` |
| `POST /api/auth/exchange {code}` | **Public.** Swaps the one-time `login_code` for a session |
| `GET /api/auth/invites/{token}` | **Public.** Who an invitation is for, for the sign-up page |
| `POST /api/auth/logout-everywhere` | Ends every session of the signed-in user |
| `GET /mockup/` | The clickable mockup, running on this API (same origin, so no CORS) |
| `GET /api/me` · `PATCH /api/me {name, email, current_password}` | The signed-in user, with `has_password` and `google_linked`. Changing the email of an account with a password needs that password |
| `POST /api/me/password {current_password, new_password}` | Changes the password (or sets a first one for a Google-only account) and signs out the other sessions |
| `POST /api/me/google/link {return_to}` → `{url}` · `DELETE /api/me/google` | Links a Google account, or disconnects it (only with a password, so nobody locks themselves out) |
| `GET /api/team` · `POST /api/team/invites {email, name}` · `DELETE /api/team/invites/{id}` · `DELETE /api/team/members/{id}` | **Owner only.** Members and open invitations; invite (emails the link and returns it as `link`), cancel an invitation, remove a member |
| `GET /api/exports/sheets` | **Owner only.** Export status: `available` (the server is set up, else `problem` says what's missing), `connected`, `google_email`, `spreadsheet_url`, `last_exported_at` |
| `POST /api/exports/sheets` | **Owner only.** Writes the books into the owner's spreadsheet (created on the first export) and returns `{url, spreadsheet_id, created, google_email, as_of, tabs}`. `409 google_drive_not_connected`: connect first |
| `POST /api/exports/sheets/connect {return_to}` → `{url}` · `DELETE /api/exports/sheets/connect` | **Owner only.** Asks Google for Drive access (the browser comes back to `return_to?google=drive_connected`, or `?auth_error=…`), or forgets it |
| `GET /api/imports/sheets` | **Owner only.** Import status: `available`, `connected` (Google Drive, the same connection as the export), `template_url`, `last_imported_at` |
| `POST /api/imports/sheets/template` → `{url, created}` | **Owner only.** Creates the owner's import spreadsheet, or adds back any tab that was deleted. Data already typed in is never touched |
| `POST /api/imports/sheets/preview` | **Owner only.** Checks every row, writes the outcome into the sheet's "Kerdos result" column and returns `{ready, preview_token, tabs, rows}`. Changes nothing in Kerdos |
| `POST /api/imports/sheets/apply {preview_token}` | **Owner only.** Imports exactly what that preview showed, all or nothing. `409 import_changed` if the sheet or Kerdos changed since, `409 import_has_errors` while any row has an error |
| `POST /api/imports/csv/preview {content}` · `POST /api/imports/csv/apply {content, preview_token}` | **Owner only.** The same import from a CSV file, without Google. The first row says what the file holds. Apply imports only if the content still gives the preview's plan |
| `GET /api/imports/csv/template?kind=clients\|payments\|cashflows` | **Owner only.** An empty import file: just the column names |
| `GET /api/dashboard` | Side panel: balance, forecast headline and points, who owes what, action plan |
| `POST /api/invoices/{id}/campaign` | Open the invoice's reminder campaign, making it if there is none: `{campaign, created}`. One campaign per invoice, and each campaign has exactly one chat |
| `GET /api/campaigns/{id}/chat` · `POST /api/campaigns/{id}/chat {text}` | That campaign's chat history; send a message. Chat history; send a message. Replies carry a `card` (`invoice`, `reminder`, `warning`, `offer`, `financed`, `paid`, `need_details`, `suggestions`) and the card's current `invoice` "Remind now" with no name reminds the campaign's own invoice. There is no route that lists every chat |
| `GET /api/invoices?direction=receivable\|payable&status=overdue…` | Invoices with `display_status`, `outstanding_cents`, `is_financed` |
| `POST /api/invoices {counterparty_id, lines[]}` | Manual invoice. It is sent at once, like chat invoices. The reply's `email` is the copy's real outcome (`sent`, or `failed` with an `error`) |
| `GET /api/invoices/{id}` | One invoice with its lines, payments and emails |
| `POST /api/invoices/{id}/remind` | Manual reminder: the next overdue one, or a nudge before the due date. One per day. Returns the email with its real `status`; if today's reminder failed, this sends it again |
| `POST /api/invoices/{id}/cancel` | Cancel an open invoice; its number is not reused |
| `GET /api/counterparties` · `POST /api/counterparties {name, email, aliases}` | Clients and suppliers |
| `GET /api/debtors` | Who owes what (open, non-financed invoices) |
| `GET /api/forecast?horizon=30` | Daily points, events (each with a `category`: `Income`, the bill's or cash flow's spending category, or `Uncategorised`), `shortfall`, `headline`, `method` |
| `GET /api/estimate?months=6` | The spending estimate, advice only (nothing else reads it). `months` is the history it learns from: 6 (default), 12, 18 or 24; anything else is a 400. `status` is `collecting` until there are that many full months of bank history (`months_have`, at most 24, and `months_needed`), then `ready`. `history_months`, `history_options`, `hard_points` (the 30-day Forecast), `events` (its known money in and out over all 90 days, with categories, so the page can leave categories out), `band` (90 days of `low_cents`/`high_cents`), `costs` (predicted spending with `rhythm`, `reason`, `late`), `covered` (predicted costs a known bill or cash flow replaces), `lowest`, `method`. Rules: `estimate_costs()` in `db/migrations/000012_estimate_rules.up.sql` |
| `POST /api/financing/offers` · `GET …/{id}` · `POST …/{id}/accept` | Offer to cover the shortfall; accepting works once and pays out (simulated) |
| `GET /api/messages?invoice_id=&kind=` | The email log |
| `POST /api/messages/{id}/retry` | Send a failed email again, at once (after fixing the SMTP settings, say). Only `failed` emails |
| `GET /api/reminders/settings` | The reminder policy and the email templates |
| `GET /api/reminders/mine` · `PUT /api/reminders/mine` | The signed-in user's own reminder schedule (days before the due date, on the due date, first and repeat days after, maximum, timezone, quiet hours) and their four reminder wordings |
| `PUT /api/reminders/templates` · `DELETE /api/reminders/templates?kind=&tone=` | Save or reset one wording. `{{customerName}}`, `{{invoiceNumber}}`, `{{amount}}`, `{{currency}}`, `{{dueDate}}`, `{{daysOverdue}}` only; any other placeholder is refused |
| `POST /api/reminders/preview` · `POST /api/reminders/test` | A wording filled in with sample values (with an HTML-escaped copy), and the same emailed to the signed-in user |
| `GET /api/reminders/schedule` | Every open receivable's frequency, whose setting it follows, whether its text is custom, and its next reminder or why none is left |
| `PUT /api/invoices/{id}/reminders` · `DELETE ...` · `POST /api/reminders/apply` | One invoice's own schedule and wording, resetting it, and the same change for many invoices at once (all or nothing) |
| `GET /api/unsubscribe/{token}` · `POST /api/unsubscribe/{token}` | **Public.** The opt-out link in every reminder email: which client it is for, and opting out |
| `POST /api/demo/skip {days}` · `POST /api/demo/reset` | The demo's "Skip time", and a reset to the sample story. Reset keeps accounts; with `KERDOS_AUTH=accounts` only the owner may reset |
| `GET /api/pay/{token}` · `POST /api/pay/{token}` | **Public.** The client's invoice page and "Pay now": a payment through Jinius OneBank, which counts only once Jinius reports it completed (mock until the real client exists) |
| `POST /api/pay/{token}/declare` | **Public.** "I already paid" (Jinius `markAsPaid`): records the claim for the issuer; the invoice stays unpaid |
| `GET /api/payment-declarations` | The declared payments waiting for the issuer |
| `POST /api/payment-declarations/{id}/accept` · `.../decline` | The issuer's answer (`acceptPayment` / `declinePayment`). Only accepting pays the invoice |
| `GET /api/payment-suggestions` | Bank statement lines that look like an open invoice's payment: hints only |
| `POST /api/bank/connect` → `{authorize_url}` · `GET /api/bank/callback` · `POST /api/bank/sync` | BoC consent and sync, with `KERDOS_BANK=boc` |

## Getting paid: only confirmed payments

Kerdos never records money as received, or an invoice as paid, on the user's say-so alone. An invoice becomes Paid only when the other side confirmed it, in one of three ways:

1. **Jinius OneBank.** The payer pays (`POST /v3/invoices/{id}/payments`) and Jinius reports the payment completed (`GET /v3/payments/{id}`). A pending payment is checked again by the worker; a rejected one changes nothing.
2. **Declared and accepted.** The payer declares a manual payment (`markAsPaid`) and the issuer accepts it (`acceptPayment`). If the issuer declines (`declinePayment`) the invoice stays unpaid.
3. **Jinius says Paid.** The worker's sync of open invoices (`GET /v3/invoices/{id}`) books the payment when Jinius reports the invoice Paid (and cancels it when Jinius reports it Voided).

Kerdos never calls Jinius's issuer-only `setAsPaid` endpoints. A bank statement line only ever becomes a *suggestion* (`payment_suggestions`, shown as "Bank match" on the invoices page); it never becomes a payment.

The rule is enforced in three places: one Go function (`recordPayment`) inserts payments and only the three flows call it (`TestOnlyConfirmedFlowsRecordPayments` reads the source to prove it); every payment row carries its `basis` and its evidence; and database triggers refuse a payment without a basis, a hand-made `paid` status, and any change to a recorded payment. The old manual methods `cash` and `other` are gone. The sample data is the one exception: it is marked `demo_seed`, which only the seed loader may use.

## Reminders per user

Each user sets how reminders go out for the invoices they created (`invoices.created_by`; invoices from before belong to the owner) and can edit the wording. One invoice can override both. Without any of that the company's policy and templates apply, exactly as before. The order is: the invoice's override, then its owner's settings, then the company policy.

- **Schedule.** Days before the due date, optionally the due date itself, then a first reminder and a repeat every N days after, up to a maximum. `internal/remind` calculates the next one (`NextReminder`) and is covered by unit tests.
- **Timezone and night.** Automatic reminders wait out the owner's quiet hours (default 21:00 to 08:00, Asia/Nicosia) and go out in the morning. Manual "Remind now" is not held back.
- **Stop rules.** A reminder is dropped right before sending if the invoice was paid, voided (cancelled) or financed, or the client opted out. A reminder slot is never sent twice (its dedupe key). `outbound_messages` is the log.
- **Opt-out.** Every reminder email ends with a link to `/unsubscribe/{token}`; opting out stops reminders to that client.

## Connecting a Jinius account

Jinius has no user login: it uses OAuth2 client credentials. In the profile a user enters the environment (integration or production), the client id and the client secret. On save the server requests a token (`POST /oauth/token`, form-urlencoded, `grant_type=client_credentials`) and only if Jinius accepts it stores the connection. The secret is encrypted with AES-256-GCM (`internal/sealed`, key from `KERDOS_TOKEN_KEY`); it never reaches the browser (reads return `secret_mask`), logs, the audit log or the database in plain text. Disconnecting deletes it.

The server keeps the access token and asks for a new one a minute before it expires (5 minutes when the answer has no `expires_in`), so a connected user never enters credentials again, even after a restart (`App.JiniusToken` decrypts the stored secret). TODO: the legal entity the account belongs to is not shown yet, because the integration reference does not say how to ask for the account's own entity.

## Emails

Every email is a row in `outbound_messages`, which is both the log and the send queue. Just before sending, Kerdos checks the invoice again: an email for a cancelled invoice is never sent, and neither is a reminder for an invoice that has been paid or financed. Those rows become `cancelled`, with the reason in `error`.

Chat only says an email went out once the mail server accepted it. If it failed, the reply says why (a refused Gmail login, for example), and `POST /api/messages/{id}/retry` sends it again. A failed email stays `failed` until you retry it; nothing resends it on its own.

## Accounts and sign-in

With `KERDOS_AUTH=accounts`, every `/api` route except the public ones above needs a session. There is one business:

- **The first account becomes the owner.** While nobody can sign in, `GET /api/auth/status` says `needs_setup`, and the first sign-up (password or Google) takes over the seed's placeholder owner. So create the owner account as soon as you turn accounts on, before anyone else can reach the server.
- **Everyone else joins by invitation.** The owner invites an address from the Team page. Kerdos emails a link that works once, for 7 days, and only for that address. Someone using Google with that verified address can join without the link.
- **Password or Google, or both.** Passwords are stored as PBKDF2-SHA256 hashes (600,000 iterations). Google sign-in uses the authorization code flow with PKCE, asks only for name and email, and links to an existing account with the same verified address.
- **Sessions** are random tokens, stored as hashes, valid for 30 days. The browser gets an httpOnly `kerdos_session` cookie (SameSite=Lax), and the API refuses state-changing requests that a browser sends from another website. The web app's server forwards the cookie; other clients can send `Authorization: Bearer <token>`.
- **Removing a member** stops them signing in and ends their sessions. Their history stays. Invited back, they get their old account.

To turn on Google sign-in (the full guide, with what the buttons do when it is off, is in [docs/google-signin.md](../docs/google-signin.md)):

1. In the Google Cloud console, open Google Auth Platform, register the app if asked, then go to Clients, choose Create client and pick Web application.
2. Under Authorized redirect URIs, add `http://localhost:8080/api/auth/google/callback` exactly (it can take a few minutes to apply).
3. Copy the client ID and secret into `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET` in `.env`. The secret is shown only once.
4. While the app is in testing, add the team's Google accounts as test users (on the Audience page).

## Export to Google Sheets

`POST /api/exports/sheets` writes the books into a Google spreadsheet in the owner's own Drive, for their accountant. In the web app, the owner finds it on the Account page, in the Google Sheets card.

- **One spreadsheet per owner, rewritten on every export.** The first export creates "Kerdos · <business> · accounts"; later ones rewrite its Kerdos tabs with the figures as they are now. Tabs someone else adds are never touched, and a Kerdos tab that was deleted comes back. Each Kerdos tab has a warning-only lock, so nobody types into it by accident. If the spreadsheet was deleted or put in the trash, the next export makes a new one.
- **The tabs:** About (what the figures are and as of when), VAT by quarter, Sales, Purchases, Payments, Clients & suppliers, Bank accounts, Bank transactions, Forecast (30 days), Cash flows and Financing. Sales and Purchases have one row per invoice line with net, VAT and gross. Drafts and cancelled invoices are listed without amounts, so the numbering has no gaps. VAT by quarter counts sent and paid invoices by issue date.
- **Numbers stay numbers.** Amounts and dates are written as typed values (euros with two decimals, `dd/mm/yyyy`), and text is always text: a client called `=HYPERLINK(…)` can't run as a formula. All tabs come from one database snapshot, so they agree with each other.
- **Access.** Only the owner (role `admin`) can export. Google is asked for `drive.file` only, so Kerdos can open the files it created and nothing else in the Drive. The refresh token is stored AES-GCM encrypted with `KERDOS_TOKEN_KEY` and refreshed automatically; removing a member deletes their stored Google access.
- **When Google says no,** the API says why: `google_drive_not_connected` (connect first, or again after the access was revoked or expired), `drive_not_granted` (the Drive box was unticked on Google's consent screen), `google_failed` with Google's own message (for example, which API to turn on), `google_unreachable`, `export_running` (a second click while one runs), `sheets_off` (the server isn't set up). Nothing falls back to a mock: the demo doesn't depend on it.

To turn it on, on top of Google sign-in above:

1. In the same Google Cloud project, open APIs & Services and enable the **Google Sheets API** and the **Google Drive API**.
2. In Google Auth Platform, on the Data access page, add the scope `https://www.googleapis.com/auth/drive.file`.
3. Set `KERDOS_TOKEN_KEY` in `.env` (`openssl rand -base64 32`, or in PowerShell 7: `[Convert]::ToBase64String([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))`) and restart. The start-up log line shows `sheets=true`.

While the Google app is in testing, only its test users can connect, and Google expires the access after 7 days: the next export then answers `google_drive_not_connected` and the owner connects again.

Through the API (dev mode, so no session is needed):

```sh
curl -X POST localhost:8080/api/exports/sheets/connect -d '{"return_to":"http://localhost:8080/mockup/"}'   # open the url, allow Drive
curl -X POST localhost:8080/api/exports/sheets                                                           # {"url":"https://docs.google.com/…", …}
```

## Import from Google Sheets

Clients and suppliers, payments received and planned cash flows can be typed into a Google spreadsheet and imported. In the web app, it's in the Google Sheets card on the Account page.

1. `POST /api/imports/sheets/template` creates "Kerdos · <business> · import" in the owner's Drive. It uses the export's Google Drive connection (`drive.file` is enough, because Kerdos created the file). Its tabs are How to import, Clients & suppliers, Payments and Cash flows. Row 1 has the column names (hover them for what to type), dropdowns for the fixed choices, and a "Kerdos result" column.
2. `POST /api/imports/sheets/preview` reads every row and writes the outcome into its Kerdos result cell: Will add, Will update (and what), No change, Skipped (already in Kerdos) or Error (and why). Nothing changes in Kerdos.
3. `POST /api/imports/sheets/apply {preview_token}` reads and checks the sheet again in one transaction. It imports only if the result is the same plan the preview showed and no row has an error, so a sheet edited after the preview, a double click or a second apply does nothing. The result cells then say Added or Updated, with the time.

The rules:

- **Clients and suppliers** are matched by name (case doesn't matter). Filled-in cells update an existing one; empty cells leave it as it is. Other names are added to the names the chat recognises.
- **Payments** must belong to an invoice already in Kerdos that was sent, found by number (with the client or supplier's name when two invoices share a number). A payment can't be more than is still owed (rows for the same invoice count together), dated after today, or dated before the invoice. A payment that's already recorded (same invoice, date, amount and reference) is skipped. **Nothing is emailed:** the database marks a fully paid invoice paid and cancels its queued reminders, as for any payment.
- **Cash flows** need a label, in or out, an amount and a next date that isn't in the past. They're stored with `source = 'import'` and count in the forecast at once. The same cash flow twice is skipped.

### From a CSV file

The same import works from a CSV file, with no Google connection: the web app has a drop zone on the Invoices page and in the Google Sheets card. One file holds one kind of data, recognised by its first row: the column names of one import tab (the templates from `GET /api/imports/csv/template` have them). Commas or semicolons both work (Excel saves with semicolons in many European locales), and so do a UTF-8 byte order mark and the "Kerdos result" column from the sheet. The checks, the preview and the all-or-nothing apply are the same as for the sheet. At most 700 KB per file.

## Connecting the BoC sandbox

With `KERDOS_BANK=boc` and the `BOC_*` settings in `.env` (see `.env.example`), Kerdos reads a BoC sandbox account through the Accounts API:

1. `curl -X POST localhost:8080/api/bank/connect` returns an `authorize_url`. In PowerShell: `Invoke-RestMethod -Method Post http://localhost:8080/api/bank/connect`.
2. Open that link in a browser and sign in with BoC's sandbox test user (`BOC_SANDBOX_USERNAME` and `BOC_SANDBOX_PASSCODE` in `.env.example`). Then approve the accounts.
3. BoC sends the browser back to `/api/bank/callback`. Kerdos activates the subscription, saves the accounts (the first current account becomes the primary one) and syncs the balance and the last 90 days of the statement. An incoming payment that mentions an invoice number marks that invoice paid.
4. The backend then redirects to `KERDOS_PUBLIC_URL/settings?bank=connected` (or `?bank=error`). The web app has no `/settings` page yet, so you'll see "not found" there, but the connection is already saved.
5. `POST /api/bank/sync` fetches again whenever you want. Nothing syncs on its own.

The consent lasts 180 days. Once connected, the forecast starts from the sandbox balance, so the demo's "€800 negative" numbers change. `POST /api/demo/reset` removes the connection and goes back to the sample story. For the 2-minute demo, use `KERDOS_BANK=mock`.

## Layout

```
cmd/kerdos-api/      main: settings, adapters, worker, HTTP server
internal/app/        business operations and SQL (accounts, chat, invoices, reminders, forecast, financing, demo, pay page, bank)
internal/httpapi/    routes, JSON, errors; demo_test.go walks the whole demo through the API
internal/parse/      rule-based chat parser (the mockup's rules, plus intents)
internal/ai/         Claude parser (tool use) with automatic fallback to the rules
internal/boc/        BoC PSD2 client: token, subscription consent, accounts, balance, statement
internal/auth/       password hashing (PBKDF2) and random tokens
internal/google/     Sign in with Google (OpenID Connect, PKCE), and Google Drive access for the Sheets export
internal/sheets/     Google Sheets client for the export; sheetstest/ is an in-memory fake Google Sheets and Drive
internal/sealed/     AES-GCM encryption of stored Google tokens and Jinius secrets (KERDOS_TOKEN_KEY)
internal/jinius/     invoice delivery interface; mock only (no public Jinius e-invoicing docs)
internal/mail/       log-only mailer and SMTP mailer
internal/money/      euro formatting and parsing, in cents
```

The rules live in the database (`invoice_overview`, `reminders_due`, `forecast_*`, `accept_financing_offer`; see `db/README.md`), so the API and the SQL test in `db/tests/demo_story.sql` can't disagree.

## Tests

Everything, offline, in about 45 seconds: `bash scripts/test.sh` (see [docs/testing.md](../docs/testing.md)). The commands below run the Go part by hand.

```sh
go test ./...                                  # unit tests: parser, money, Claude fallback, BoC client, SMTP against a fake mail server, passwords, Google sign-in, token encryption, Sheets cells
```

The end-to-end test resets the database it is given, so point it at a separate one:

```sh
docker compose -f db/compose.yaml --env-file db/.env exec -T db createdb -U kerdos kerdos_test
docker compose -f db/compose.yaml --env-file db/.env exec -T db psql -U kerdos -d kerdos_test -v ON_ERROR_STOP=1 < db/migrations/000001_init.up.sql
docker compose -f db/compose.yaml --env-file db/.env exec -T db psql -U kerdos -d kerdos_test -v ON_ERROR_STOP=1 < db/migrations/000002_accounts.up.sql
docker compose -f db/compose.yaml --env-file db/.env exec -T db psql -U kerdos -d kerdos_test -v ON_ERROR_STOP=1 < db/migrations/000003_sheets_export.up.sql
docker compose -f db/compose.yaml --env-file db/.env exec -T db psql -U kerdos -d kerdos_test -v ON_ERROR_STOP=1 < db/migrations/000004_sheets_import.up.sql
docker compose -f db/compose.yaml --env-file db/.env exec -T db psql -U kerdos -d kerdos_test -v ON_ERROR_STOP=1 < db/migrations/000005_theme.up.sql
docker compose -f db/compose.yaml --env-file db/.env exec -T db psql -U kerdos -d kerdos_test -v ON_ERROR_STOP=1 < db/migrations/000006_confirmed_payments.up.sql
docker compose -f db/compose.yaml --env-file db/.env exec -T db psql -U kerdos -d kerdos_test -v ON_ERROR_STOP=1 < db/migrations/000007_user_reminders.up.sql
docker compose -f db/compose.yaml --env-file db/.env exec -T db psql -U kerdos -d kerdos_test -v ON_ERROR_STOP=1 < db/migrations/000008_campaign_chats.up.sql
docker compose -f db/compose.yaml --env-file db/.env exec -T db psql -U kerdos -d kerdos_test -v ON_ERROR_STOP=1 < db/migrations/000009_jinius_connections.up.sql
KERDOS_TEST_DATABASE_URL="postgres://kerdos:<password>@127.0.0.1:5432/kerdos_test?sslmode=disable" go test ./internal/httpapi/
```

The end-to-end tests are `demo_test.go` (the whole demo), `email_test.go` (failed and retried emails, cancelled invoices, reminders that fail) `accounts_test.go` (sign-up, sign-in, invitations, the account page, the team, and Google sign-in against a fake Google) and `sheets_test.go` (connecting Google Drive and exporting to a fake Google Sheets: the tabs and their numbers, rewriting without touching the accountant's own tabs, token refresh, a trashed spreadsheet, revoked access) and `sheets_import_test.go` (the import template, previews with every kind of error, apply, and the guards against a changed sheet or a second apply), with the CSV import in the same file.

The BoC client is tested against a fake server that replays the sample responses from the BoC documentation, including transactions with no `dcInd`. It has not been run against the live sandbox yet.

## Real, simulated, not built yet

- **Real:** the database rules; accounts with email and password or Google sign-in; chat parsing (rules, or Claude with a key); email over SMTP, with each email's real outcome reported; BoC consent, balance and statement sync, with incoming payments matched by invoice number (not yet run against the live sandbox); the export to and import from Google Sheets (tested against a fake Google, not yet against the real one).
- **Simulated:** Jinius delivery (the payment link is Kerdos's own pay page); Jinius's payments, payment statuses and invoice statuses (a mock stands in; the real client's field mapping is a TODO); "Pay now" (no signed BoC payment initiation yet); financing offers and payout; the bank movements during "Skip time" in mock mode.
- **Not built yet:**
  - The Gmail API (SMTP works with Gmail meanwhile), and roles beyond owner and member
  - XLSX export (the web app builds its CSV export from `GET /api/invoices`), and a Sheets export button in the web app (the API is ready)
  - Budget and category endpoints
  - BoC payment initiation
  - `api/openapi.yaml`, which the frontend spec expects: this README's endpoint table is the contract until then
