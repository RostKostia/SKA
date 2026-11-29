package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RostKostia/SKA/backend/internal/boc"
	"github.com/RostKostia/SKA/backend/internal/jinius"
	"github.com/RostKostia/SKA/backend/internal/money"
)

// How an invoice gets paid. Kerdos never records money as received, or an invoice as paid, on the
// user's say-so alone: the other side has to confirm. A payment row is inserted by recordPayment and
// nowhere else, and recordPayment is called by exactly three flows:
//
//  1. settleOneBank: the payer paid through Jinius OneBank (POST /v3/invoices/{id}/payments) and
//     Jinius reported the payment completed (GET /v3/payments/{id}).
//  2. acceptDeclaration: the payer declared a manual payment (markAsPaid) and the issuer accepted it
//     (acceptPayment). If the issuer declines (declinePayment) the invoice stays unpaid.
//  3. applyJiniusPaid: Jinius itself reported the invoice as Paid on a sync.
//
// Kerdos never calls Jinius's issuer-only setAsPaid endpoints, and a bank statement line is only ever
// a suggestion (payment_suggestions). The database backs this up (migration 6: payments.basis, its
// evidence constraints and guard triggers), and TestOnlyConfirmedFlowsRecordPayments checks the
// source.
const (
	basisOneBank  = "jinius_onebank"
	basisDeclared = "declared_and_accepted"
	basisSync     = "jinius_sync"
)

type paymentIn struct {
	InvoiceID      string
	AmountCents    int64
	Basis          string
	Method         string
	ExternalID     string // the Jinius payment or invoice id: the evidence for the Jinius flows
	DeclarationID  string // the accepted declaration, for flow 2
	BankTxID       any    // the simulated bank movement, mock bank only
	UserID         string // who paid, for a bill: they earn the stars
	StarRedemption string // the used discount a star_discount payment books
	StarsOn        int64  // what the stars are worked out on, when that is more than the amount (cash plus a star discount)
}

// recordPayment is the only place that inserts a payment.
func (a *App) recordPayment(ctx context.Context, tx *sql.Tx, in paymentIn) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `INSERT INTO payments (invoice_id, amount_cents, method, bank_transaction_id, provider, external_id, basis, declaration_id, star_redemption_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id::text`,
		in.InvoiceID, in.AmountCents, in.Method, in.BankTxID, a.Deliverer.Name(), nullable(in.ExternalID), in.Basis, nullable(in.DeclarationID), nullable(in.StarRedemption)).Scan(&id)
	if err != nil || in.Basis == "star_discount" { // a discount earns nothing: the cash payment already did
		return id, err
	}
	paid := in.AmountCents
	if in.StarsOn > 0 {
		paid = in.StarsOn
	}
	return id, a.awardStars(ctx, tx, in.InvoiceID, id, in.UserID, paid)
}

// Flow 1.
func (a *App) settleOneBank(ctx context.Context, tx *sql.Tx, invoiceID string, p jinius.Payment, amount int64, bankTx any) (string, error) {
	if p.State != jinius.PaymentCompleted {
		return "", conflict("payment_not_completed", "Jinius has not reported this payment as completed")
	}
	return a.recordPayment(ctx, tx, paymentIn{InvoiceID: invoiceID, AmountCents: amount, Basis: basisOneBank, Method: "pay_by_bank", ExternalID: p.ID, BankTxID: bankTx})
}

// Flow 2. The declaration must already be marked accepted in this transaction.
func (a *App) acceptDeclaration(ctx context.Context, tx *sql.Tx, invoiceID, declarationID string, amount int64) (string, error) {
	return a.recordPayment(ctx, tx, paymentIn{InvoiceID: invoiceID, AmountCents: amount, Basis: basisDeclared, Method: "declared", DeclarationID: declarationID})
}

// Flow 3.
func (a *App) applyJiniusPaid(ctx context.Context, tx *sql.Tx, invoiceID, jiniusInvoiceID string, amount int64) (string, error) {
	return a.recordPayment(ctx, tx, paymentIn{InvoiceID: invoiceID, AmountCents: amount, Basis: basisSync, Method: "jinius", ExternalID: jiniusInvoiceID})
}

