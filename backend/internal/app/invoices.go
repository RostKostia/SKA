package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	netmail "net/mail"
	"strings"
	"time"

	"github.com/RostKostia/SKA/backend/internal/jinius"
	"github.com/RostKostia/SKA/backend/internal/money"
	"github.com/RostKostia/SKA/backend/internal/parse"
)

type Invoice struct {
	ID               string     `json:"id"`
	Number           string     `json:"number"`
	Direction        string     `json:"direction"` // receivable or payable
	CounterpartyID   string     `json:"counterparty_id"`
	CounterpartyName string     `json:"counterparty_name"`
	Description      string     `json:"description"`
	AmountCents      int64      `json:"amount_cents"`
	VATCents         int64      `json:"vat_cents"`
	PaidCents        int64      `json:"paid_cents"`
	OutstandingCents int64      `json:"outstanding_cents"`
	Currency         string     `json:"currency"`
	IssueDate        Date       `json:"issue_date"`
	DueDate          Date       `json:"due_date"`
	Status           string     `json:"status"`         // draft, sent, paid, cancelled
	DisplayStatus    string     `json:"display_status"` // + unpaid, overdue, partially_paid, financed
	DaysOverdue      int64      `json:"days_overdue"`
	IsFinanced       bool       `json:"is_financed"`
	Source           string     `json:"source"`
	SourceText       *string    `json:"source_text"`
	PaymentLinkURL   *string    `json:"payment_link_url"`
	PayToken         string     `json:"pay_token,omitempty"`
	SentAt           *time.Time `json:"sent_at"`
	PaidAt           *time.Time `json:"paid_at"`
	// Where it stands on Jinius: its status there (WaitingApproval, Approved, Paid, Rejected,
	// Voided, InReview), "email_only" when the client isn't on Jinius, "" before it was sent.
	JiniusStatus string `json:"jinius_status"`
	// JiniusAccount is the client id of the Jinius account it belongs to; "" for local invoices.
	JiniusAccount string `json:"jinius_account,omitempty"`
	JiniusError   string `json:"jinius_error,omitempty"`
	// The stars paying it today earns (an open invoice), 0 once it is overdue.
	StarsNow int64 `json:"stars_now"`
}

const invoiceSelect = `SELECT id::text, number, direction, counterparty_id::text, counterparty_name, coalesce(description, ''),
	amount_cents, vat_cents, paid_cents, outstanding_cents, currency::text, issue_date, due_date, status, display_status,
	days_overdue, is_financed, source, source_text, payment_link_url, coalesce(pay_token, ''), sent_at, paid_at,
	coalesce((SELECT j.jinius_status FROM invoices j WHERE j.id = invoice_overview.id), ''),
	coalesce((SELECT j.jinius_error FROM invoices j WHERE j.id = invoice_overview.id), ''),
	coalesce((SELECT j.jinius_account FROM invoices j WHERE j.id = invoice_overview.id), ''),
	kerdos_today()
	FROM invoice_overview `

type scanner interface{ Scan(dest ...any) error }

func scanInvoice(s scanner) (Invoice, error) {
	var i Invoice
	var srcText, link sql.NullString
	var sent, paid sql.NullTime
	var today time.Time
	err := s.Scan(&i.ID, &i.Number, &i.Direction, &i.CounterpartyID, &i.CounterpartyName, &i.Description,
		&i.AmountCents, &i.VATCents, &i.PaidCents, &i.OutstandingCents, &i.Currency, &i.IssueDate.Time, &i.DueDate.Time,
		&i.Status, &i.DisplayStatus, &i.DaysOverdue, &i.IsFinanced, &i.Source, &srcText, &link, &i.PayToken, &sent, &paid,
		&i.JiniusStatus, &i.JiniusError, &i.JiniusAccount, &today)
	i.SourceText, i.PaymentLinkURL, i.SentAt, i.PaidAt = strPtr(srcText), strPtr(link), timePtr(sent), timePtr(paid)
	if i.Status == "sent" && i.OutstandingCents > 0 {
		i.StarsNow = starsFor(i.IssueDate.Time, i.DueDate.Time, today, i.AmountCents, i.OutstandingCents)
	}
	return i, err
}

