package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Stars are a bonus for paying an invoice early. The user who pays a bill, or the receiver of an
// invoice when they are a user, earns stars when the payment is confirmed. They depend on how much is
// paid and on when: in the first half of the invoice's life (issue date to due date) the full rate,
// in the second half half of it. Only invoices bigger than starMinInvoiceCents earn any, none after the due date.
const (
	starMinInvoiceCents = 10000 // an invoice must be bigger than this (€100) to earn stars
	starCentsPerStar    = 1000  // at the full rate, 1 star per €10 paid (2 per €20)
	starMaxPerInvoice   = 90    // however big the invoice, one earns at most this many stars
)

// The share of that rate paid in each half of the invoice's life.
const (
	starFirstHalfPercent  = 100
	starSecondHalfPercent = 50
)

// starsFor is how many stars paying paidCents of an invoice of invoiceCents on the given day earns.
func starsFor(issue, due, today time.Time, invoiceCents, paidCents int64) int64 {
	if invoiceCents <= starMinInvoiceCents || today.After(due) {
		return 0
	}
	window := int64(due.Sub(issue) / (24 * time.Hour))
	elapsed := int64(today.Sub(issue) / (24 * time.Hour))
	percent := int64(starSecondHalfPercent)
	if elapsed*2 < window {
		percent = starFirstHalfPercent
	}
	return min(paidCents*percent/(100*starCentsPerStar), starMaxPerInvoice)
}

// StarEntry is one change of a user's balance.
type StarEntry struct {
	Kind          string    `json:"kind"` // earned or spent
	Stars         int64     `json:"stars"`
	InvoiceNumber string    `json:"invoice_number,omitempty"`
	Note          string    `json:"note,omitempty"`
	At            time.Time `json:"at"`
}

// NextDiscount is the terms of the discount the user's next bill gets.
type NextDiscount struct {
	Percent  int64 `json:"percent"`
	MaxCents int64 `json:"max_cents"`
}

type Stars struct {
	Balance int64 `json:"balance"`
	// What spending takes, and the discounts bought and waiting for the next bill.
	ToRedeem         int64         `json:"to_redeem"`
	DiscountPercent  int64         `json:"discount_percent"`
	DiscountMaxCents int64         `json:"discount_max_cents"`
	DiscountsReady   int64         `json:"discounts_ready"`
	NextDiscount     *NextDiscount `json:"next_discount"`
	History          []StarEntry   `json:"history"`
}

// UserStars is the user's balance and their latest changes.
func (a *App) UserStars(ctx context.Context, userID string) (Stars, error) {
	st := Stars{History: []StarEntry{}, ToRedeem: starsToRedeem, DiscountPercent: starDiscountPercent, DiscountMaxCents: starDiscountMaxCents}
	if err := a.DB.QueryRowContext(ctx, `SELECT coalesce(sum(stars), 0)::bigint FROM star_ledger WHERE user_id = $1`, userID).Scan(&st.Balance); err != nil {
		return st, err
	}
	if err := a.DB.QueryRowContext(ctx, `SELECT count(*) FROM star_redemptions WHERE user_id = $1 AND kind = 'discount' AND status = 'available'`, userID).Scan(&st.DiscountsReady); err != nil {
		return st, err
	}
	if st.DiscountsReady > 0 {
		next := &NextDiscount{}
		if err := a.DB.QueryRowContext(ctx, `SELECT percent, max_cents FROM star_redemptions
			WHERE user_id = $1 AND kind = 'discount' AND status = 'available' ORDER BY created_at LIMIT 1`, userID).Scan(&next.Percent, &next.MaxCents); err != nil {
			return st, err
		}
		st.NextDiscount = next
	}
	rows, err := a.DB.QueryContext(ctx, `SELECT l.kind, l.stars, coalesce(i.number, ''), coalesce(l.note, ''), l.created_at
		FROM star_ledger l LEFT JOIN invoices i ON i.id = l.invoice_id
		WHERE l.user_id = $1 ORDER BY l.created_at DESC LIMIT 20`, userID)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var e StarEntry
		if err := rows.Scan(&e.Kind, &e.Stars, &e.InvoiceNumber, &e.Note, &e.At); err != nil {
			return st, err
		}
		st.History = append(st.History, e)
	}
	return st, rows.Err()
}

// starsOffered is what paying the rest of the invoice today would earn.
func (a *App) starsOffered(ctx context.Context, q querier, invoiceID string) (int64, error) {
	var issue, due, today time.Time
	var total, open int64
	if err := q.QueryRowContext(ctx, `SELECT issue_date, due_date, kerdos_today(), amount_cents, outstanding_cents FROM invoice_overview WHERE id = $1`, invoiceID).
		Scan(&issue, &due, &today, &total, &open); err != nil {
		return 0, err
	}
	return a.withinInvoiceCap(ctx, q, invoiceID, starsFor(issue, due, today, total, open))
}

// withinInvoiceCap trims n to what the invoice can still earn in total: payments made in parts share
// the one cap.
func (a *App) withinInvoiceCap(ctx context.Context, q querier, invoiceID string, n int64) (int64, error) {
	var earned int64
	if err := q.QueryRowContext(ctx, `SELECT coalesce(sum(stars), 0)::bigint FROM star_ledger WHERE invoice_id = $1 AND kind = 'earned'`, invoiceID).Scan(&earned); err != nil {
		return 0, err
	}
	return max(min(n, starMaxPerInvoice-earned), 0), nil
}

