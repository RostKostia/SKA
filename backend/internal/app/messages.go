package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/RostKostia/SKA/backend/internal/mail"
	"github.com/RostKostia/SKA/backend/internal/money"
	"github.com/RostKostia/SKA/backend/internal/remind"
)

// Message is a row of outbound_messages: every email Kerdos sends or will send.
type Message struct {
	ID            string     `json:"id"`
	Kind          string     `json:"kind"` // invoice, upcoming, overdue, receipt, owner_summary, budget
	Mode          string     `json:"mode"` // manual or automated
	InvoiceID     string     `json:"invoice_id,omitempty"`
	InvoiceNumber string     `json:"invoice_number,omitempty"`
	Sequence      *int64     `json:"sequence,omitempty"`
	Tone          string     `json:"tone,omitempty"`
	Recipient     string     `json:"recipient"`
	Subject       string     `json:"subject"`
	Body          string     `json:"body"`
	Status        string     `json:"status"`
	BusinessDate  Date       `json:"business_date"`
	SentAt        *time.Time `json:"sent_at"`
	Provider      string     `json:"provider,omitempty"`
	Error         string     `json:"error,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

const messageSelect = `SELECT m.id::text, m.kind, m.mode, coalesce(m.invoice_id::text, ''), coalesce(i.number, ''), m.sequence,
	coalesce(m.tone, ''), m.recipient, m.subject, m.body, m.status, m.business_date, m.sent_at, coalesce(m.provider, ''),
	coalesce(m.error, ''), m.created_at
	FROM outbound_messages m LEFT JOIN invoices i ON i.id = m.invoice_id `

func scanMessage(s scanner) (Message, error) {
	var m Message
	var seq sql.NullInt64
	var sent sql.NullTime
	err := s.Scan(&m.ID, &m.Kind, &m.Mode, &m.InvoiceID, &m.InvoiceNumber, &seq, &m.Tone, &m.Recipient, &m.Subject, &m.Body,
		&m.Status, &m.BusinessDate.Time, &sent, &m.Provider, &m.Error, &m.CreatedAt)
	if seq.Valid {
		m.Sequence = &seq.Int64
	}
	m.SentAt = timePtr(sent)
	if m.Kind == "invite" {
		// The link in an invitation is a credential for the invitee only; the log doesn't show it.
		m.Body = inviteLinkRe.ReplaceAllString(m.Body, "invite=…")
	}
	return m, err
}

func (a *App) ListMessages(ctx context.Context, invoiceID, kind string, limit int) ([]Message, error) {
	if invoiceID != "" && !ValidID(invoiceID) {
		return []Message{}, nil
	}
	rows, err := a.DB.QueryContext(ctx, messageSelect+`WHERE ($1 = '' OR m.invoice_id::text = $1) AND ($2 = '' OR m.kind = $2)
		ORDER BY m.created_at DESC, m.business_date DESC LIMIT $3`, invoiceID, kind, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (a *App) getMessage(ctx context.Context, q querier, id string) (Message, error) {
	m, err := scanMessage(q.QueryRowContext(ctx, messageSelect+`WHERE m.id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return m, notFound("message")
	}
	return m, err
}

type msgSpec struct {
	Kind      string // invoice, upcoming, overdue, receipt
	Tone      string // overdue only
	Sequence  int64  // overdue only
	PolicyID  string
	Mode      string // manual or automated
	InvoiceID string
	Dedupe    string
	CreatedBy string
}

