# Jinius e-invoicing

Kerdos issues every receivable invoice on Jinius (Kerdos → Jinius) and emails it with a PDF of the same form. The PDF also goes with every reminder.

## Turn it on

In `.env` (never commit it):

```
JINIUS_BASE_URL=https://api.integration.platform.cy
JINIUS_CLIENT_ID=...            # Jinius → Settings → Developer → Create
JINIUS_CLIENT_SECRET=...
# KERDOS_JINIUS=mock            # force the mock even with the keys set
# JINIUS_ISSUER_VAT=...         # only if Jinius doesn't say which company the keys belong to (two of three)
# JINIUS_ISSUER_TIC=...
# JINIUS_ISSUER_REG=...
# KERDOS_JINIUS_SYNC_INTERVAL=15m
```

With the client id and secret set, the API logs `jinius=jinius` at start. Without them it logs `jinius=mock`, and the demo works as before.

Then run `migrate up` once (it adds `000013_jinius_einvoice`).

## What happens

1. **Serial number.** `next_invoice_number()` gives `KRD-YYYY-NNNN`, atomic per year, never reused. It is the Jinius `documentNumber`. If the same number is sent twice, Jinius answers 409 and Kerdos uses the invoice it already has.
2. **VAT.** Each line has a Jinius category: `NineteenPercent`, `NinePercent`, `FivePercent`, `ThreePercent`, `None` (0%), or the exempt ones (`Exempted`, `ReverseCharge`, `ExportItem`, `EeaIntraCommunity`, `OutsideVatScope`). Exempt lines carry a `vatExemptionReason`. The rounding is the database's: net = round(qty × price), VAT = round(net × rate), half away from zero, per line. Totals are sums of lines. This is within Jinius's tolerance of 1 cent per line. `lineTotal` = net + VAT and `initial` = net, with no discounts.
3. **Parties.** The issuer (us) comes from Jinius: the token's claims, then `GET /v3/legalEntities`. Kerdos copies it into the company settings, and a VAT number there means VAT registered. The recipient needs at least **two** of VAT number, TIC and registration number, and Jinius must know them. Set them on the invoice page ("… on Jinius"). Kerdos checks them there and fills the address.
4. **Send.** `POST /v3/invoices`, then `POST /v3/invoices/{id}/attachPdf`, then the email with the PDF. A client that isn't on Jinius gets the email and PDF only (`jinius_status = email_only`). A Jinius validation error leaves the invoice a draft, with the reason in `jinius_error`. The next sync retries it.
5. **Sync.** Every 15 minutes, and on **Sync with Jinius**, the sync does three things. It refreshes the company details, sends drafts, and reads `GET /v3/invoices/{id}` for each issued invoice. `Paid` books the payment, `Voided` cancels the invoice, and `Rejected` is shown on the invoice.
6. **Paying.** With the real Jinius the client pays inside Jinius, as the recipient, or by bank transfer. The Kerdos pay page says so, because Kerdos (the issuer) can't pay on the client's behalf.

## Where things are

- `backend/internal/jinius/http.go`: the real client. `vat.go` holds the categories and rounding, and `jinius.go` the mock.
- `backend/internal/invoicepdf`: the PDF, using the built-in Helvetica only. Greek and Cyrillic are transliterated.
- `backend/internal/app/einvoice.go`: builds the document and form from the database, and holds the sync job and the client tax details.
- API: `GET /api/invoices/{id}/pdf`, `GET /api/invoices/{id}/form`, `POST /api/jinius/sync`, `GET|PUT /api/counterparties/{id}/tax`.
- Web: `/invoices/new` (the form with VAT per line), `/invoices/{id}` (the form, PDF, client tax details), `/export/invoice-pdf/{id}`.