func (a *App) ListInvoices(ctx context.Context, direction, displayStatus string) ([]Invoice, error) {
	// Only the active Jinius account's invoices, and the local ones.
	rows, err := a.DB.QueryContext(ctx, invoiceSelect+`WHERE ($1 = '' OR direction = $1) AND ($2 = '' OR display_status = $2)
		AND coalesce((SELECT j.jinius_account FROM invoices j WHERE j.id = invoice_overview.id), '') IN ('', $3)
		ORDER BY issue_date DESC, number DESC`, direction, displayStatus, a.jiniusAccount(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Invoice{}
	for rows.Next() {
		i, err := scanInvoice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (a *App) getInvoice(ctx context.Context, q querier, id string) (Invoice, error) {
	if !ValidID(id) {
		return Invoice{}, notFound("invoice")
	}
	inv, err := scanInvoice(q.QueryRowContext(ctx, invoiceSelect+`WHERE id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return inv, notFound("invoice")
	}
	return inv, err
}

type InvoiceLine struct {
	Position       int64  `json:"position"`
	Description    string `json:"description"`
	Quantity       string `json:"quantity"`
	Unit           string `json:"unit"`
	UnitPriceCents int64  `json:"unit_price_cents"`
	VATRatePercent string `json:"vat_rate_percent"`
	NetCents       int64  `json:"net_cents"`
	VATCents       int64  `json:"vat_cents"`
}

type Payment struct {
	ID          string `json:"id"`
	AmountCents int64  `json:"amount_cents"`
	ReceivedOn  Date   `json:"received_on"`
	Method      string `json:"method"`
	Provider    string `json:"provider"`
	ExternalID  string `json:"external_id"`
}

type InvoiceDetail struct {
	Invoice
	Lines    []InvoiceLine `json:"lines"`
	Payments []Payment     `json:"payments"`
	Messages []Message     `json:"messages"`
}

func (a *App) GetInvoice(ctx context.Context, id string) (InvoiceDetail, error) {
	inv, err := a.getInvoice(ctx, a.DB, id)
	if err != nil {
		return InvoiceDetail{}, err
	}
	d := InvoiceDetail{Invoice: inv, Lines: []InvoiceLine{}, Payments: []Payment{}}
	rows, err := a.DB.QueryContext(ctx, `SELECT position, description, quantity::text, unit, unit_price_cents, vat_rate_percent::text,
		net_cents, vat_cents FROM invoice_lines WHERE invoice_id = $1 ORDER BY position`, id)
	if err != nil {
		return d, err
	}
	for rows.Next() {
		var l InvoiceLine
		if err := rows.Scan(&l.Position, &l.Description, &l.Quantity, &l.Unit, &l.UnitPriceCents, &l.VATRatePercent, &l.NetCents, &l.VATCents); err != nil {
			rows.Close()
			return d, err
		}
		d.Lines = append(d.Lines, l)
	}
	rows.Close()
	rows, err = a.DB.QueryContext(ctx, `SELECT id::text, amount_cents, received_on, method, coalesce(provider, ''), coalesce(external_id, '')
		FROM payments WHERE invoice_id = $1 ORDER BY received_on, created_at`, id)
	if err != nil {
		return d, err
	}
	for rows.Next() {
		var p Payment
		if err := rows.Scan(&p.ID, &p.AmountCents, &p.ReceivedOn.Time, &p.Method, &p.Provider, &p.ExternalID); err != nil {
			rows.Close()
			return d, err
		}
		d.Payments = append(d.Payments, p)
	}
	rows.Close()
	d.Messages, err = a.ListMessages(ctx, id, "", 100)
	return d, err
}

// NewInvoice is a manual invoice from the Invoices page.
type NewInvoice struct {
	CounterpartyID string       `json:"counterparty_id"`
	Lines          []parse.Line `json:"lines"`
	// ExemptionReason is printed (and sent to Jinius) for exempt or zero-rated lines; a standard
	// text per category when empty.
	ExemptionReason string `json:"exemption_reason,omitempty"`
	// Email, when given, is saved as the client's address before the invoice goes out.
	Email string `json:"email,omitempty"`
	// CounterpartyName is used when there is no counterparty_id: an existing client of that name,
	// or a new one.
	CounterpartyName string `json:"counterparty_name,omitempty"`
	// DueDate (YYYY-MM-DD) is when payment is due; empty means the company's payment terms from today.
	DueDate string `json:"due_date,omitempty"`
}

// SentInvoice is an invoice that was just sent, with what happened to its email copy.
type SentInvoice struct {
	Invoice
	Email *Message `json:"email"` // nil only if the email copy had been queued before
}

func (a *App) CreateInvoice(ctx context.Context, u User, in NewInvoice) (SentInvoice, error) {
	if name := strings.TrimSpace(in.CounterpartyName); in.CounterpartyID == "" && name != "" {
		if len(name) > 200 {
			return SentInvoice{}, badRequest("bad_name", "the client's name is at most 200 characters")
		}
		if err := a.DB.QueryRowContext(ctx, `INSERT INTO counterparties (name) VALUES ($1)
			ON CONFLICT (lower(name)) DO UPDATE SET updated_at = counterparties.updated_at RETURNING id::text`, name).Scan(&in.CounterpartyID); err != nil {
			return SentInvoice{}, err
		}
		if in.Email == "" {
			_, _ = a.fillEmailsFromJinius(ctx, in.CounterpartyID)
		}
	}
	if !ValidID(in.CounterpartyID) {
		return SentInvoice{}, badRequest("bad_counterparty", "counterparty_id is required")
	}
	if len(in.Lines) == 0 {
		return SentInvoice{}, badRequest("no_lines", "an invoice needs at least one line")
	}
	for _, l := range in.Lines {
		if l.QuantityMilli <= 0 || l.UnitPriceCents <= 0 || strings.TrimSpace(l.Description) == "" {
			return SentInvoice{}, badRequest("bad_line", "each line needs a description, a quantity and a price above zero")
		}
		if _, ok := jinius.TaxCodes[l.TaxCode]; l.TaxCode != "" && !ok {
			return SentInvoice{}, badRequest("bad_vat", "unknown VAT category "+l.TaxCode+": use NineteenPercent, NinePercent, FivePercent, ThreePercent, None, Exempted, ReverseCharge, ExportItem, EeaIntraCommunity or OutsideVatScope")
		}
	}
	if email := strings.TrimSpace(in.Email); email != "" {
		addr, err := netmail.ParseAddress(email)
		if err != nil || addr.Address != email || !strings.Contains(email, ".") {
			return SentInvoice{}, badRequest("bad_email", email+" is not a valid email address")
		}
		res, err := a.DB.ExecContext(ctx, `UPDATE counterparties SET email = $2, updated_at = now() WHERE id = $1 AND email IS DISTINCT FROM $2`, in.CounterpartyID, email)
		if err != nil {
			return SentInvoice{}, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			a.audit(ctx, a.DB, u.ID, "counterparty.email_updated", "counterparty", in.CounterpartyID, nil)
		}
	}
	if len(in.ExemptionReason) > 250 {
		return SentInvoice{}, badRequest("bad_exemption_reason", "the VAT exemption reason is at most 250 characters")
	}
	due := strings.TrimSpace(in.DueDate)
	if due != "" {
		day, err := time.Parse("2006-01-02", due)
		if err != nil {
			return SentInvoice{}, badRequest("bad_due_date", "the due date must be a date, like 2026-12-31")
		}
		var today time.Time
		if err := a.DB.QueryRowContext(ctx, `SELECT kerdos_today()`).Scan(&today); err != nil {
			return SentInvoice{}, err
		}
		if day.Before(today) {
			return SentInvoice{}, badRequest("bad_due_date", "the due date can't be before today")
		}
	}
	return a.createAndSendWith(ctx, u, in.CounterpartyID, in.Lines, "manual", "", strings.TrimSpace(in.ExemptionReason), due)
}

// requireJiniusWhenLive: once live, an invoice needs the real Jinius (never the mock).
func (a *App) requireJiniusWhenLive(ctx context.Context) error {
	if a.Deliverer.Name() != "jinius" && a.IsLive(ctx) {
		return conflict("jinius_required", "Kerdos is live, so invoices go through Jinius: connect Jinius on the Account page first.")
	}
	return nil
}

// createAndSend writes the invoice and its lines, then delivers it at once (automatic
// invoicing) and sends the email copy. If delivery fails the invoice stays a draft and the
// error says why. The email's real outcome is in SentInvoice.Email.
func (a *App) createAndSend(ctx context.Context, u User, counterpartyID string, lines []parse.Line, source, sourceText string) (SentInvoice, error) {
	return a.createAndSendWith(ctx, u, counterpartyID, lines, source, sourceText, "", "")
}

func (a *App) createAndSendWith(ctx context.Context, u User, counterpartyID string, lines []parse.Line, source, sourceText, exemptionReason, dueDate string) (SentInvoice, error) {
	if err := a.requireJiniusWhenLive(ctx); err != nil {
		return SentInvoice{}, err
	}
	var id string
	err := a.tx(ctx, func(tx *sql.Tx) error {
		co, err := a.loadCompany(ctx, tx)
		if err != nil {
			return err
		}
		terms := co.terms
		desc := lines[0].Description
		if len(lines) > 1 {
			desc = fmt.Sprintf("%s and %d more", desc, len(lines)-1)
		}
		if err := tx.QueryRowContext(ctx, `INSERT INTO invoices (number, direction, counterparty_id, description, amount_cents,
				issue_date, due_date, status, source, source_text, created_by)
			VALUES (next_invoice_number(extract(year FROM kerdos_today())::smallint), 'receivable', $1, $2, 1,
				kerdos_today(), coalesce(nullif($7, '')::date, kerdos_today() + $3::int), 'draft', $4, $5, $6)
			RETURNING id::text`, counterpartyID, desc, terms, source, nullable(sourceText), nullable(u.ID), dueDate).Scan(&id); err != nil {
			if sqlState(err) == "23503" {
				return notFound("counterparty")
			}
			return err
		}
		if exemptionReason != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE invoices SET exemption_reason = $2 WHERE id = $1`, id, exemptionReason); err != nil {
				return err
			}
		}
		for i, l := range lines {
			// Each line has a VAT category; the rate the database computes VAT with follows from it.
			code := l.TaxCode
			if code == "" {
				code = co.defaultTaxCode()
			}
			rate, ok := jinius.RateHundredths(code)
			if !ok {
				return badRequest("bad_vat", "unknown VAT category "+code)
			}
			unit := l.Unit
			if unit == "" {
				unit = "service"
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO invoice_lines (invoice_id, position, description, quantity, unit, unit_price_cents, vat_rate_percent, tax_code)
				VALUES ($1, $2, $3, $4::numeric, $5, $6, $7::numeric, $8)`, id, i+1, l.Description, l.Quantity(), unit, l.UnitPriceCents,
				fmt.Sprintf("%d.%02d", rate/100, rate%100), code); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE invoices i SET amount_cents = s.net + s.vat, vat_cents = s.vat
			FROM (SELECT sum(net_cents) AS net, sum(vat_cents) AS vat FROM invoice_lines WHERE invoice_id = $1) s WHERE i.id = $1`, id); err != nil {
			return err
		}
		a.audit(ctx, tx, u.ID, "invoice.created", "invoice", id, map[string]any{"source": source, "source_text": sourceText})
		return nil
	})
	if err != nil {
		return SentInvoice{}, err
	}
	return a.sendInvoice(ctx, u, id)
}

func (a *App) sendInvoice(ctx context.Context, u User, id string) (SentInvoice, error) {
	inv, err := a.getInvoice(ctx, a.DB, id)
	if err != nil {
		return SentInvoice{Invoice: inv}, err
	}
	var email string
	if err := a.DB.QueryRowContext(ctx, `SELECT coalesce(email, '') FROM counterparties WHERE id = $1`, inv.CounterpartyID).Scan(&email); err != nil {
		return SentInvoice{Invoice: inv}, err
	}
	if email == "" {
		a.noteJiniusError(ctx, id, inv.CounterpartyName+" has no email address")
		return SentInvoice{Invoice: inv}, conflict("no_email", inv.CounterpartyName+" has no email address, so the invoice wasn't sent")
	}
	e, err := a.loadEinvoice(ctx, a.DB, id, true)
	if err != nil {
		return SentInvoice{Invoice: inv}, err
	}
	// Issue it on Jinius. A client that isn't on Jinius (fewer than two of VAT number, TIC and
	// registration number, or unknown to Jinius) still gets the invoice: by email, with the PDF.
	d, err := a.Deliverer.Deliver(ctx, e.Jinius)
	jiniusStatus, jiniusErr := d.Status, ""
	if errors.Is(err, jinius.ErrRecipientNotOnJinius) {
		a.Log.Info("invoice sent by email only", "invoice", inv.Number, "reason", err)
		d = jinius.Delivery{PaymentLinkURL: a.PublicURL + "/pay/" + inv.PayToken}
		jiniusStatus, jiniusErr, err = "email_only", err.Error(), nil
	}
	if err != nil {
		a.Log.Error("invoice delivery failed", "invoice", inv.Number, "err", err)
		a.noteJiniusError(ctx, id, err.Error())
		return SentInvoice{Invoice: inv}, conflict("delivery_failed", "invoice "+inv.Number+" was created but not sent: "+err.Error())
	}
	if len(d.Warnings) > 0 {
		jiniusErr = strings.Join(d.Warnings, "; ")
	}
	var msgID string
	err = a.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE invoices SET status = 'sent', sent_at = now(), provider = nullif($2, ''), external_id = nullif($3, ''),
				payment_link_url = $4, jinius_status = nullif($5, ''), jinius_error = nullif($6, ''), jinius_synced_at = now(),
				jinius_account = coalesce(jinius_account, nullif($7, ''))
			WHERE id = $1 AND status = 'draft'`, id, d.Provider, d.ExternalID, d.PaymentLinkURL, jiniusStatus, jiniusErr, a.jiniusAccount(ctx)); err != nil {
			return err
		}
		var err error
		if msgID, err = a.queueMessage(ctx, tx, msgSpec{Kind: "invoice", Mode: "automated", InvoiceID: id, Dedupe: "invoice:" + id + ":sent", CreatedBy: u.ID}); err != nil {
			return err
		}
		a.audit(ctx, tx, u.ID, "invoice.sent", "invoice", id, map[string]any{"provider": d.Provider, "external_id": d.ExternalID, "jinius_status": jiniusStatus})
		return nil
	})
	if err != nil {
		return SentInvoice{Invoice: inv}, err
	}
	out := SentInvoice{}
	if msgID != "" {
		// Send the copy now, so the answer says what really happened to it.
		m, err := a.SendNow(ctx, msgID)
		if err != nil {
			return out, err
		}
		out.Email = &m
	}
	out.Invoice, err = a.getInvoice(ctx, a.DB, id)
	return out, err
}

// noteJiniusError keeps the last delivery problem on the invoice, for the Invoices page.
func (a *App) noteJiniusError(ctx context.Context, id, msg string) {
	if _, err := a.DB.ExecContext(ctx, `UPDATE invoices SET jinius_error = $2, jinius_synced_at = now() WHERE id = $1`, id, msg); err != nil {
		a.Log.Warn("note Jinius error", "err", err)
	}
}

func (a *App) CancelInvoice(ctx context.Context, u User, id string) (Invoice, error) {
	inv, err := a.getInvoice(ctx, a.DB, id)
	if err != nil {
		return inv, err
	}
	if inv.Status == "paid" || inv.Status == "cancelled" || inv.IsFinanced || inv.PaidCents > 0 {
		return inv, conflict("not_cancellable", "only open invoices with no payments and no financing can be cancelled")
	}
	err = a.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE invoices SET status = 'cancelled' WHERE id = $1`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE outbound_messages SET status = 'cancelled' WHERE invoice_id = $1 AND status = 'queued'`, id); err != nil {
			return err
		}
		a.audit(ctx, tx, u.ID, "invoice.cancelled", "invoice", id, nil)
		return nil
	})
	if err != nil {
		return inv, err
	}
	return a.getInvoice(ctx, a.DB, id)
}

func describeLines(lines []parse.Line) string {
	if len(lines) == 1 {
		return lines[0].Description
	}
	parts := make([]string, len(lines))
	for i, l := range lines {
		parts[i] = l.Description + " (" + money.Format(l.NetCents()) + ")"
	}
	return strings.Join(parts, ", ")
}