// queueMessage renders the template for spec and queues the email. It returns "" when the
// dedupe key (or the one-live-reminder-number rule) says it was already queued or sent.
func (a *App) queueMessage(ctx context.Context, q querier, s msgSpec) (string, error) {
	var number, client, email, lang, link, company, optToken, currency, payToken string
	var outstanding, amount, daysOverdue int64
	var due time.Time
	var optedOut bool
	err := q.QueryRowContext(ctx, `SELECT o.number, o.counterparty_name, coalesce(c.email, ''), coalesce(c.language, co.language),
			o.outstanding_cents, o.amount_cents, o.due_date, o.days_overdue, coalesce(o.payment_link_url, ''), co.name,
			coalesce(c.optout_token, ''), o.currency::text, c.reminders_opted_out_at IS NOT NULL, coalesce(o.pay_token, '')
		FROM invoice_overview o JOIN counterparties c ON c.id = o.counterparty_id CROSS JOIN company co WHERE o.id = $1`, s.InvoiceID).
		Scan(&number, &client, &email, &lang, &outstanding, &amount, &due, &daysOverdue, &link, &company, &optToken, &currency, &optedOut, &payToken)
	if err != nil {
		return "", err
	}
	reminder := s.Kind == "upcoming" || s.Kind == "overdue"
	if reminder && optedOut {
		return "", conflict("opted_out", client+" opted out of reminders")
	}
	if email == "" {
		return "", conflict("no_email", client+" has no email address")
	}
	if link == "" && payToken != "" {
		link = "/pay/" + payToken // every invoice has a pay page, even one imported without a link
	}
	if strings.HasPrefix(link, "/") {
		link = a.PublicURL + link
	}
	// In emails the pay page shows under a presentable address (KERDOS_PAY_LINK_URL), e.g.
	// https://pay.kerdos.cy/<code>, instead of the server's own (often http://localhost:3000).
	if base := strings.TrimRight(a.PayLinkURL, "/"); base != "" && payToken != "" && strings.HasSuffix(link, "/pay/"+payToken) {
		link = base + "/" + payToken
	}
	shown := outstanding
	if s.Kind == "invoice" || s.Kind == "receipt" {
		shown = amount
	}
	vars := map[string]string{
		"{company_name}": company, "{client_name}": client, "{invoice_number}": number, "{amount}": money.Format(shown),
		"{due_date}": longDate(due), "{days_overdue}": strconv.FormatInt(daysOverdue, 10), "{payment_link}": link,
	}
	var tplID, subject, body string
	err = q.QueryRowContext(ctx, `SELECT id::text, subject, body FROM message_templates
		WHERE kind = $1 AND coalesce(tone, '') = $2 AND enabled AND language IN ($3, 'en')
		ORDER BY (language = $3) DESC LIMIT 1`, s.Kind, s.Tone, lang).Scan(&tplID, &subject, &body)
	if errors.Is(err, sql.ErrNoRows) {
		subject = "Payment reminder: invoice {invoice_number} due on {due_date}"
		body = "Dear {client_name},\n\nThis is a courtesy reminder that invoice {invoice_number} is due for payment on {due_date}.\n\n" +
			"Invoice: {invoice_number}\nAmount due: {amount}\nDue date: {due_date}\n\nIf you have already arranged payment, please disregard this message."
	} else if err != nil {
		return "", err
	}
	subject, body = render(subject, vars), render(body, vars)
	if reminder {
		// The user's own wording (the invoice's, else its owner's) replaces the company template.
		cs, cb, custom, err := a.customReminderText(ctx, q, s.InvoiceID, s.Kind, s.Tone)
		if err != nil {
			return "", err
		}
		if custom {
			v := map[string]string{"customerName": client, "invoiceNumber": number, "amount": plainAmount(shown), "currency": currency,
				"dueDate": longDate(due), "daysOverdue": strconv.FormatInt(daysOverdue, 10)}
			subject, body = remind.Render(cs, v), remind.Render(cb, v)
		}
		// Every reminder links to the invoice's pay page, even when the wording leaves the link out.
		if link != "" && !strings.Contains(body, link) {
			body += "\n\nPay online: " + link
		}
		// A receiver who is a user is told what paying today earns: it shrinks with every reminder.
		if user, err := a.receiverUser(ctx, q, s.InvoiceID); err != nil {
			return "", err
		} else if user != "" {
			if stars, err := a.starsOffered(ctx, q, s.InvoiceID); err != nil {
				return "", err
			} else if stars > 0 {
				body += fmt.Sprintf("\n\nPaying today earns you %d stars.", stars)
			}
		}
	}
	// Every email to a client is signed with the company's details, and a reminder says how to stop them.
	if s.Kind != "owner_summary" && s.Kind != "budget" {
		sig, err := a.companySignature(ctx, q)
		if err != nil {
			return "", err
		}
		body += "\n\n" + sig.text()
	}
	if reminder && optToken != "" {
		body += "\n\n--\nTo stop receiving payment reminders from us, opt out here: " + a.PublicURL + "/unsubscribe/" + optToken
	}
	var seq, tone any
	if s.Kind == "overdue" {
		seq, tone = s.Sequence, s.Tone
	}
	var id string
	err = q.QueryRowContext(ctx, `INSERT INTO outbound_messages (kind, mode, invoice_id, sequence, tone, policy_id, template_id,
			recipient, subject, body, language, dedupe_key, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT DO NOTHING RETURNING id::text`,
		s.Kind, s.Mode, s.InvoiceID, seq, tone, nullable(s.PolicyID), nullable(tplID), email, subject, body, lang, nullable(s.Dedupe), nullable(s.CreatedBy)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

func render(tpl string, vars map[string]string) string {
	pairs := make([]string, 0, len(vars)*2)
	for k, v := range vars {
		pairs = append(pairs, k, v)
	}
	return strings.NewReplacer(pairs...).Replace(tpl)
}

// SendQueued sends every queued email that is due, one row at a time. Rows are claimed with
// FOR UPDATE SKIP LOCKED, so several workers can run at once.
func (a *App) SendQueued(ctx context.Context) (int, error) {
	sent := 0
	for i := 0; i < 100; i++ {
		status, err := a.sendNext(ctx, "")
		if err != nil {
			return sent, err
		}
		if status == "" {
			break
		}
		if status == "sent" {
			sent++
		}
	}
	return sent, nil
}

// sendNext claims one queued email (only messageID, if given), checks that it should still
// go out, and sends it. It returns the email's new status, or "" when nothing was claimed.
func (a *App) sendNext(ctx context.Context, messageID string) (string, error) {
	status := ""
	err := a.tx(ctx, func(tx *sql.Tx) error {
		var id, kind, invoiceID, inviteID, to, subject, body string
		err := tx.QueryRowContext(ctx, `SELECT id::text, kind, coalesce(invoice_id::text, ''), coalesce(invite_id::text, ''), recipient, subject, body
			FROM outbound_messages WHERE status = 'queued' AND scheduled_for <= now() AND ($1 = '' OR id::text = $1)
			ORDER BY scheduled_for, created_at LIMIT 1 FOR UPDATE SKIP LOCKED`, messageID).
			Scan(&id, &kind, &invoiceID, &inviteID, &to, &subject, &body)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// Check again right before sending: the invoice may have been cancelled, paid or financed
		// since the email was queued (or the row may have been requeued by hand).
		if reason, err := a.staleReason(ctx, tx, kind, invoiceID, inviteID); err != nil {
			return err
		} else if reason != "" {
			a.Log.Info("email dropped", "to", to, "kind", kind, "reason", reason)
			status = "cancelled"
			_, err = tx.ExecContext(ctx, `UPDATE outbound_messages SET status = 'cancelled', error = $2 WHERE id = $1`, id, "not sent: "+reason)
			return err
		}
		msg := mail.Message{To: to, Subject: subject, Body: body}
		if invoiceID != "" && (kind == "invoice" || kind == "upcoming" || kind == "overdue") {
			// The invoice itself rides on the email and on every reminder, as it stands now.
			if e, err := a.loadEinvoice(ctx, tx, invoiceID, true); err != nil {
				a.Log.Warn("invoice PDF not attached", "invoice", invoiceID, "err", err)
			} else {
				msg.Attachments = []mail.Attachment{{Name: e.Jinius.PDFName, ContentType: "application/pdf", Data: e.Jinius.PDF}}
			}
		}
		providerID, sendErr := a.Mailer.Send(ctx, msg)
		if sendErr != nil {
			a.Log.Warn("email failed", "to", to, "err", sendErr)
			status = "failed"
			_, err = tx.ExecContext(ctx, `UPDATE outbound_messages SET status = 'failed', error = $2, provider = $3 WHERE id = $1`, id, sendErr.Error(), a.Mailer.Provider())
			return err
		}
		status = "sent"
		_, err = tx.ExecContext(ctx, `UPDATE outbound_messages SET status = 'sent', sent_at = now(), error = NULL, provider = $2, provider_message_id = $3 WHERE id = $1`,
			id, a.Mailer.Provider(), providerID)
		return err
	})
	return status, err
}

// staleReason says why an email about an invoice (or an invitation) must not go out any more,
// or "" if it may.
func (a *App) staleReason(ctx context.Context, q querier, kind, invoiceID, inviteID string) (string, error) {
	if kind == "invite" {
		var accepted, revoked, expired bool
		err := q.QueryRowContext(ctx, `SELECT accepted_at IS NOT NULL, revoked_at IS NOT NULL, expires_at <= now() FROM invites WHERE id = $1`,
			nullable(inviteID)).Scan(&accepted, &revoked, &expired)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return "the invitation no longer exists", nil
		case err != nil:
			return "", err
		case accepted:
			return "the invitation was already accepted", nil
		case revoked:
			return "the invitation was cancelled", nil
		case expired:
			return "the invitation expired", nil
		}
		return "", nil
	}
	if invoiceID == "" {
		return "", nil
	}
	var status string
	var financed, optedOut bool
	var outstanding int64
	err := q.QueryRowContext(ctx, `SELECT o.status, o.is_financed, o.outstanding_cents, c.reminders_opted_out_at IS NOT NULL
		FROM invoice_overview o JOIN counterparties c ON c.id = o.counterparty_id WHERE o.id = $1`, invoiceID).
		Scan(&status, &financed, &outstanding, &optedOut)
	if errors.Is(err, sql.ErrNoRows) {
		return "the invoice no longer exists", nil
	}
	if err != nil {
		return "", err
	}
	switch {
	case status == "cancelled":
		return "the invoice was cancelled", nil
	case kind != "upcoming" && kind != "overdue":
		return "", nil // invoice and receipt emails still go out once the invoice is paid
	case status == "paid" || outstanding <= 0:
		return "the invoice is paid", nil
	case financed:
		return "the invoice is financed, so it isn't chased", nil
	case optedOut:
		return "the client opted out of reminders", nil
	}
	return "", nil
}

// SendNow sends one queued email immediately and returns it with its real status: "sent",
// "failed" (with the error) or "cancelled". If the worker is sending it at that moment, this
// waits a few seconds for the outcome; it can come back still "queued" if the server is slow.
func (a *App) SendNow(ctx context.Context, messageID string) (Message, error) {
	if _, err := a.sendNext(ctx, messageID); err != nil {
		return Message{}, err
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		m, err := a.getMessage(ctx, a.DB, messageID)
		if err != nil || m.Status != "queued" || time.Now().After(deadline) {
			return m, err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// RetryMessage sends a failed email again, at once, with the same text.
func (a *App) RetryMessage(ctx context.Context, u User, id string) (Message, error) {
	if !ValidID(id) {
		return Message{}, notFound("email")
	}
	m, err := a.getMessage(ctx, a.DB, id)
	if err != nil {
		return m, err
	}
	if m.Status != "failed" {
		return m, conflict("not_failed", "only failed emails can be retried; this one is "+m.Status)
	}
	res, err := a.DB.ExecContext(ctx, `UPDATE outbound_messages SET status = 'queued', error = NULL, scheduled_for = now() WHERE id = $1 AND status = 'failed'`, id)
	if sqlState(err) == "23505" {
		return m, conflict("superseded", "a later reminder with the same number was already sent, so this one isn't needed")
	}
	if err != nil {
		return m, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return m, conflict("not_failed", "this email is no longer failed")
	}
	a.audit(ctx, a.DB, u.ID, "email.retried", "outbound_message", id, nil)
	return a.SendNow(ctx, id)
}

// Run is the background worker: queue reminders that are due and send queued emails, on
// every tick and whenever Kick is called.
func (a *App) Run(ctx context.Context, every time.Duration) {
	a.init()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if _, err := a.QueueDueReminders(ctx); err != nil && ctx.Err() == nil {
			a.Log.Error("queue reminders", "err", err)
		}
		if _, err := a.SettlePendingPayments(ctx); err != nil && ctx.Err() == nil {
			a.Log.Error("settle pending payments", "err", err)
		}
		if time.Since(a.jiniusLastSync) >= a.JiniusSyncEvery {
			res, err := a.SyncJinius(ctx, User{})
			if err != nil && ctx.Err() == nil {
				a.Log.Error("sync Jinius", "err", err)
			} else if len(res.Errors) > 0 || res.Sent > 0 || res.Updated > 0 {
				a.Log.Info("synced Jinius", "provider", res.Provider, "sent", res.Sent, "updated", res.Updated, "errors", res.Errors)
			}
		}
		if _, err := a.SendQueued(ctx); err != nil && ctx.Err() == nil {
			a.Log.Error("send emails", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-a.kick:
		}
	}
}

// signature is the company's details under "Kind regards," in an email to a client. Anything the
// company hasn't filled in is left out.
type signature struct{ Name, Legal, Address, Postcode, City, Email, Phone, VAT string }

func (s signature) text() string {
	lines := []string{"Kind regards,", s.Name}
	if s.Legal != "" && s.Legal != s.Name {
		lines = append(lines, s.Legal)
	}
	var place []string
	for _, part := range []string{s.Address, strings.TrimSpace(s.Postcode + " " + s.City)} {
		if part != "" {
			place = append(place, part)
		}
	}
	if len(place) > 0 {
		lines = append(lines, strings.Join(place, ", "))
	}
	for _, f := range [][2]string{{"Email", s.Email}, {"Phone", s.Phone}, {"VAT no.", s.VAT}} {
		if f[1] != "" {
			lines = append(lines, f[0]+": "+f[1])
		}
	}
	return strings.Join(lines, "\n")
}

// companySignature is the company's details for the end of an email to a client.
func (a *App) companySignature(ctx context.Context, q querier) (signature, error) {
	var s signature
	err := q.QueryRowContext(ctx, `SELECT name, coalesce(legal_name, ''), coalesce(address, ''), coalesce(postcode, ''), coalesce(city, ''),
			coalesce(email, ''), coalesce(phone, ''), coalesce(vat_number, '') FROM company`).
		Scan(&s.Name, &s.Legal, &s.Address, &s.Postcode, &s.City, &s.Email, &s.Phone, &s.VAT)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	return s, err
}
