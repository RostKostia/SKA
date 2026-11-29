# Kerdos

**Kerdos** (κέρδος, Greek for "profit") is an invoicing and collections service built into the bank's app. It helps small businesses in Cyprus get paid on time and see cash gaps before they happen. You type one sentence, and AI turns it into an invoice. Kerdos issues it as an e-invoice on Jinius, emails it with a PDF and a pay link, and keeps reminding the client until they pay.

Built by team Kerdos at the Bank of Cyprus Fintech Hackathon 7.0 (27–29 November 2026, Nicosia), track #4: Fintech for SMEs & Entrepreneurship.

## What it does

- **Invoice in one sentence:** "Invoice Kostas, 3 hours at €40" becomes an invoice. Claude reads the message.
- **Invoice form:** an invoice form with a VAT rate on every line (19, 9, 5, 3, 0%, exempt and the other Jinius categories), each line rounded on its own, and serial numbers that are never reused.
- **E-invoicing through Jinius:** invoices are issued on Jinius with their PDF attached. Jinius statuses (approved, paid, rejected, voided) come back every 15 minutes. Invoices already on Jinius can be imported, both the ones you issued and the ones you received.
- **Reminders that get firmer:** polite, then firm, then final. Every reminder carries the invoice PDF and a pay link.
- **Bills:** a supplier's invoice is paid from the app. The balance updates, and Jinius is told.
- **Stars:** a client who pays early earns stars. Stars buy a discount on their next bill.
- **Cash forecast:** "In 12 days you'll be €800 negative." It combines the bank balance, upcoming bills, and each unpaid invoice on the day *that client* usually pays. It comes with a spending estimate by category.

## Run it

You need Docker and Node.js 20+. Every outside service has a mock, so no keys are needed to try it. The full setup, including Windows, is in [project-description.md](project-description.md#quick-start).

## Documents

- [project-description.md](project-description.md): the idea, how it fits together, setup, integrations and status
- [docs/pitch.md](docs/pitch.md): the pitch and the business model
- [docs/jinius.md](docs/jinius.md): how Kerdos uses the Jinius API
- [docs/data-model.md](docs/data-model.md): the data model and the decisions behind it

## Licence

Released under [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/).