// afterPayment is what follows a payment on a receivable: the receipt email, a note in the chat and
// the audit log.
func (a *App) afterPayment(ctx context.Context, tx *sql.Tx, userID string, inv Invoice, amount int64, how string) error {
	if _, err := a.queueMessage(ctx, tx, msgSpec{Kind: "receipt", Mode: "automated", InvoiceID: inv.ID, Dedupe: "invoice:" + inv.ID + ":receipt"}); err != nil {
		return err
	}
	text := fmt.Sprintf("%s paid %s for %s%s.", inv.CounterpartyName, money.Format(amount), inv.Number, how)
	if inv.IsFinanced {
		text += " It was financed, so this repays the advance."
	}
	if _, err := a.addChat(ctx, tx, "", "assistant", text, "", nil, map[string]any{"type": "paid", "invoice_id": inv.ID}); err != nil {
		return err
	}
	a.audit(ctx, tx, userID, "invoice.paid", "invoice", inv.ID, map[string]any{"amount_cents": amount, "how": strings.TrimSpace(how)})
	return nil
}

// creditMockBank mirrors a payment in the simulated bank: a credit and a balance bump. A financed
// invoice's money repays the advance instead, so it does not reach the balance. With a real bank
// (no current balance) there is nothing to simulate.
func (a *App) creditMockBank(ctx context.Context, tx *sql.Tx, inv Invoice, amount int64) (any, error) {
	if inv.IsFinanced {
		return nil, nil
	}
	var acct string
	err := tx.QueryRowContext(ctx, `SELECT bank_account_id::text FROM current_balance`).Scan(&acct)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var txID string
	if err := tx.QueryRowContext(ctx, `INSERT INTO bank_transactions (bank_account_id, boc_transaction_id, booked_date, dc_ind, amount_cents,
			description, counterparty_name, category)
		VALUES ($1, $2, kerdos_today(), 'credit', $3, $4, $5, 'Income') RETURNING id::text`,
		acct, "sim-pay-"+inv.ID, amount, inv.Number+" "+inv.CounterpartyName, inv.CounterpartyName).Scan(&txID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO balance_snapshots (bank_account_id, available_cents, current_cents, source)
		SELECT bank_account_id, available_cents + $1, current_cents + $1, 'mock' FROM current_balance`, amount); err != nil {
		return nil, err
	}
	return txID, nil
}

// completeOneBank books a completed OneBank payment on a receivable. initiationID is the pending
// initiation it settles, or "" when the payment completed at once.
func (a *App) completeOneBank(ctx context.Context, tx *sql.Tx, invoiceID string, p jinius.Payment, initiationID string) error {
	var locked string
	if err := tx.QueryRowContext(ctx, `SELECT id::text FROM invoices WHERE id = $1 AND direction = 'receivable' FOR UPDATE`, invoiceID).Scan(&locked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return notFound("invoice")
		}
		return err
	}
	inv, err := a.getInvoice(ctx, tx, invoiceID)
	if err != nil {
		return err
	}
	if inv.Status != "sent" || inv.OutstandingCents <= 0 {
		return conflict("not_payable", "this invoice is already paid or no longer open")
	}
	amount := inv.OutstandingCents
	bankTx, err := a.creditMockBank(ctx, tx, inv, amount)
	if err != nil {
		return err
	}
	payID, err := a.settleOneBank(ctx, tx, invoiceID, p, amount, bankTx)
	if err != nil {
		return err
	}
	if initiationID == "" {
		_, err = tx.ExecContext(ctx, `INSERT INTO payment_initiations (invoice_id, provider, payment_id, creditor_iban, amount_cents,
				payment_details, status, ref_number, executed_at, resulting_payment_id)
			VALUES ($1, $2, $3, (SELECT coalesce(iban, 'unknown') FROM company), $4, $5, 'executed', $3, now(), $6)`,
			invoiceID, a.Deliverer.Name(), p.ID, amount, inv.Number+" "+inv.CounterpartyName, payID)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE payment_initiations SET status = 'executed', executed_at = now(), resulting_payment_id = $2 WHERE id = $1`,
			initiationID, payID)
	}
	if err != nil {
		return err
	}
	return a.afterPayment(ctx, tx, "", inv, amount, "")
}

