package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// A reminder campaign is one invoice's reminders and the chat about them. Clicking Remind on an
// invoice opens its campaign, making it if there is none. Each campaign has exactly one chat of its
// own (campaign_chats.campaign_id is its primary key), so two campaigns never share messages, and
// there is no chat that lists them all.

type Campaign struct {
	ID        string    `json:"id"`
	InvoiceID string    `json:"invoice_id"`
	CreatedAt time.Time `json:"created_at"`
}

type campaignKey struct{}

type campaignScope struct{ id, invoiceID string }

func withCampaign(ctx context.Context, id, invoiceID string) context.Context {
	return context.WithValue(ctx, campaignKey{}, campaignScope{id, invoiceID})
}

// campaignFrom is the campaign whose chat a message belongs to, set while one is being handled.
func campaignFrom(ctx context.Context) (id, invoiceID string) {
	s, _ := ctx.Value(campaignKey{}).(campaignScope)
	return s.id, s.invoiceID
}

// OpenCampaign returns the invoice's campaign, making it first if there is none. created says which.
func (a *App) OpenCampaign(ctx context.Context, u User, invoiceID string) (Campaign, bool, error) {
	if !ValidID(invoiceID) {
		return Campaign{}, false, notFound("invoice")
	}
	var direction, number, client, due string
	var outstanding int64
	err := a.DB.QueryRowContext(ctx, `SELECT direction, number, counterparty_name, outstanding_cents, to_char(due_date, 'DD Mon YYYY')
		FROM invoice_overview WHERE id = $1`, invoiceID).Scan(&direction, &number, &client, &outstanding, &due)
	if errors.Is(err, sql.ErrNoRows) {
		return Campaign{}, false, notFound("invoice")
	}
	if err != nil {
		return Campaign{}, false, err
	}
	if direction != "receivable" {
		return Campaign{}, false, conflict("not_receivable", "only an invoice you sent can have reminders")
	}
	c := Campaign{InvoiceID: invoiceID}
	created := true
	err = a.DB.QueryRowContext(ctx, `INSERT INTO campaigns (invoice_id, created_by) VALUES ($1, $2)
		ON CONFLICT (invoice_id) DO NOTHING RETURNING id::text, created_at`, invoiceID, nullable(u.ID)).Scan(&c.ID, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		created = false
		err = a.DB.QueryRowContext(ctx, `SELECT id::text, created_at FROM campaigns WHERE invoice_id = $1`, invoiceID).Scan(&c.ID, &c.CreatedAt)
	}
	if err != nil {
		return Campaign{}, false, err
	}
	if created {
		what := fmt.Sprintf("%s is outstanding on invoice %s to %s, due %s.", moneyFormat(outstanding), number, client, due)
		if outstanding <= 0 {
			what = fmt.Sprintf("Invoice %s to %s is paid.", number, client)
		}
		_, err = a.addChat(withCampaign(ctx, c.ID, invoiceID), a.DB, "", "assistant",
			what+" Say \"Remind now\" to send a reminder, or ask me anything about it.", "", nil,
			map[string]any{"type": "suggestions", "chips": []string{"Remind now"}})
		if err != nil {
			return c, created, err
		}
	}
	return c, created, nil
}

// inCampaign returns ctx scoped to the campaign's chat.
func (a *App) inCampaign(ctx context.Context, campaignID string) (context.Context, error) {
	if !ValidID(campaignID) {
		return ctx, notFound("campaign")
	}
	var invoiceID string
	err := a.DB.QueryRowContext(ctx, `SELECT invoice_id::text FROM campaigns WHERE id = $1`, campaignID).Scan(&invoiceID)
	if errors.Is(err, sql.ErrNoRows) {
		return ctx, notFound("campaign")
	}
	if err != nil {
		return ctx, err
	}
	return withCampaign(ctx, campaignID, invoiceID), nil
}

// ListCampaignChat returns the last limit messages of one campaign's chat, oldest first.
func (a *App) ListCampaignChat(ctx context.Context, campaignID string, limit int) ([]ChatMessage, error) {
	ctx, err := a.inCampaign(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	return a.listChat(ctx, campaignID, limit)
}

// CampaignChat handles one message sent in a campaign's chat.
func (a *App) CampaignChat(ctx context.Context, u User, campaignID, text string) ([]ChatMessage, error) {
	ctx, err := a.inCampaign(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	return a.Chat(ctx, u, text)
}

// implicitInvoice reports whether a "remind" in a campaign's chat names no one, so it means the
// campaign's own invoice.
func implicitInvoice(client string) bool {
	switch strings.ToLower(strings.TrimSpace(client)) {
	case "", "now", "it", "this", "this one", "them", "this invoice", "the invoice", "again":
		return true
	}
	return false
}