// receiverUser is the user who receives a receivable: their email is the client's. "" when the
// client isn't a user.
func (a *App) receiverUser(ctx context.Context, q querier, invoiceID string) (string, error) {
	var userID string
	err := q.QueryRowContext(ctx, `SELECT u.id::text FROM invoices i
		JOIN counterparties c ON c.id = i.counterparty_id
		JOIN users u ON lower(u.email) = lower(c.email) AND u.disabled_at IS NULL
		WHERE i.id = $1 AND i.direction = 'receivable'`, invoiceID).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return userID, err
}

// awardStars credits the user for a payment of paidCents that was confirmed, once per payment. userID
// is who paid a bill; for a payment on a receivable it is "" and the credit goes to its receiver, if
// they are a user.
func (a *App) awardStars(ctx context.Context, tx *sql.Tx, invoiceID, paymentID, userID string, paidCents int64) error {
	if userID == "" {
		var err error
		if userID, err = a.receiverUser(ctx, tx, invoiceID); err != nil || userID == "" {
			return err
		}
	}
	var issue, due, today time.Time
	var total int64
	if err := tx.QueryRowContext(ctx, `SELECT issue_date, due_date, kerdos_today(), amount_cents FROM invoices WHERE id = $1`, invoiceID).
		Scan(&issue, &due, &today, &total); err != nil {
		return err
	}
	n, err := a.withinInvoiceCap(ctx, tx, invoiceID, starsFor(issue, due, today, total, paidCents))
	if err != nil || n == 0 {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO star_ledger (user_id, kind, stars, payment_id, invoice_id) VALUES ($1, 'earned', $2, $3, $4)
		ON CONFLICT (payment_id) DO NOTHING`, userID, n, paymentID, invoiceID)
	return err
}

// What stars can be spent on. A discount costs starsToRedeem and takes starDiscountPercent, at most
// starDiscountMaxCents, off the next bill the user pays; a transfer moves every star the user has to
// the Jinius marketplace and needs at least starsToRedeem.
const (
	starsToRedeem        = 100
	starDiscountPercent  = 5
	starDiscountMaxCents = 5000
)

// starDiscount is a bought discount waiting for the user's next bill.
type starDiscount struct {
	ID    string
	Cents int64 // what it takes off the bill it is applied to
}

// nextStarDiscount is the user's oldest unused discount as it applies to a bill, or nil.
func (a *App) nextStarDiscount(ctx context.Context, q querier, userID string, billCents int64) (*starDiscount, error) {
	d := &starDiscount{}
	var percent, max int64
	err := q.QueryRowContext(ctx, `SELECT id::text, percent, max_cents FROM star_redemptions
		WHERE user_id = $1 AND kind = 'discount' AND status = 'available' ORDER BY created_at LIMIT 1`, userID).Scan(&d.ID, &percent, &max)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if d.Cents = min(billCents*percent/100, max); d.Cents <= 0 {
		return nil, nil
	}
	return d, nil
}

// RedeemStars spends the user's stars: kind is "discount" or "transfer".
func (a *App) RedeemStars(ctx context.Context, u User, kind string) (Stars, error) {
	if kind != "discount" && kind != "transfer" {
		return Stars{}, badRequest("bad_kind", "choose a discount or a transfer")
	}
	err := a.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, u.ID); err != nil {
			return err
		}
		var balance int64
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(stars), 0)::bigint FROM star_ledger WHERE user_id = $1`, u.ID).Scan(&balance); err != nil {
			return err
		}
		if balance < starsToRedeem {
			return conflict("not_enough_stars", fmt.Sprintf("you need %d stars for this and you have %d", starsToRedeem, balance))
		}
		spend, note := int64(starsToRedeem), fmt.Sprintf("%d%% off your next bill", starDiscountPercent)
		status := "available"
		if kind == "transfer" {
			spend, note, status = balance, "Moved to the Jinius marketplace", "requested"
		}
		var ledgerID string
		if err := tx.QueryRowContext(ctx, `INSERT INTO star_ledger (user_id, kind, stars, note) VALUES ($1, 'spent', $2, $3) RETURNING id::text`,
			u.ID, -spend, note).Scan(&ledgerID); err != nil {
			return err
		}
		var percent, max any
		if kind == "discount" {
			percent, max = starDiscountPercent, starDiscountMaxCents
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO star_redemptions (user_id, kind, stars, percent, max_cents, status, ledger_id) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			u.ID, kind, spend, percent, max, status, ledgerID); err != nil {
			return err
		}
		a.audit(ctx, tx, u.ID, "stars."+kind, "user", u.ID, map[string]any{"stars": spend})
		return nil
	})
	if err != nil {
		return Stars{}, err
	}
	return a.UserStars(ctx, u.ID)
}

// errDiscounted is why OneBank isn't used for a bill with a star discount: it can only pay in full.
var errDiscounted = errors.New("a discounted bill is confirmed by the supplier")