// Pay is the pay page's "Pay now": the client pays through Jinius OneBank. Jinius says whether the
// payment completed; only then is the invoice paid. A pending payment is settled later by
// SettlePendingPayments, a rejected one changes nothing.
func (a *App) Pay(ctx context.Context, token string) (PublicInvoice, error) {
	var id, external string
	err := a.DB.QueryRowContext(ctx, `SELECT id::text, coalesce(external_id, '') FROM invoices WHERE pay_token = $1 AND direction = 'receivable'`, token).Scan(&id, &external)
	if errors.Is(err, sql.ErrNoRows) {
		return PublicInvoice{}, notFound("invoice")
	}
	if err != nil {
		return PublicInvoice{}, err
	}
	inv, err := a.getInvoice(ctx, a.DB, id)
	if err != nil {
		return PublicInvoice{}, err
	}
	if inv.Status != "sent" || inv.OutstandingCents <= 0 {
		return PublicInvoice{}, conflict("not_payable", "this invoice is already paid or no longer open")
	}
	var processing bool
	if err := a.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM payment_initiations WHERE invoice_id = $1 AND status = 'awaiting_client')`, id).Scan(&processing); err != nil {
		return PublicInvoice{}, err
	}
	if processing {
		return PublicInvoice{}, conflict("payment_processing", "a payment for this invoice is already being processed")
	}
	if a.Deliverer.Name() == "jinius" && !a.MockPayments {
		// With the real Jinius the client pays the e-invoice inside Jinius (OneBank), as its
		// recipient; Kerdos, the issuer, can't pay it on their behalf.
		var iban string
		_ = a.DB.QueryRowContext(ctx, `SELECT coalesce(iban, '') FROM company`).Scan(&iban)
		msg := "Pay this invoice in Jinius, where it is waiting in your inbox"
		if iban != "" {
			msg += ", or by bank transfer to " + iban + " quoting " + inv.Number
		}
		return PublicInvoice{}, conflict("pay_in_jinius", msg+".")
	}
	if external == "" {
		external = id
	}
	var payer jinius.Client = a.Deliverer
	if a.MockPayments {
		// TEMPORARY (KERDOS_MOCK_PAYMENTS): the pay page's "Pay" completes at once, without Jinius.
		payer, external = jinius.Mock{PublicURL: a.PublicURL}, "mock-"+id
	}
	p, err := payer.CreatePayment(ctx, external)
	if err != nil {
		return PublicInvoice{}, fmt.Errorf("start the Jinius payment: %w", err)
	}
	switch p.State {
	case jinius.PaymentCompleted:
		if err := a.tx(ctx, func(tx *sql.Tx) error { return a.completeOneBank(ctx, tx, id, p, "") }); err != nil {
			return PublicInvoice{}, err
		}
	case jinius.PaymentPending:
		if _, err := a.DB.ExecContext(ctx, `INSERT INTO payment_initiations (invoice_id, provider, payment_id, creditor_iban, amount_cents, payment_details, status)
			VALUES ($1, $2, $3, (SELECT coalesce(iban, 'unknown') FROM company), $4, $5, 'awaiting_client') ON CONFLICT (payment_id) DO NOTHING`,
			id, a.Deliverer.Name(), p.ID, inv.OutstandingCents, inv.Number+" "+inv.CounterpartyName); err != nil {
			return PublicInvoice{}, err
		}
	default:
		return PublicInvoice{}, conflict("payment_rejected", "the payment was rejected, so nothing was paid")
	}
	a.Kick()
	return a.PublicInvoice(ctx, token)
}

// SettlePendingPayments asks Jinius about every payment still pending and books the completed
// ones. It returns how many it booked.
func (a *App) SettlePendingPayments(ctx context.Context) (int, error) {
	rows, err := a.DB.QueryContext(ctx, `SELECT id::text, invoice_id::text, payment_id FROM payment_initiations
		WHERE status = 'awaiting_client' AND provider = $1 AND payment_id IS NOT NULL`, a.Deliverer.Name())
	if err != nil {
		return 0, err
	}
	type pending struct{ id, invoice, payment string }
	var list []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.id, &p.invoice, &p.payment); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, p)
	}
	rows.Close()
	booked := 0
	for _, p := range list {
		got, err := a.Deliverer.GetPayment(ctx, p.payment)
		if err != nil {
			return booked, err
		}
		switch got.State {
		case jinius.PaymentCompleted:
			err := a.tx(ctx, func(tx *sql.Tx) error { return a.completeOneBank(ctx, tx, p.invoice, got, p.id) })
			var apiErr *Error
			if errors.As(err, &apiErr) && apiErr.Code == "not_payable" {
				// Paid some other confirmed way meanwhile: this attempt no longer matters.
				_, err = a.DB.ExecContext(ctx, `UPDATE payment_initiations SET status = 'abandoned' WHERE id = $1`, p.id)
			} else if err == nil {
				booked++
			}
			if err != nil {
				return booked, err
			}
		case jinius.PaymentRejected:
			if _, err := a.DB.ExecContext(ctx, `UPDATE payment_initiations SET status = 'failed', error = 'rejected' WHERE id = $1`, p.id); err != nil {
				return booked, err
			}
		}
	}
	return booked, nil
}

// ---------------------------------------------------------------- flow 2: declared and accepted

// PaymentDeclaration is a payer's "I paid" waiting for the issuer's answer.
type PaymentDeclaration struct {
	ID            string    `json:"id"`
	InvoiceID     string    `json:"invoice_id"`
	InvoiceNumber string    `json:"invoice_number"`
	Client        string    `json:"client"`
	AmountCents   int64     `json:"amount_cents"`
	DeclaredOn    Date      `json:"declared_on"`
	Note          string    `json:"note,omitempty"`
	Status        string    `json:"status"` // pending, accepted or declined
	CreatedAt     time.Time `json:"created_at"`
}

const declarationSelect = `SELECT d.id::text, d.invoice_id::text, i.number, c.name, d.amount_cents, d.declared_on, coalesce(d.note, ''), d.status, d.created_at
	FROM payment_declarations d JOIN invoices i ON i.id = d.invoice_id JOIN counterparties c ON c.id = i.counterparty_id `

func scanDeclaration(s scanner) (PaymentDeclaration, error) {
	var d PaymentDeclaration
	err := s.Scan(&d.ID, &d.InvoiceID, &d.InvoiceNumber, &d.Client, &d.AmountCents, &d.DeclaredOn.Time, &d.Note, &d.Status, &d.CreatedAt)
	return d, err
}

// DeclarePayment is the pay page's "I already paid" (Jinius markAsPaid): it records the claim and asks
// the issuer to confirm. It does not mark anything paid.
func (a *App) DeclarePayment(ctx context.Context, token, note string) (PublicInvoice, error) {
	note = strings.TrimSpace(note)
	if len([]rune(note)) > 500 {
		return PublicInvoice{}, badRequest("note_too_long", "the note can be at most 500 characters")
	}
	err := a.tx(ctx, func(tx *sql.Tx) error {
		var id string
		if err := tx.QueryRowContext(ctx, `SELECT id::text FROM invoices WHERE pay_token = $1 AND direction = 'receivable' FOR UPDATE`, token).Scan(&id); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return notFound("invoice")
			}
			return err
		}
		inv, err := a.getInvoice(ctx, tx, id)
		if err != nil {
			return err
		}
		if inv.Status != "sent" || inv.OutstandingCents <= 0 {
			return conflict("not_payable", "this invoice is already paid or no longer open")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO payment_declarations (invoice_id, amount_cents, note) VALUES ($1, $2, $3)`,
			id, inv.OutstandingCents, nullable(note)); err != nil {
			if sqlState(err) == "23505" {
				return conflict("already_declared", "a payment for this invoice is already waiting for confirmation")
			}
			return err
		}
		text := fmt.Sprintf("%s says they paid %s for %s. Confirm or decline it on the invoices page; the invoice stays unpaid until you do.",
			inv.CounterpartyName, money.Format(inv.OutstandingCents), inv.Number)
		if _, err := a.addChat(ctx, tx, "", "assistant", text, "", nil, map[string]any{"type": "payment_declared", "invoice_id": id}); err != nil {
			return err
		}
		a.audit(ctx, tx, "", "payment.declared", "invoice", id, map[string]any{"amount_cents": inv.OutstandingCents})
		return nil
	})
	if err != nil {
		return PublicInvoice{}, err
	}
	return a.PublicInvoice(ctx, token)
}

