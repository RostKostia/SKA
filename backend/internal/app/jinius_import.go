package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RostKostia/SKA/backend/internal/jinius"
)

// JiniusImportResult is what "Import from Jinius" did.
type JiniusImportResult struct {
	Provider string   `json:"provider"` // jinius, or mock when no Jinius account is connected
	Imported int      `json:"imported"` // new invoices in Kerdos
	Linked   int      `json:"linked"`   // Kerdos invoices with the same number, now tied to their Jinius copy
	Existing int      `json:"existing"` // already imported: status refreshed
	Skipped  int      `json:"skipped"`  // voided or empty on Jinius
	Emails   int      `json:"emails"`   // clients and suppliers who got their email from Jinius
	Errors   []string `json:"errors"`
}

// ImportFromJinius reads the invoices on Jinius, the ones we issued (receivable) and the ones
// issued to us (payable), and adds the missing ones to Kerdos. It only reads from Jinius: nothing
// is sent, no email goes out. Clients and suppliers are matched by VAT number, TIC, registration
// number or name, and created when new. Lines are kept when they add up exactly to the Jinius
// totals (no discounts); otherwise the invoice keeps Jinius's totals without lines.
func (a *App) ImportFromJinius(ctx context.Context, u User) (JiniusImportResult, error) {
	res := JiniusImportResult{Provider: a.Deliverer.Name(), Errors: []string{}}
	imp, ok := a.Deliverer.(jinius.Importer)
	if !ok || res.Provider != "jinius" {
		return res, nil
	}
	for _, direction := range []string{"receivable", "payable"} {
		list, err := imp.ListInvoices(ctx, direction)
		if err != nil {
			res.Errors = append(res.Errors, direction+" invoices: "+errMessage(err))
			continue
		}
		for _, r := range list {
			outcome, err := a.importOne(ctx, u, direction, r)
			if err != nil {
				res.Errors = append(res.Errors, r.Number+": "+errMessage(err))
				continue
			}
			switch outcome {
			case "imported":
				res.Imported++
			case "linked":
				res.Linked++
			case "existing":
				res.Existing++
			default:
				res.Skipped++
			}
		}
	}
	if n, err := a.fillEmailsFromJinius(ctx, ""); err != nil {
		res.Errors = append(res.Errors, "emails: "+errMessage(err))
	} else {
		res.Emails = n
	}
	if len(res.Errors) > 20 {
		res.Errors = append(res.Errors[:20], fmt.Sprintf("and %d more", len(res.Errors)-20))
	}
	a.audit(ctx, a.DB, u.ID, "jinius.imported", "company", "", map[string]any{"imported": res.Imported, "linked": res.Linked, "existing": res.Existing})
	return res, nil
}

