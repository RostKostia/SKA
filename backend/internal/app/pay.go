package app

import (
	"context"
	"database/sql"
	"errors"
	"time"

)

// PublicInvoice is what the client sees on the pay page (the demo's second phone). It never
// shows internal state such as financing.
type PublicInvoice struct {
	CompanyName      string          `json:"company_name"`
	Number           string          `json:"number"`
	ClientName       string          `json:"client_name"`
	Description      string          `json:"description"`
	AmountCents      int64           `json:"amount_cents"`
	OutstandingCents int64           `json:"outstanding_cents"`
	Currency         string          `json:"currency"`
	IssueDate        Date            `json:"issue_date"`
	DueDate          Date            `json:"due_date"`
	Status           string          `json:"status"` // unpaid, overdue or paid
	CanPay           bool            `json:"can_pay"`
	Processing       bool            `json:"payment_processing"` // a OneBank payment is pending at Jinius
	Declared         bool            `json:"payment_declared"`   // the client said they paid; the issuer has not answered
	PaidAt           *time.Time      `json:"paid_at"`
	Reminder         *PublicReminder `json:"latest_reminder"`
}

type PublicReminder struct {
	Kind string `json:"kind"`
	Tone string `json:"tone,omitempty"`
	Text string `json:"text"`
}

func (a *App) PublicInvoice(ctx context.Context, token string) (PublicInvoice, error) {
	var p PublicInvoice
	var id, status string
	var daysOverdue int64
	var paid sql.NullTime
	err := a.DB.QueryRowContext(ctx, `SELECT o.id::text, co.name, o.number, o.counterparty_name, coalesce(o.description, ''), o.amount_cents,
			o.outstanding_cents, o.currency::text, o.issue_date, o.due_date, o.status, o.days_overdue, o.paid_at
		FROM invoice_overview o CROSS JOIN company co
		WHERE o.pay_token = $1 AND o.direction = 'receivable' AND o.status IN ('sent', 'paid')`, token).
		Scan(&id, &p.CompanyName, &p.Number, &p.ClientName, &p.Description, &p.AmountCents, &p.OutstandingCents, &p.Currency,
			&p.IssueDate.Time, &p.DueDate.Time, &status, &daysOverdue, &paid)
	if errors.Is(err, sql.ErrNoRows) {
		return p, notFound("invoice")
	}
	if err != nil {
		return p, err
	}
	p.PaidAt = timePtr(paid)
	switch {
	case status == "paid" || p.OutstandingCents <= 0:
		p.Status = "paid"
	case daysOverdue > 0:
		p.Status = "overdue"
	default:
		p.Status = "unpaid"
	}
	p.CanPay = p.Status != "paid"
	if err := a.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM payment_initiations WHERE invoice_id = $1 AND status = 'awaiting_client'), EXISTS (SELECT 1 FROM payment_declarations WHERE invoice_id = $1 AND status = 'pending')`, id).Scan(&p.Processing, &p.Declared); err != nil {
		return p, err
	}
	p.CanPay = p.CanPay && !p.Processing
	var r PublicReminder
	err = a.DB.QueryRowContext(ctx, `SELECT kind, coalesce(tone, ''), body FROM outbound_messages
		WHERE invoice_id = $1 AND kind IN ('upcoming', 'overdue') AND status = 'sent'
		ORDER BY business_date DESC, created_at DESC LIMIT 1`, id).Scan(&r.Kind, &r.Tone, &r.Text)
	if err == nil && p.CanPay {
		p.Reminder = &r
	}
	return p, nil
}
