package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/RostKostia/SKA/backend/internal/jinius"
	"github.com/RostKostia/SKA/backend/internal/money"
)

// Paying a supplier's invoice (a payable) from the "Pay this invoice" window.

// PayBillResult is what "Pay now" did.
type PayBillResult struct {
	Invoice       Invoice `json:"invoice"`
	BalanceCents  *int64  `json:"balance_cents"` // the balance after paying, when there is a bank account
	Jinius        string  `json:"jinius"`        // what Jinius was told: "paid" (OneBank), "marked_paid", "" (not a Jinius invoice)
	JiniusStatus  string  `json:"jinius_status,omitempty"`
	Warning       string  `json:"warning,omitempty"` // Jinius could not be told; the payment is still recorded
	Stars         int64   `json:"stars_earned"`      // what paying earned the user
	DiscountCents int64   `json:"discount_cents"`    // what the user's star discount took off the bill
}

// Flow 4: we paid a bill. The evidence is the debit on our account or the Jinius reference. A star
// discount used on the bill is booked beside the cash as a payment of its own.
func (a *App) payOut(ctx context.Context, tx *sql.Tx, userID, invoiceID string, cash int64, method, jiniusRef string, bankTx any, disc *starDiscount) (string, error) {
	// The stars count the whole bill, the part the discount covers included.
	worth := cash
	if disc != nil {
		worth += disc.Cents
	}
	id, err := a.recordPayment(ctx, tx, paymentIn{InvoiceID: invoiceID, AmountCents: cash, Basis: "paid_out", Method: method,
		ExternalID: jiniusRef, BankTxID: bankTx, UserID: userID, StarsOn: worth})
	if err != nil || disc == nil {
		return id, err
	}
	_, err = a.recordPayment(ctx, tx, paymentIn{InvoiceID: invoiceID, AmountCents: disc.Cents, Basis: "star_discount", Method: "stars", StarRedemption: disc.ID})
	return id, err
}

// PayBill pays the open amount of a payable: Jinius is told first (OneBank payment as the
// recipient, or, when that isn't possible, "mark as paid" so the supplier confirms it), then the
// money leaves our account (the sample account in the demo) and the bill is paid.
func (a *App) PayBill(ctx context.Context, u User, id string) (PayBillResult, error) {
	if !ValidID(id) {
		return PayBillResult{}, notFound("invoice")
	}
	inv, err := a.getInvoice(ctx, a.DB, id)
	if err != nil {
		return PayBillResult{}, err
	}
	if inv.Direction != "payable" {
		if a.MockPayments {
			return a.mockCollect(ctx, u, inv)
		}
		return PayBillResult{}, conflict("not_payable", "only invoices you received can be paid here")
	}
	if inv.Status != "sent" || inv.OutstandingCents <= 0 {
		return PayBillResult{}, conflict("not_open", "invoice "+inv.Number+" is already paid or no longer open")
	}
	amount := inv.OutstandingCents
	res := PayBillResult{}
	// A star discount bought earlier takes its share off this bill; only the rest leaves the account.
	disc, err := a.nextStarDiscount(ctx, a.DB, u.ID, amount)
	if err != nil {
		return res, err
	}
	cash := amount
	if disc != nil {
		cash -= disc.Cents
	}

	// Tell Jinius, for an invoice that came from Jinius.
	var provider, external string
	if err := a.DB.QueryRowContext(ctx, `SELECT coalesce(provider, ''), coalesce(external_id, '') FROM invoices WHERE id = $1`, id).
		Scan(&provider, &external); err != nil {
		return res, err
	}
	jiniusRef, method := "", "bank_transfer"
	if a.MockPayments {
		// TEMPORARY (KERDOS_MOCK_PAYMENTS): Jinius isn't called; the result is made up.
		res.Jinius, res.JiniusStatus = "mock", "Paid"
		if external != "" {
			jiniusRef = external
		}
	} else if provider == "jinius" && external != "" && a.Deliverer.Name() == "jinius" {
		// OneBank pays the invoice in full, so a discounted bill goes to the supplier as "marked as paid"
		// for the reduced amount, which they confirm.
		var p jinius.Payment
		err := errDiscounted
		if disc == nil {
			p, err = a.Deliverer.CreatePayment(ctx, external)
		}
		switch {
		case err == nil && p.State != jinius.PaymentRejected:
			res.Jinius, res.JiniusStatus, jiniusRef, method = "paid", string(p.State), external, "pay_by_bank"
		default:
			mp, ok := a.Deliverer.(jinius.ManualPayer)
			if !ok {
				res.Warning = "Jinius was not told: " + errText(err, "payment rejected")
				break
			}
			status, merr := mp.MarkAsPaid(ctx, external, cash, inv.DueDate.Time, inv.Number)
			if merr != nil {
				res.Warning = "Jinius was not told: " + merr.Error()
				break
			}
			res.Jinius, res.JiniusStatus, jiniusRef = "marked_paid", status, external
		}
	}

	err = a.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `SELECT 1 FROM invoices WHERE id = $1 FOR UPDATE`, id); err != nil {
			return err
		}
		now, err := a.getInvoice(ctx, tx, id)
		if err != nil {
			return err
		}
		if now.Status != "sent" || now.OutstandingCents != amount {
			return conflict("not_open", "invoice "+inv.Number+" changed while paying it; open it again")
		}
		if disc != nil {
			used, err := tx.ExecContext(ctx, `UPDATE star_redemptions SET status = 'used', invoice_id = $2, used_at = now() WHERE id = $1 AND status = 'available'`, disc.ID, id)
			if err != nil {
				return err
			}
			if n, _ := used.RowsAffected(); n != 1 {
				return conflict("discount_used", "your star discount was already used; open the bill again")
			}
			res.DiscountCents = disc.Cents
		}
		// The money leaves the primary account (the sample account in the demo).
		var bankTx any
		var acct string
		err = tx.QueryRowContext(ctx, `SELECT bank_account_id::text FROM current_balance`).Scan(&acct)
		switch {
		case err == nil:
			var txID string
			if err := tx.QueryRowContext(ctx, `INSERT INTO bank_transactions (bank_account_id, boc_transaction_id, booked_date, dc_ind,
					amount_cents, description, counterparty_name, category)
				VALUES ($1, $2, kerdos_today(), 'debit', $3, $4, $5,
					coalesce((SELECT default_category FROM counterparties WHERE id = $6), 'Supplies')) RETURNING id::text`,
				acct, "sim-out-"+id, -cash, inv.Number+" "+inv.CounterpartyName, inv.CounterpartyName, inv.CounterpartyID).Scan(&txID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO balance_snapshots (bank_account_id, available_cents, current_cents, source)
				SELECT bank_account_id, available_cents - $1, current_cents - $1, 'mock' FROM current_balance`, cash); err != nil {
				return err
			}
			bankTx = txID
		case errors.Is(err, sql.ErrNoRows):
			if jiniusRef == "" {
				return conflict("no_account", "there is no bank account to pay from and Jinius couldn't take the payment")
			}
		default:
			return err
		}
		payID, err := a.payOut(ctx, tx, u.ID, id, cash, method, jiniusRef, bankTx, disc)
		if err != nil {
			return err
		}
		if res.JiniusStatus != "" && res.Jinius != "mock" {
			if _, err := tx.ExecContext(ctx, `UPDATE invoices SET jinius_status = $2, jinius_synced_at = now() WHERE id = $1`, id, res.JiniusStatus); err != nil {
				return err
			}
		}
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(stars), 0) FROM star_ledger WHERE payment_id = $1`, payID).Scan(&res.Stars); err != nil {
			return err
		}
		a.audit(ctx, tx, u.ID, "bill.paid", "invoice", id, map[string]any{"amount_cents": amount, "jinius": res.Jinius, "warning": res.Warning, "stars": res.Stars})
		text := "Paid " + money.Format(cash) + " to " + inv.CounterpartyName + " for " + inv.Number + "."
		if res.DiscountCents > 0 {
			text += " Your stars saved " + money.Format(res.DiscountCents) + "."
		}
		if res.Stars > 0 {
			text += fmt.Sprintf(" You earned %d ★.", res.Stars)
		}
		_, err = a.addChat(ctx, tx, "", "assistant", text, "", nil, nil)
		return err
	})
	if err != nil {
		return res, err
	}
	res.Invoice, err = a.getInvoice(ctx, a.DB, id)
	if err != nil {
		return res, err
	}
	var bal int64
	if a.DB.QueryRowContext(ctx, `SELECT available_cents FROM current_balance`).Scan(&bal) == nil {
		res.BalanceCents = &bal
	}
	a.Kick()
	return res, nil
}