func (a *App) importOne(ctx context.Context, u User, direction string, r jinius.RemoteInvoice) (string, error) {
	if r.ID == "" || strings.TrimSpace(r.Number) == "" {
		return "skipped", nil
	}
	outcome := ""
	acct := a.jiniusAccount(ctx)
	err := a.tx(ctx, func(tx *sql.Tx) error {
		// Already here for this account: refresh its Jinius status (the status sync books payments).
		var existing string
		err := tx.QueryRowContext(ctx, `SELECT id::text FROM invoices WHERE provider = 'jinius' AND external_id = $1
			AND coalesce(jinius_account, '') = $2 AND direction = $3`, r.ID, acct, direction).Scan(&existing)
		if err == nil {
			outcome = "existing"
			_, err = tx.ExecContext(ctx, `UPDATE invoices SET jinius_status = $2, jinius_synced_at = now() WHERE id = $1`, existing, r.Status)
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if r.Status == jinius.StatusVoided || r.TotalCents <= 0 || r.VATCents < 0 || r.VATCents > r.TotalCents {
			outcome = "skipped"
			return nil
		}
		// One of ours with the same serial number (issued before the link was kept): tie them.
		if direction == "receivable" {
			var id string
			err := tx.QueryRowContext(ctx, `SELECT id::text FROM invoices WHERE direction = 'receivable' AND number = $1
				AND coalesce(jinius_account, '') IN ('', $2)`, r.Number, acct).Scan(&id)
			if err == nil {
				outcome = "linked"
				_, err = tx.ExecContext(ctx, `UPDATE invoices SET provider = 'jinius', external_id = $2, jinius_status = $3, jinius_error = NULL,
					jinius_synced_at = now(), jinius_account = nullif($4, '') WHERE id = $1`, id, r.ID, r.Status, acct)
				return err
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		cpID, err := a.matchParty(ctx, tx, r.Other)
		if err != nil {
			return err
		}
		issue, due := r.IssueDate, r.DueDate
		if issue.IsZero() {
			issue = time.Now().UTC()
		}
		if due.Before(issue) {
			due = issue
		}
		desc := strings.TrimSpace(r.Description)
		lines, ok := rebuildLines(r)
		if desc == "" && len(r.Lines) > 0 {
			desc = r.Lines[0].Description
			if len(r.Lines) > 1 {
				desc = fmt.Sprintf("%s and %d more", desc, len(r.Lines)-1)
			}
		}
		if desc == "" {
			desc = "Invoice " + r.Number + " from Jinius"
		}
		var id string
		err = tx.QueryRowContext(ctx, `INSERT INTO invoices (number, direction, counterparty_id, description, amount_cents, vat_cents, currency,
				issue_date, due_date, status, source, provider, external_id, sent_at, jinius_status, jinius_synced_at, created_by, jinius_account)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'sent', 'import', 'jinius', $10, now(), $11, now(), $12, nullif($13, ''))
			ON CONFLICT DO NOTHING RETURNING id::text`,
			r.Number, direction, cpID, desc, r.TotalCents, r.VATCents, r.Currency, issue, due, r.ID, r.Status, nullable(u.ID), acct).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			outcome = "skipped" // same number from the same supplier already here
			return nil
		}
		if err != nil {
			return err
		}
		if ok {
			for i, l := range lines {
				rate, _ := jinius.RateHundredths(l.TaxCode)
				if _, err := tx.ExecContext(ctx, `INSERT INTO invoice_lines (invoice_id, position, description, quantity, unit, unit_price_cents, vat_rate_percent, tax_code)
					VALUES ($1, $2, $3, $4::numeric, $5, $6, $7::numeric, $8)`, id, i+1, l.Description, milliText(l.QuantityMilli), kerdosUnit(l.Unit),
					l.UnitPriceCents, fmt.Sprintf("%d.%02d", rate/100, rate%100), l.TaxCode); err != nil {
					return err
				}
			}
		}
		// What Jinius says is paid is booked as a Jinius-confirmed payment.
		paidCents := r.PaidCents
		if r.Status == jinius.StatusPaid {
			paidCents = r.TotalCents
		}
		if paidCents > r.TotalCents {
			paidCents = r.TotalCents
		}
		if paidCents > 0 {
			if _, err := a.applyJiniusPaid(ctx, tx, id, r.ID, paidCents); err != nil {
				return err
			}
		}
		a.audit(ctx, tx, u.ID, "invoice.imported", "invoice", id, map[string]any{"from": "jinius", "jinius_id": r.ID, "with_lines": ok})
		outcome = "imported"
		return nil
	})
	return outcome, err
}

// matchParty finds the client or supplier by VAT number, TIC, registration number or name, or
// creates them from what Jinius has.
func (a *App) matchParty(ctx context.Context, tx *sql.Tx, p jinius.Party) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT id::text FROM counterparties
		WHERE (nullif($1, '') IS NOT NULL AND upper(vat_number) = upper($1))
		   OR (nullif($2, '') IS NOT NULL AND upper(tax_id) = upper($2))
		   OR (nullif($3, '') IS NOT NULL AND upper(company_reg_number) = upper($3))
		   OR (nullif($4, '') IS NOT NULL AND lower(name) = lower($4))
		ORDER BY created_at LIMIT 1`, p.VATNumber, p.TaxID, p.RegNumber, strings.TrimSpace(p.Name)).Scan(&id)
	if err == nil {
		_, err = tx.ExecContext(ctx, `UPDATE counterparties SET vat_number = coalesce(vat_number, nullif($2, '')), tax_id = coalesce(tax_id, nullif($3, '')),
			company_reg_number = coalesce(company_reg_number, nullif($4, '')), address = coalesce(address, nullif($5, '')),
			city = coalesce(city, nullif($6, '')), postcode = coalesce(postcode, nullif($7, '')) WHERE id = $1`,
			id, p.VATNumber, p.TaxID, p.RegNumber, p.Address, p.City, p.Postcode)
		return id, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		for _, v := range []string{p.VATNumber, p.TaxID, p.RegNumber} {
			if v != "" {
				name = "Jinius company " + v
				break
			}
		}
	}
	if name == "" {
		name = "Unknown Jinius company"
	}
	country := strings.ToUpper(p.CountryCode)
	if len(country) != 2 {
		country = "CY"
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO counterparties (name, vat_number, tax_id, company_reg_number, address, city, postcode, country_code)
		VALUES ($1, nullif($2, ''), nullif($3, ''), nullif($4, ''), nullif($5, ''), nullif($6, ''), nullif($7, ''), $8)
		ON CONFLICT (lower(name)) DO UPDATE SET updated_at = now() RETURNING id::text`,
		name, p.VATNumber, p.TaxID, p.RegNumber, p.Address, p.City, p.Postcode, country).Scan(&id)
	return id, err
}