// ListPaymentDeclarations returns the declarations waiting for the issuer.
func (a *App) ListPaymentDeclarations(ctx context.Context) ([]PaymentDeclaration, error) {
	rows, err := a.DB.QueryContext(ctx, declarationSelect+`WHERE d.status = 'pending' ORDER BY d.created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PaymentDeclaration{}
	for rows.Next() {
		d, err := scanDeclaration(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DecidePaymentDeclaration is the issuer's answer: accept (acceptPayment) books the payment and the
// invoice is paid; decline (declinePayment) leaves the invoice unpaid.
func (a *App) DecidePaymentDeclaration(ctx context.Context, u User, id string, accept bool) (PaymentDeclaration, error) {
	var invoiceID, provider, external string
	err := a.DB.QueryRowContext(ctx, `SELECT d.invoice_id::text, coalesce(i.provider, ''), coalesce(i.external_id, '')
		FROM payment_declarations d JOIN invoices i ON i.id = d.invoice_id WHERE d.id = $1 AND d.status = 'pending'`, id).Scan(&invoiceID, &provider, &external)
	if errors.Is(err, sql.ErrNoRows) {
		return PaymentDeclaration{}, conflict("not_pending", "that payment is not waiting for an answer")
	}
	if err != nil {
		return PaymentDeclaration{}, err
	}
	// Tell Jinius first, for invoices it carries: a failure here leaves everything unchanged.
	if provider == a.Deliverer.Name() && external != "" {
		if accept {
			err = a.Deliverer.AcceptPayment(ctx, external)
		} else {
			err = a.Deliverer.DeclinePayment(ctx, external)
		}
		if err != nil {
			return PaymentDeclaration{}, fmt.Errorf("answer the payment in Jinius: %w", err)
		}
	}
	status := "declined"
	if accept {
		status = "accepted"
	}
	var out PaymentDeclaration
	err = a.tx(ctx, func(tx *sql.Tx) error {
		var amount int64
		if err := tx.QueryRowContext(ctx, `UPDATE payment_declarations SET status = $2, decided_by = $3, decided_at = now()
			WHERE id = $1 AND status = 'pending' RETURNING amount_cents`, id, status, nullable(u.ID)).Scan(&amount); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return conflict("not_pending", "that payment is not waiting for an answer")
			}
			return err
		}
		if accept {
			if _, err := tx.ExecContext(ctx, `SELECT 1 FROM invoices WHERE id = $1 FOR UPDATE`, invoiceID); err != nil {
				return err
			}
			inv, err := a.getInvoice(ctx, tx, invoiceID)
			if err != nil {
				return err
			}
			if inv.Status != "sent" || inv.OutstandingCents <= 0 {
				return conflict("not_payable", "this invoice is already paid or no longer open")
			}
			amount = min(amount, inv.OutstandingCents)
			if _, err := a.acceptDeclaration(ctx, tx, invoiceID, id, amount); err != nil {
				return err
			}
			if err := a.afterPayment(ctx, tx, u.ID, inv, amount, ", confirmed by you"); err != nil {
				return err
			}
		} else {
			a.audit(ctx, tx, u.ID, "payment.declined", "invoice", invoiceID, nil)
		}
		var err error
		out, err = scanDeclaration(tx.QueryRowContext(ctx, declarationSelect+`WHERE d.id = $1`, id))
		return err
	})
	if err != nil {
		return PaymentDeclaration{}, err
	}
	a.Kick()
	return out, nil
}

// ---------------------------------------------------------------- flow 3: Jinius reports Paid

// SyncJiniusInvoices asks Jinius for the status of every open receivable it carries. Paid books the
// payment (flow 3); Voided cancels the invoice, which stops its reminders. It returns how many
// invoices changed.
func (a *App) SyncJiniusInvoices(ctx context.Context) (int, error) {
	rows, err := a.DB.QueryContext(ctx, `SELECT id::text, external_id FROM invoices
		WHERE direction = 'receivable' AND status = 'sent' AND provider = $1 AND external_id IS NOT NULL
		  AND coalesce(jinius_account, '') IN ('', $2)`, a.Deliverer.Name(), a.jiniusAccount(ctx))
	if err != nil {
		return 0, err
	}
	type open struct{ id, external string }
	var list []open
	for rows.Next() {
		var o open
		if err := rows.Scan(&o.id, &o.external); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, o)
	}
	rows.Close()
	changed := 0
	for _, o := range list {
		status, err := a.Deliverer.InvoiceStatus(ctx, o.external)
		if err != nil {
			return changed, err
		}
		// Keep Jinius's own status on the invoice (WaitingApproval, Approved, Rejected…); the mock's
		// made-up status isn't shown.
		if a.Deliverer.Name() != "jinius" {
		} else if res, err := a.DB.ExecContext(ctx, `UPDATE invoices SET jinius_status = $2, jinius_synced_at = now(),
				jinius_error = CASE WHEN $2 = 'Rejected' THEN 'The client rejected the e-invoice on Jinius' ELSE jinius_error END
			WHERE id = $1 AND jinius_status IS DISTINCT FROM $2`, o.id, status); err != nil {
			return changed, err
		} else if n, _ := res.RowsAffected(); n > 0 && status == jinius.StatusRejected {
			changed++
		}
		switch status {
		case jinius.StatusPaid:
			err = a.tx(ctx, func(tx *sql.Tx) error {
				if _, err := tx.ExecContext(ctx, `SELECT 1 FROM invoices WHERE id = $1 FOR UPDATE`, o.id); err != nil {
					return err
				}
				inv, err := a.getInvoice(ctx, tx, o.id)
				if err != nil {
					return err
				}
				if inv.Status != "sent" || inv.OutstandingCents <= 0 {
					return nil
				}
				if _, err := a.applyJiniusPaid(ctx, tx, o.id, o.external, inv.OutstandingCents); err != nil {
					return err
				}
				changed++
				return a.afterPayment(ctx, tx, "", inv, inv.OutstandingCents, ", as Jinius reports")
			})
		case jinius.StatusVoided:
			err = a.tx(ctx, func(tx *sql.Tx) error {
				res, err := tx.ExecContext(ctx, `UPDATE invoices SET status = 'cancelled' WHERE id = $1 AND status = 'sent' AND coalesce(
					(SELECT sum(amount_cents) FROM payments WHERE invoice_id = $1), 0) = 0`, o.id)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n > 0 {
					changed++
					a.audit(ctx, tx, "", "invoice.voided", "invoice", o.id, map[string]any{"by": "jinius"})
				}
				return nil
			})
		}
		if err != nil {
			return changed, err
		}
	}
	return changed, nil
}

// ---------------------------------------------------------------- bank statement: suggestions only

// PaymentSuggestion is a credit on the bank statement that looks like an open invoice's payment. It
// is a hint: the invoice becomes paid only through one of the confirmed flows.
type PaymentSuggestion struct {
	ID            string `json:"id"`
	InvoiceID     string `json:"invoice_id"`
	InvoiceNumber string `json:"invoice_number"`
	Client        string `json:"client"`
	AmountCents   int64  `json:"amount_cents"`
	BookedOn      Date   `json:"booked_on"`
}

// suggestPayment turns a statement credit that mentions an open invoice's number into a suggestion.
func (a *App) suggestPayment(ctx context.Context, txID string, t boc.Transaction) (bool, error) {
	number := invoiceNumberRe.FindString(t.Description)
	if number == "" {
		return false, nil
	}
	var invID string
	var outstanding int64
	err := a.DB.QueryRowContext(ctx, `SELECT id::text, outstanding_cents FROM invoice_overview
		WHERE number = $1 AND direction = 'receivable' AND status = 'sent' AND outstanding_cents > 0`, number).Scan(&invID, &outstanding)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	res, err := a.DB.ExecContext(ctx, `INSERT INTO payment_suggestions (invoice_id, bank_transaction_id, amount_cents)
		VALUES ($1, $2, $3) ON CONFLICT (bank_transaction_id) DO NOTHING`, invID, txID, min(t.AmountCents, outstanding))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ListPaymentSuggestions returns the open suggestions for invoices that are still unpaid.
func (a *App) ListPaymentSuggestions(ctx context.Context) ([]PaymentSuggestion, error) {
	rows, err := a.DB.QueryContext(ctx, `SELECT s.id::text, s.invoice_id::text, o.number, o.counterparty_name, s.amount_cents, bt.booked_date
		FROM payment_suggestions s
		JOIN invoice_overview o ON o.id = s.invoice_id
		JOIN bank_transactions bt ON bt.id = s.bank_transaction_id
		WHERE s.status = 'open' AND o.status = 'sent' AND o.outstanding_cents > 0
		ORDER BY bt.booked_date DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PaymentSuggestion{}
	for rows.Next() {
		var s PaymentSuggestion
		if err := rows.Scan(&s.ID, &s.InvoiceID, &s.InvoiceNumber, &s.Client, &s.AmountCents, &s.BookedOn.Time); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