// DelayBill leaves a bill open for later: nothing changes but the note in the audit log.
func (a *App) DelayBill(ctx context.Context, u User, id string) (Invoice, error) {
	if !ValidID(id) {
		return Invoice{}, notFound("invoice")
	}
	inv, err := a.getInvoice(ctx, a.DB, id)
	if err != nil {
		return inv, err
	}
	a.audit(ctx, a.DB, u.ID, "bill.pay_delayed", "invoice", id, nil)
	return inv, nil
}

func errText(err error, fallback string) string {
	if err != nil {
		return err.Error()
	}
	return fallback
}

// mockCollect is TEMPORARY (KERDOS_MOCK_PAYMENTS): "Pay now" on one of our own invoices acts as if
// the client paid it through Jinius OneBank. The money comes into the account (the sample one) and
// the invoice is paid. Nothing is sent: no Jinius call, no receipt email.
func (a *App) mockCollect(ctx context.Context, u User, inv Invoice) (PayBillResult, error) {
	if inv.Status != "sent" || inv.OutstandingCents <= 0 {
		return PayBillResult{}, conflict("not_open", "invoice "+inv.Number+" is already paid or no longer open")
	}
	amount := inv.OutstandingCents
	err := a.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `SELECT 1 FROM invoices WHERE id = $1 FOR UPDATE`, inv.ID); err != nil {
			return err
		}
		now, err := a.getInvoice(ctx, tx, inv.ID)
		if err != nil {
			return err
		}
		if now.Status != "sent" || now.OutstandingCents != amount {
			return conflict("not_open", "invoice "+inv.Number+" changed while paying it; open it again")
		}
		bankTx, err := a.creditMockBank(ctx, tx, now, amount)
		if err != nil {
			return err
		}
		if _, err := a.settleOneBank(ctx, tx, inv.ID, jinius.Payment{ID: "mock-pay-" + inv.ID, State: jinius.PaymentCompleted}, amount, bankTx); err != nil {
			return err
		}
		a.audit(ctx, tx, u.ID, "invoice.mock_paid", "invoice", inv.ID, map[string]any{"amount_cents": amount})
		_, err = a.addChat(ctx, tx, "", "assistant", inv.CounterpartyName+" paid "+money.Format(amount)+" for "+inv.Number+" (mock).", "", nil, nil)
		return err
	})
	if err != nil {
		return PayBillResult{}, err
	}
	res := PayBillResult{Jinius: "mock", JiniusStatus: "Paid"}
	if res.Invoice, err = a.getInvoice(ctx, a.DB, inv.ID); err != nil {
		return res, err
	}
	var bal int64
	if a.DB.QueryRowContext(ctx, `SELECT available_cents FROM current_balance`).Scan(&bal) == nil {
		res.BalanceCents = &bal
	}
	a.Kick()
	return res, nil
}