// rebuildLines returns the Jinius lines when Kerdos's own rounding gives exactly Jinius's totals.
func rebuildLines(r jinius.RemoteInvoice) ([]jinius.Line, bool) {
	if r.Discount || len(r.Lines) == 0 {
		return nil, false
	}
	var net, vat int64
	for _, l := range r.Lines {
		if _, ok := jinius.TaxCodes[l.TaxCode]; !ok || l.QuantityMilli <= 0 || l.UnitPriceCents < 0 || strings.TrimSpace(l.Description) == "" {
			return nil, false
		}
		n := (l.QuantityMilli*l.UnitPriceCents*2 + 1000) / 2000
		net += n
		vat += jinius.VATCents(n, l.TaxCode)
	}
	if net+vat != r.TotalCents || vat != r.VATCents {
		return nil, false
	}
	return r.Lines, true
}

func kerdosUnit(jiniusUnit string) string {
	switch jiniusUnit {
	case "Hours":
		return "hour"
	case "Days":
		return "day"
	case "Pieces", "Boxes", "Kilos", "Litres", "Meters", "Kilometers", "SquareMeters", "CubicMeters", "KilowattHours":
		return "item"
	}
	return "service"
}

func milliText(m int64) string {
	s := fmt.Sprintf("%d", m/1000)
	if f := m % 1000; f != 0 {
		s += "." + strings.TrimRight(fmt.Sprintf("%03d", f), "0")
	}
	return s
}

// fillEmailsFromJinius gives every client or supplier without an email the one Jinius has for
// them (from remittances), and returns how many it filled. Only id is set: just that one.
func (a *App) fillEmailsFromJinius(ctx context.Context, id string) (int, error) {
	finder, ok := a.Deliverer.(jinius.EmailFinder)
	if !ok || a.Deliverer.Name() != "jinius" {
		return 0, nil
	}
	known, err := finder.KnownEmails(ctx)
	if err != nil || len(known) == 0 {
		return 0, err
	}
	rows, err := a.DB.QueryContext(ctx, `SELECT id::text, name, coalesce(vat_number, ''), coalesce(tax_id, ''), coalesce(company_reg_number, '')
		FROM counterparties WHERE (email IS NULL OR email = '') AND ($1 = '' OR id::text = $1)`, id)
	if err != nil {
		return 0, err
	}
	type cp struct {
		id string
		p  jinius.Party
	}
	var list []cp
	for rows.Next() {
		var c cp
		if err := rows.Scan(&c.id, &c.p.Name, &c.p.VATNumber, &c.p.TaxID, &c.p.RegNumber); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, c)
	}
	rows.Close()
	filled := 0
	for _, c := range list {
		if email := jinius.EmailFor(known, c.p); email != "" {
			if _, err := a.DB.ExecContext(ctx, `UPDATE counterparties SET email = $2, updated_at = now() WHERE id = $1 AND (email IS NULL OR email = '')`, c.id, email); err != nil {
				return filled, err
			}
			filled++
		}
	}
	return filled, nil
}

// FindEmailOnJinius looks one client's email up on Jinius and saves it when found.
func (a *App) FindEmailOnJinius(ctx context.Context, u User, id string) (map[string]any, error) {
	if !ValidID(id) {
		return nil, notFound("counterparty")
	}
	if a.Deliverer.Name() != "jinius" {
		return map[string]any{"email": "", "note": "Jinius isn't connected: connect it on the Account page."}, nil
	}
	if _, err := a.fillEmailsFromJinius(ctx, id); err != nil {
		return nil, err
	}
	var email string
	if err := a.DB.QueryRowContext(ctx, `SELECT coalesce(email, '') FROM counterparties WHERE id = $1`, id).Scan(&email); err != nil {
		return nil, err
	}
	if email == "" {
		return map[string]any{"email": "", "note": "Jinius has no email for them. Its invoices carry none; only payments you sent them through Jinius do."}, nil
	}
	a.audit(ctx, a.DB, u.ID, "counterparty.email_from_jinius", "counterparty", id, nil)
	return map[string]any{"email": email, "note": "Found on Jinius."}, nil
}
