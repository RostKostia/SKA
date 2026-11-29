# Kerdos: pitch and business model

The 4-minute pitch for the Bank of Cyprus Fintech Hackathon 7.0 (Track #4, Fintech for SMEs & Entrepreneurship), Sunday 29 November 2026, with slides and a recorded demo video. It also sets out how Kerdos makes money for the bank.

**One-liner:** Type one sentence: Kerdos creates the invoice, sends it and keeps reminding until the client pays, right inside your bank's app.

## Run of show (4:00)

Suggested split: **Sasha** speaks the story parts, **Artem** talks over the demo video and explains the integrations. Artem sits at the laptop from the start, so the video starts without a pause.

| # | Section | Time | Ends at | Speaker | Slide |
|---|---|---|---|---|---|
| 1 | Hook | 0:20 | 0:20 | Sasha | One number: "1 in 4" |
| 2 | Problem | 0:30 | 0:50 | Sasha | Late payments in the EU, three stats |
| 3 | Solution | 0:25 | 1:15 | Sasha | The one-liner and three icons: invoice, remind, paid |
| 4 | Demo video | 1:10 | 2:25 | Artem | Screen recording of the app (backup slide: three screenshots) |
| 5 | Integrations | 0:25 | 2:50 | Artem | BoC API, Jinius, Claude |
| 6 | Business model | 0:35 | 3:25 | Sasha | B2B2C diagram: Bank → Kerdos → SME → client |
| 7 | Future | 0:15 | 3:40 | Sasha | Freelancers on platforms like Fiverr |
| 8 | Close | 0:20 | 4:00 | Sasha | The one-liner and the team |

## Script

Read at a calm pace, about 130 words a minute. Brackets are stage directions, not spoken.

### 1. Hook (0:20), Sasha

> In the European Union, one in four bankruptcies happens for one reason: invoices that were paid late. Not bad products, not a lack of customers. Just money that arrives too late. We are Kerdos, and we make sure small businesses get paid.

### 2. Problem (0:30), Sasha

> Only about half of invoices in the EU are paid on time. Almost half of European companies say late payments hurt them, and the average business-to-business invoice takes about 62 days to be paid. For a café, a plumber or a freelancer in Cyprus, that is two months of rent and salaries paid out of their own pocket. And the tools they use are a Word template, an Excel sheet and awkward phone calls to chase their own clients.

### 3. Solution (0:25), Sasha

> Kerdos is an invoicing and collections service built into your bank's app. You type one sentence, and AI turns it into an invoice. Kerdos sends it with a payment link and keeps reminding the client, politely and then firmly, until they pay. Here it is in the real app.

### 4. Demo video (1:10), Artem

[A screen recording of the working app, played with the sound off; Artem talks over it. The slide after it has three screenshots as a backup in case the video doesn't play. There is no live demo: the app has no pay page yet and the stage shouldn't depend on Wi-Fi or a sandbox. How to record it: see the checklist in [project-description.md](../project-description.md#the-2-minute-demo).]

1. **Chat (0:15).** [The video types "Invoice Kostas €120".]
   > I just type, like I would text a friend: "Invoice Kostas, 120 euros." Claude reads it, finds Kostas in my clients and fills in the invoice.
2. **Invoice email (0:15).** [The email with its payment link.]
   > It goes out at once, with a payment link. No PDF to attach, no email to write.
3. **Remind now (0:15).** [Remind now on Andreas's overdue invoice.]
   > Andreas is late. One tap, and a polite reminder is on its way. The next ones get firmer.
4. **Reminders page (0:15).**
   > Kerdos does this on its own every day: here is every email it sent and the rules it follows.
5. **Debtors (0:10).**
   > And I always see who owes me what, and how late they are.

### 5. Integrations (0:25), Artem

> Under the hood, Kerdos uses three integrations. The Bank of Cyprus open banking API gives us the balance and matches incoming payments to invoices. Jinius sends the e-invoice and the payment link. And Claude understands what the owner types. Each one sits behind a mock, so the product works even when a sandbox is down.

### 6. Business model (0:35), Sasha

> Our model is business to bank to business. The Bank of Cyprus offers Kerdos free inside its app, so every SME client gets it with one tap. The bank earns a small fee on each invoice paid through a Kerdos payment link, just like card acquiring. And it keeps its business clients: once your invoices and your clients' payments run through your bank, you don't move to another one.

### 7. Future (0:15), Sasha

> We start with all small businesses: freelancers, micro and small companies. Next come freelancers who sell on platforms like Fiverr, so their clients can pay them straight into a Bank of Cyprus account.

### 8. Close (0:20), Sasha

> Type one sentence: Kerdos creates the invoice, sends it and keeps reminding until the client pays, right inside your bank's app. We are Sasha, Artem and Kostia. Thank you.

## Business model

**Type:** B2B2C. The bank is the customer and the distribution channel; small businesses are the users.

**Who pays what**

- **Small business:** pays nothing. Kerdos comes free in the Bank of Cyprus app.
- **Bank of Cyprus:** offers Kerdos to its SME clients and earns from it in two ways:
  1. **A fee on each invoice paid through a Kerdos payment link**, similar to card acquiring. *Working assumption, not yet confirmed by the team:* a small percentage of the invoice amount, kept below card acquiring rates so it is cheaper for the business than taking a card payment.
  2. **Retention and deposits.** Invoices, payments and reminders all run through the business's BoC account, so the money lands at BoC and the business has a reason to stay.

**Why the bank wants it**

- More payment volume through BoC accounts and Jinius.
- SME clients who stay, because their invoicing lives in the bank's app.
- A reason for new small businesses and freelancers to open an account with BoC.

**Target users:** all SMEs: freelancers, micro and small businesses in Cyprus. Later: freelancers selling on platforms like Fiverr.

**Dropped:** financing against unpaid invoices ("Get €800 now") is no longer part of the business model or the pitch.

## Competitors

| Today's option | What it lacks |
|---|---|
| Word or Excel invoices | Manual every time, no payment link, no reminders, nobody tracks who paid |
| Xero, QuickBooks | A separate subscription and a separate app built for accountants, not connected to the business's own bank account in Cyprus |
| Chasing by phone or WhatsApp | Awkward, slow and easy to forget; it damages the client relationship |
| **Kerdos** | One sentence to invoice, automatic reminders, payment straight into the BoC account, free inside the bank's app |

## Facts and sources

| Claim in the pitch | Source |
|---|---|
| 1 in 4 bankruptcies in the EU is due to late payment; only about half of invoices are paid on time | European Commission, Late Payment Regulation factsheet, September 2023: https://single-market-economy.ec.europa.eu/system/files/2023-09/SOTEU_factsheet_2023_Late%20Payments%20Regulation_V6.pdf |
| 47% of EU businesses are affected by payment delays; the average B2B payment takes 61.8 days | EU Payment Observatory, 2024: https://single-market-economy.ec.europa.eu/document/download/d3f9aa5a-c33e-40d0-a867-5c0198ee7a75_en |
| 11% of revenue is paid late; 58% of businesses think AI can help | Intrum, European Payment Report 2025: https://www.intrum.com/insights/publications/epr-2025/ |

## Q&A prep

- **"Why a recorded demo, not a live one?"** So that four minutes on stage don't depend on venue Wi-Fi or a sandbox being up. Everything in the video is the real app, and we're happy to run it live on the laptop right after the pitch.
- **"Why would the bank give it away for free?"** Because the bank earns on the payments, not on a subscription, and every invoice paid through Kerdos lands in a BoC account.
- **"What's the fee exactly?"** It is a working assumption: a small percentage per paid invoice, below card acquiring. The bank would set the final number.
- **"Is the bank integration real?"** The BoC sandbox app is registered and its token works; the demo runs on a mock behind the same interface, so it never depends on the sandbox being up. Jinius registration is submitted and waiting for approval.
- **"Why not Xero?"** Xero is a separate tool for accountants. Kerdos is for the owner, in the app they already open every day, and the money goes straight to their bank account.
- **"What stops a client ignoring the reminders?"** Each reminder gets firmer, and the owner sees exactly who owes what, so they can act early.
