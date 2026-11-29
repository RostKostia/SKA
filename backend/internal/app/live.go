package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/RostKostia/SKA/backend/internal/jinius"
)

// Live mode (migration 14): once the company goes live, the sample invoices are gone, the
// database refuses mock invoices, the demo reset and skip-time are off, and invoices need Jinius.

// IsLive says whether the company went live.
func (a *App) IsLive(ctx context.Context) bool {
	var live bool
	if err := a.DB.QueryRowContext(ctx, `SELECT coalesce((SELECT live FROM company), false)`).Scan(&live); err != nil {
		return false
	}
	return live
}

// demoOn: the demo tools (reset, skip time) work only with KERDOS_DEMO=1 and before going live.
func (a *App) demoOn(ctx context.Context) bool { return a.Demo && !a.IsLive(ctx) }

// GoLiveResult is what going live did.
type GoLiveResult struct {
	Removed int  `json:"removed"` // sample invoices deleted
	Live    bool `json:"live"`
}

// GoLive deletes the sample (mock) invoices and turns live mode on. Only with the real Jinius
// connected, so there is a way to send invoices afterwards.
func (a *App) GoLive(ctx context.Context, u User) (GoLiveResult, error) {
	if a.Deliverer.Name() != "jinius" {
		return GoLiveResult{}, conflict("jinius_required", "Connect Jinius on the Account page first: once live, invoices go only through Jinius.")
	}
	var n int
	if err := a.DB.QueryRowContext(ctx, `SELECT go_live()`).Scan(&n); err != nil {
		return GoLiveResult{}, err
	}
	a.audit(ctx, a.DB, u.ID, "company.went_live", "company", "", map[string]any{"removed_sample_invoices": n})
	return GoLiveResult{Removed: n, Live: true}, nil
}

// SendAllResult is what "Send all to Jinius" did.
type SendAllResult struct {
	Sent    int      `json:"sent"`    // now on Jinius
	Skipped []string `json:"skipped"` // not sent, and why
	Errors  []string `json:"errors"`
}

// SendAllToJinius issues every open invoice of ours that isn't on Jinius yet. Drafts go through
// the normal send (Jinius and the email); invoices already emailed are only issued on Jinius, with
// their PDF, and no second email goes out. Sample (mock) invoices and paid or cancelled ones are
// left alone; so are clients without two of VAT number, TIC and registration number.
func (a *App) SendAllToJinius(ctx context.Context, u User) (SendAllResult, error) {
	res := SendAllResult{Skipped: []string{}, Errors: []string{}}
	if a.Deliverer.Name() != "jinius" {
		return res, conflict("jinius_required", "Connect Jinius on the Account page first.")
	}
	rows, err := a.DB.QueryContext(ctx, `SELECT o.id::text, o.number, o.status, o.counterparty_name,
			(CASE WHEN coalesce(c.vat_number, '') <> '' THEN 1 ELSE 0 END + CASE WHEN coalesce(c.tax_id, '') <> '' THEN 1 ELSE 0 END
			 + CASE WHEN coalesce(c.company_reg_number, '') <> '' THEN 1 ELSE 0 END) AS ids
		FROM invoice_overview o JOIN counterparties c ON c.id = o.counterparty_id
		WHERE o.direction = 'receivable' AND o.status IN ('draft', 'sent') AND o.outstanding_cents > 0
		  AND o.provider IS NULL
		  AND coalesce((SELECT j.jinius_account FROM invoices j WHERE j.id = o.id), '') IN ('', $1)
		ORDER BY o.issue_date, o.number`, a.jiniusAccount(ctx))
	if err != nil {
		return res, err
	}
	type open struct {
		id, number, status, client string
		ids                        int
	}
	var list []open
	for rows.Next() {
		var o open
		if err := rows.Scan(&o.id, &o.number, &o.status, &o.client, &o.ids); err != nil {
			rows.Close()
			return res, err
		}
		list = append(list, o)
	}
	rows.Close()
	noIDs := map[string][]string{}
	for _, o := range list {
		if o.ids < 2 {
			noIDs[o.client] = append(noIDs[o.client], o.number)
			continue
		}
		if o.status == "draft" {
			if _, err := a.sendInvoice(ctx, u, o.id); err != nil {
				res.Errors = append(res.Errors, o.number+": "+errMessage(err))
			} else {
				res.Sent++
			}
			continue
		}
		if err := a.issueOnJinius(ctx, u, o.id); err != nil {
			if errors.Is(err, jinius.ErrRecipientNotOnJinius) {
				res.Skipped = append(res.Skipped, o.number+": "+o.client+" isn't on Jinius with these numbers")
			} else {
				res.Errors = append(res.Errors, o.number+": "+errMessage(err))
			}
			continue
		}
		res.Sent++
	}
	for client, numbers := range noIDs {
		res.Skipped = append(res.Skipped, fmt.Sprintf("%s (%s): add two of VAT number, TIC and registration number", client, strings.Join(numbers, ", ")))
	}
	return res, nil
}

// issueOnJinius puts an invoice that already went out by email on Jinius too.
func (a *App) issueOnJinius(ctx context.Context, u User, id string) error {
	e, err := a.loadEinvoice(ctx, a.DB, id, true)
	if err != nil {
		return err
	}
	d, err := a.Deliverer.Deliver(ctx, e.Jinius)
	if err != nil {
		a.noteJiniusError(ctx, id, err.Error())
		return err
	}
	return a.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE invoices SET provider = $2, external_id = $3, jinius_status = nullif($4, ''),
			jinius_error = nullif($5, ''), jinius_synced_at = now(), jinius_account = coalesce(jinius_account, nullif($6, '')) WHERE id = $1`,
			id, d.Provider, d.ExternalID, d.Status, strings.Join(d.Warnings, "; "), a.jiniusAccount(ctx)); err != nil {
			return err
		}
		a.audit(ctx, tx, u.ID, "invoice.issued_on_jinius", "invoice", id, map[string]any{"external_id": d.ExternalID})
		return nil
	})
}
