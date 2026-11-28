package app

// The tabs of the Sheets export, written for the business's accountant: one row per invoice
// line with net, VAT and gross, real numbers and dates, and a VAT summary per quarter. All of
// it is read in one repeatable-read transaction, so every tab describes the same moment.

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"
	"time"
	_ "time/tzdata" // the company's time zone works even where the OS has no zone database (Windows)

	"github.com/RostKostia/SKA/backend/internal/sheets"
)

type book struct {
	Title      string
	TimeZone   string
	AsOf       time.Time // kerdos_today()
	ExportedAt time.Time
	Tabs       []sheets.Tab
}

type company struct {
	Name, LegalName, TaxID, Currency, TimeZone string
	VATRegistered                              bool
	VATRate                                    float64
	ClockOffset                                int
	Today                                      time.Time
}

func (a *App) buildBook(ctx context.Context, u User, googleEmail string) (book, error) {
	tx, err := a.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return book{}, err
	}
	defer tx.Rollback()

	var c company
	err = tx.QueryRowContext(ctx, `SELECT name, coalesce(legal_name, ''), coalesce(tax_id, ''), currency, timezone, vat_registered,
		vat_rate_percent, clock_offset_days, kerdos_today() FROM company`).
		Scan(&c.Name, &c.LegalName, &c.TaxID, &c.Currency, &c.TimeZone, &c.VATRegistered, &c.VATRate, &c.ClockOffset, &c.Today)
	if err == sql.ErrNoRows {
		return book{}, conflict("no_company", "There's no business data yet: load db/seed/sample.sql.")
	}
	if err != nil {
		return book{}, err
	}
	loc, err := time.LoadLocation(c.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	b := book{Title: "Kerdos · " + c.Name + " · accounts", TimeZone: c.TimeZone, AsOf: c.Today, ExportedAt: time.Now()}

	builders := []func(context.Context, *sql.Tx, *time.Location) (sheets.Tab, error){
		tabVAT, tabSales, tabPurchases, tabPayments, tabCounterparties, tabBankAccounts, tabBankTransactions,
		tabForecast, tabCashflows, tabFinancing,
	}
	b.Tabs = append(b.Tabs, tabAbout(c, u, googleEmail, b.ExportedAt, loc))
	for _, build := range builders {
		t, err := build(ctx, tx, loc)
		if err != nil {
			return book{}, fmt.Errorf("sheets tab: %w", err)
		}
		b.Tabs = append(b.Tabs, t)
	}
	return b, tx.Commit()
}

// ---------------------------------------------------------------- small helpers

func words(s string) string { return strings.ReplaceAll(s, "_", " ") }

func yesNo(b bool) sheets.Cell {
	if b {
		return sheets.Text("Yes")
	}
	return sheets.Text("No")
}

func optDate(t sql.NullTime) sheets.Cell {
	if !t.Valid {
		return sheets.Blank()
	}
	return sheets.Date(t.Time)
}

func optDateTime(t sql.NullTime, loc *time.Location) sheets.Cell {
	if !t.Valid {
		return sheets.Blank()
	}
	return sheets.DateTime(t.Time, loc)
}

func optMoney(n sql.NullInt64) sheets.Cell {
	if !n.Valid {
		return sheets.Blank()
	}
	return sheets.Money(n.Int64)
}

func optInt(n sql.NullInt64) sheets.Cell {
	if !n.Valid {
		return sheets.Blank()
	}
	return sheets.Int(n.Int64)
}

func optNumber(n sql.NullFloat64) sheets.Cell {
	if !n.Valid {
		return sheets.Blank()
	}
	return sheets.Number(n.Float64)
}

// collect runs a query and turns each row into cells.
func collect(ctx context.Context, tx *sql.Tx, query string, scan func(*sql.Rows) ([]sheets.Cell, error), args ...any) ([][]sheets.Cell, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]sheets.Cell
	for rows.Next() {
		r, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- About

func tabAbout(c company, u User, googleEmail string, at time.Time, loc *time.Location) sheets.Tab {
	vat := "No"
	if c.VATRegistered {
		vat = fmt.Sprintf("Yes, standard rate %g%%", c.VATRate)
	}
	rows := [][]sheets.Cell{
		{sheets.Text("Business"), sheets.Text(c.Name)},
		{sheets.Text("Legal name"), sheets.Text(c.LegalName)},
		{sheets.Text("Tax ID"), sheets.Text(c.TaxID)},
		{sheets.Text("VAT registered"), sheets.Text(vat)},
		{sheets.Text("Currency"), sheets.Text(c.Currency)},
		{sheets.Text("Figures as of"), sheets.Date(c.Today)},
	}
	if c.ClockOffset > 0 {
		rows = append(rows, []sheets.Cell{sheets.Text("Demo clock"),
			sheets.Text(fmt.Sprintf("Moved forward %s with Skip time, so dates are in the demo's future.", plural(int64(c.ClockOffset), "day")))})
	}
	rows = append(rows,
		[]sheets.Cell{sheets.Text("Exported at"), sheets.DateTime(at, loc)},
		[]sheets.Cell{sheets.Text("Exported by"), sheets.Text(strings.TrimSpace(u.Name + " <" + u.Email + ">"))},
		[]sheets.Cell{sheets.Text("Google account"), sheets.Text(googleEmail)},
		[]sheets.Cell{sheets.Text("Sales, Purchases"), sheets.Text("One row per invoice line, with net, VAT and gross. Drafts and cancelled invoices are listed without amounts, so the numbering has no gaps.")},
		[]sheets.Cell{sheets.Text("Payments"), sheets.Text("Only confirmed payments: through Jinius OneBank, marked paid in Jinius, or a client's \"I paid\" you accepted. Confirmed by says which.")},
		[]sheets.Cell{sheets.Text("VAT by quarter"), sheets.Text("By invoice issue date, from sent and paid invoices. Drafts and cancelled invoices are left out.")},
		[]sheets.Cell{sheets.Text("Forecast"), sheets.Text(forecastMethod)},
		[]sheets.Cell{sheets.Text("Editing"), sheets.Text(sheets.LockNote)},
	)
	return sheets.Tab{Title: "About", Headers: []string{"Item", "Value"}, Rows: rows}
}

// ---------------------------------------------------------------- VAT by quarter

func tabVAT(ctx context.Context, tx *sql.Tx, _ *time.Location) (sheets.Tab, error) {
	rows, err := collect(ctx, tx, `
		WITH l AS (
			SELECT i.direction, date_trunc('quarter', i.issue_date)::date AS q,
			       coalesce(l.net_cents, i.amount_cents - i.vat_cents) AS net, coalesce(l.vat_cents, i.vat_cents) AS vat
			FROM invoices i LEFT JOIN invoice_lines l ON l.invoice_id = i.id
			WHERE i.status IN ('sent', 'paid'))
		SELECT q, (q + interval '3 months' - interval '1 day')::date,
		       coalesce(sum(net) FILTER (WHERE direction = 'receivable'), 0)::bigint,
		       coalesce(sum(vat) FILTER (WHERE direction = 'receivable'), 0)::bigint,
		       coalesce(sum(net) FILTER (WHERE direction = 'payable'), 0)::bigint,
		       coalesce(sum(vat) FILTER (WHERE direction = 'payable'), 0)::bigint
		FROM l GROUP BY q ORDER BY q`,
		func(r *sql.Rows) ([]sheets.Cell, error) {
			var from, to time.Time
			var salesNet, outVAT, buyNet, inVAT int64
			if err := r.Scan(&from, &to, &salesNet, &outVAT, &buyNet, &inVAT); err != nil {
				return nil, err
			}
			label := fmt.Sprintf("%d Q%d", from.Year(), (int(from.Month())-1)/3+1)
			return []sheets.Cell{sheets.Text(label), sheets.Date(from), sheets.Date(to), sheets.Money(salesNet), sheets.Money(outVAT),
				sheets.Money(buyNet), sheets.Money(inVAT), sheets.Money(outVAT - inVAT)}, nil
		})
	return sheets.Tab{Title: "VAT by quarter",
		Headers: []string{"Quarter", "From", "To", "Sales net", "Output VAT", "Purchases net", "Input VAT", "VAT due (output − input)"},
		Rows:    rows}, err
}

// ---------------------------------------------------------------- Sales and Purchases

// invoiceLines is one row per line. Invoices without lines (bills typed in as a total) get one
// row from the invoice itself, with the VAT rate worked out from its totals.
func invoiceLines(ctx context.Context, tx *sql.Tx, direction string, sales bool) ([][]sheets.Cell, error) {
	return collect(ctx, tx, `
		SELECT o.number, o.issue_date, o.due_date, o.counterparty_name, coalesce(c.tax_id, ''), o.display_status, o.status,
		       l.position, coalesce(l.description, o.description, ''), l.quantity::float8, coalesce(l.unit, ''), l.unit_price_cents,
		       coalesce(l.vat_rate_percent::float8, CASE WHEN o.amount_cents > o.vat_cents
		                THEN round(o.vat_cents * 100.0 / (o.amount_cents - o.vat_cents), 2)::float8 ELSE 0 END),
		       coalesce(l.net_cents, o.amount_cents - o.vat_cents), coalesce(l.vat_cents, o.vat_cents), o.currency, o.is_financed
		FROM invoice_overview o
		JOIN counterparties c ON c.id = o.counterparty_id
		LEFT JOIN invoice_lines l ON l.invoice_id = o.id
		WHERE o.direction = $1
		ORDER BY o.issue_date, o.number, l.position`,
		func(r *sql.Rows) ([]sheets.Cell, error) {
			var number, party, taxID, display, status, desc, unit, currency string
			var issue, due time.Time
			var pos, unitPrice sql.NullInt64
			var qty sql.NullFloat64
			var rate float64
			var net, vat int64
			var financed bool
			if err := r.Scan(&number, &issue, &due, &party, &taxID, &display, &status, &pos, &desc, &qty, &unit, &unitPrice,
				&rate, &net, &vat, &currency, &financed); err != nil {
				return nil, err
			}
			amounts := []sheets.Cell{sheets.Money(net), sheets.Money(vat), sheets.Money(net + vat)}
			if status == "draft" || status == "cancelled" {
				amounts = []sheets.Cell{sheets.Blank(), sheets.Blank(), sheets.Blank()}
			}
			row := []sheets.Cell{sheets.Text(number), sheets.Date(issue), sheets.Date(due), sheets.Text(party), sheets.Text(taxID),
				sheets.Text(words(display)), optInt(pos), sheets.Text(desc), optNumber(qty), sheets.Text(unit), optMoney(unitPrice),
				sheets.Number(rate)}
			row = append(row, amounts...)
			row = append(row, sheets.Text(currency))
			if sales {
				row = append(row, yesNo(financed))
			}
			return row, nil
		}, direction)
}

func tabSales(ctx context.Context, tx *sql.Tx, _ *time.Location) (sheets.Tab, error) {
	rows, err := invoiceLines(ctx, tx, "receivable", true)
	return sheets.Tab{Title: "Sales",
		Headers: []string{"Invoice", "Issue date", "Due date", "Client", "Client tax ID", "Status", "Line", "Description",
			"Quantity", "Unit", "Unit price", "VAT %", "Net", "VAT", "Gross", "Currency", "Financed"},
		Rows: rows}, err
}

func tabPurchases(ctx context.Context, tx *sql.Tx, _ *time.Location) (sheets.Tab, error) {
	rows, err := invoiceLines(ctx, tx, "payable", false)
	return sheets.Tab{Title: "Purchases",
		Headers: []string{"Supplier invoice", "Issue date", "Due date", "Supplier", "Supplier tax ID", "Status", "Line", "Description",
			"Quantity", "Unit", "Unit price", "VAT %", "Net", "VAT", "Gross", "Currency"},
		Rows: rows}, err
}

// ---------------------------------------------------------------- Payments

func tabPayments(ctx context.Context, tx *sql.Tx, _ *time.Location) (sheets.Tab, error) {
	rows, err := collect(ctx, tx, `
		SELECT p.received_on, i.number, i.direction, c.name, p.amount_cents, p.method, p.basis, coalesce(p.external_id, ''),
		       coalesce(bt.boc_transaction_id, ''), i.currency
		FROM payments p
		JOIN invoices i ON i.id = p.invoice_id
		JOIN counterparties c ON c.id = i.counterparty_id
		LEFT JOIN bank_transactions bt ON bt.id = p.bank_transaction_id
		ORDER BY p.received_on, p.created_at`,
		func(r *sql.Rows) ([]sheets.Cell, error) {
			var on time.Time
			var number, direction, party, method, basis, ref, btx, currency string
			var amount int64
			if err := r.Scan(&on, &number, &direction, &party, &amount, &method, &basis, &ref, &btx, &currency); err != nil {
				return nil, err
			}
			kind := "Sale (money in)"
			if direction == "payable" {
				kind = "Purchase (money out)"
			}
			return []sheets.Cell{sheets.Date(on), sheets.Text(number), sheets.Text(kind), sheets.Text(party), sheets.Money(amount),
				sheets.Text(words(method)), sheets.Text(paymentBasis(basis)), sheets.Text(ref), sheets.Text(btx), sheets.Text(currency)}, nil
		})
	return sheets.Tab{Title: "Payments",
		Headers: []string{"Date", "Invoice", "Type", "Client or supplier", "Amount", "Method", "Confirmed by", "Reference", "Bank transaction", "Currency"},
		Rows:    rows}, err
}

// paymentBasis says, for the accountant, why a payment counts (payments.basis, migration 6).
func paymentBasis(basis string) string {
	switch basis {
	case "jinius_onebank":
		return "Jinius OneBank payment"
	case "declared_and_accepted":
		return "Client's \"I paid\", accepted"
	case "jinius_sync":
		return "Marked paid in Jinius"
	case "demo_seed":
		return "Sample data"
	}
	return words(basis)
}

// ---------------------------------------------------------------- Clients and suppliers

func tabCounterparties(ctx context.Context, tx *sql.Tx, _ *time.Location) (sheets.Tab, error) {
	rows, err := collect(ctx, tx, `
		SELECT c.name, coalesce(c.email, ''), coalesce(c.phone, ''), coalesce(c.tax_id, ''),
		       count(o.id) FILTER (WHERE o.direction = 'receivable') > 0,
		       count(o.id) FILTER (WHERE o.direction = 'payable') > 0,
		       count(o.id) FILTER (WHERE o.direction = 'receivable' AND o.status = 'sent' AND o.outstanding_cents > 0),
		       coalesce(sum(o.outstanding_cents) FILTER (WHERE o.direction = 'receivable' AND o.status = 'sent'), 0)::bigint,
		       coalesce(sum(o.outstanding_cents) FILTER (WHERE o.direction = 'receivable' AND o.status = 'sent' AND o.is_financed), 0)::bigint,
		       coalesce(sum(o.outstanding_cents) FILTER (WHERE o.direction = 'payable' AND o.status = 'sent'), 0)::bigint,
		       s.paid_invoices, s.avg_days_late
		FROM counterparties c
		LEFT JOIN invoice_overview o ON o.counterparty_id = c.id
		LEFT JOIN counterparty_payment_stats s ON s.counterparty_id = c.id
		GROUP BY c.id, s.paid_invoices, s.avg_days_late
		ORDER BY lower(c.name)`,
		func(r *sql.Rows) ([]sheets.Cell, error) {
			var name, email, phone, taxID string
			var client, supplier bool
			var open, owed, financed, owe int64
			var paid, late sql.NullInt64
			if err := r.Scan(&name, &email, &phone, &taxID, &client, &supplier, &open, &owed, &financed, &owe, &paid, &late); err != nil {
				return nil, err
			}
			kind := "No invoices yet"
			switch {
			case client && supplier:
				kind = "Client and supplier"
			case client:
				kind = "Client"
			case supplier:
				kind = "Supplier"
			}
			return []sheets.Cell{sheets.Text(name), sheets.Text(kind), sheets.Text(email), sheets.Text(phone), sheets.Text(taxID),
				sheets.Int(open), sheets.Money(owed), sheets.Money(financed), sheets.Money(owe), optInt(paid), optInt(late)}, nil
		})
	return sheets.Tab{Title: "Clients & suppliers",
		Headers: []string{"Name", "Type", "Email", "Phone", "Tax ID", "Open sales invoices", "Owed to you", "Of which financed",
			"You owe", "Paid invoices", "Avg days late"},
		Rows: rows}, err
}

// ---------------------------------------------------------------- Bank

func tabBankAccounts(ctx context.Context, tx *sql.Tx, loc *time.Location) (sheets.Tab, error) {
	rows, err := collect(ctx, tx, `
		SELECT coalesce(a.name, ''), coalesce(a.iban, ''), coalesce(a.account_type, ''), a.is_primary, a.overdraft_limit_cents,
		       b.available_cents, b.current_cents, b.business_date, b.as_of, coalesce(b.source, ''), a.currency
		FROM bank_accounts a
		LEFT JOIN LATERAL (SELECT * FROM balance_snapshots s WHERE s.bank_account_id = a.id
		                   ORDER BY s.business_date DESC, s.as_of DESC LIMIT 1) b ON true
		ORDER BY a.is_primary DESC, a.name`,
		func(r *sql.Rows) ([]sheets.Cell, error) {
			var name, iban, typ, source, currency string
			var primary bool
			var overdraft, avail, current sql.NullInt64
			var day, at sql.NullTime
			if err := r.Scan(&name, &iban, &typ, &primary, &overdraft, &avail, &current, &day, &at, &source, &currency); err != nil {
				return nil, err
			}
			return []sheets.Cell{sheets.Text(name), sheets.Text(iban), sheets.Text(typ), yesNo(primary), optMoney(avail), optMoney(current),
				optMoney(overdraft), optDate(day), optDateTime(at, loc), sheets.Text(source), sheets.Text(currency)}, nil
		})
	return sheets.Tab{Title: "Bank accounts",
		Headers: []string{"Account", "IBAN", "Type", "Primary", "Available", "Current", "Overdraft limit", "Balance date", "Fetched at",
			"Source", "Currency"},
		Rows: rows}, err
}

func tabBankTransactions(ctx context.Context, tx *sql.Tx, _ *time.Location) (sheets.Tab, error) {
	rows, err := collect(ctx, tx, `
		SELECT t.booked_date, t.value_date, coalesce(a.name, a.iban, ''), t.amount_cents, coalesce(t.dc_ind, ''),
		       coalesce(t.description, ''), coalesce(t.counterparty_name, ''), coalesce(t.category, ''), coalesce(t.transaction_type, ''),
		       t.boc_transaction_id, coalesce(i.number, ''), t.currency
		FROM bank_transactions t
		JOIN bank_accounts a ON a.id = t.bank_account_id
		LEFT JOIN payments p ON p.bank_transaction_id = t.id
		LEFT JOIN invoices i ON i.id = p.invoice_id
		ORDER BY t.booked_date, t.imported_at, t.boc_transaction_id`,
		func(r *sql.Rows) ([]sheets.Cell, error) {
			var booked time.Time
			var value sql.NullTime
			var account, dc, desc, party, category, typ, ref, invoice, currency string
			var amount int64
			if err := r.Scan(&booked, &value, &account, &amount, &dc, &desc, &party, &category, &typ, &ref, &invoice, &currency); err != nil {
				return nil, err
			}
			if dc == "" {
				dc = "not given by the bank"
			}
			return []sheets.Cell{sheets.Date(booked), optDate(value), sheets.Text(account), sheets.Money(amount), sheets.Text(dc),
				sheets.Text(desc), sheets.Text(party), sheets.Text(words(category)), sheets.Text(typ), sheets.Text(ref), sheets.Text(invoice),
				sheets.Text(currency)}, nil
		})
	return sheets.Tab{Title: "Bank transactions",
		Headers: []string{"Booked", "Value date", "Account", "Amount", "Debit or credit", "Description", "Counterparty", "Category",
			"Type", "Bank reference", "Matched invoice", "Currency"},
		Rows: rows}, err
}

// ---------------------------------------------------------------- Forecast

const forecastHorizon = 30

func tabForecast(ctx context.Context, tx *sql.Tx, _ *time.Location) (sheets.Tab, error) {
	t := sheets.Tab{Title: "Forecast", Headers: []string{"Date", "Day", "Money in", "Money out", "Balance (end of day)", "What happens"}}
	var hasBalance bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM current_balance)`).Scan(&hasBalance); err != nil {
		return t, err
	}
	if !hasBalance {
		t.Rows = [][]sheets.Cell{{sheets.Blank(), sheets.Blank(), sheets.Blank(), sheets.Blank(), sheets.Blank(),
			sheets.Text("No bank balance yet: connect the bank, then export again.")}}
		return t, nil
	}
	type day struct {
		in, out int64
		what    []string
	}
	events := map[int64]*day{}
	er, err := tx.QueryContext(ctx, `SELECT day, amount_cents, label FROM forecast_events($1) ORDER BY day, amount_cents DESC, label`, forecastHorizon)
	if err != nil {
		return t, err
	}
	for er.Next() {
		var d, amount int64
		var label string
		if err := er.Scan(&d, &amount, &label); err != nil {
			er.Close()
			return t, err
		}
		e := events[d]
		if e == nil {
			e = &day{}
			events[d] = e
		}
		if amount >= 0 {
			e.in += amount
		} else {
			e.out += -amount
		}
		e.what = append(e.what, fmt.Sprintf("%s %s", label, signedEuros(amount)))
	}
	er.Close()
	if err := er.Err(); err != nil {
		return t, err
	}
	t.Rows, err = collect(ctx, tx, `SELECT day, on_date, balance_cents FROM forecast_points($1) ORDER BY day`,
		func(r *sql.Rows) ([]sheets.Cell, error) {
			var d, balance int64
			var on time.Time
			if err := r.Scan(&d, &on, &balance); err != nil {
				return nil, err
			}
			in, out, what := sheets.Blank(), sheets.Blank(), ""
			if e := events[d]; e != nil {
				if e.in > 0 {
					in = sheets.Money(e.in)
				}
				if e.out > 0 {
					out = sheets.Money(e.out)
				}
				what = strings.Join(e.what, "; ")
			}
			if d == 0 {
				what = strings.TrimPrefix(what+"; Starting balance (today)", "; ")
			}
			return []sheets.Cell{sheets.Date(on), sheets.Int(d), in, out, sheets.Money(balance), sheets.Text(what)}, nil
		}, forecastHorizon)
	return t, err
}

func signedEuros(cents int64) string {
	sign := "+"
	if cents < 0 {
		sign = "−"
	}
	c := int64(math.Abs(float64(cents)))
	return fmt.Sprintf("%s€%d.%02d", sign, c/100, c%100)
}

// ---------------------------------------------------------------- Cash flows and financing

func tabCashflows(ctx context.Context, tx *sql.Tx, _ *time.Location) (sheets.Tab, error) {
	rows, err := collect(ctx, tx, `
		SELECT label, direction, coalesce(category, ''), amount_cents, next_date, recurrence, end_date, active, source
		FROM cashflows ORDER BY next_date, label`,
		func(r *sql.Rows) ([]sheets.Cell, error) {
			var label, direction, category, recurrence, source string
			var amount int64
			var next time.Time
			var end sql.NullTime
			var active bool
			if err := r.Scan(&label, &direction, &category, &amount, &next, &recurrence, &end, &active, &source); err != nil {
				return nil, err
			}
			dir := "In"
			if direction == "out" {
				dir = "Out"
			}
			return []sheets.Cell{sheets.Text(label), sheets.Text(dir), sheets.Text(words(category)), sheets.Money(amount), sheets.Date(next),
				sheets.Text(recurrence), optDate(end), yesNo(active), sheets.Text(source)}, nil
		})
	return sheets.Tab{Title: "Cash flows",
		Headers: []string{"Label", "In or out", "Category", "Amount", "Next date", "Repeats", "Until", "Active", "Source"},
		Rows:    rows}, err
}

func tabFinancing(ctx context.Context, tx *sql.Tx, loc *time.Location) (sheets.Tab, error) {
	rows, err := collect(ctx, tx, `
		SELECT f.offered_at, f.product, f.amount_cents, f.fee_cents, f.status, f.decided_at, f.disbursed_at, f.repayment_date, f.provider,
		       coalesce((SELECT string_agg(i.number, ', ' ORDER BY i.number) FROM financing_offer_invoices fi
		                 JOIN invoices i ON i.id = fi.invoice_id WHERE fi.financing_offer_id = f.id), '')
		FROM financing_offers f ORDER BY f.offered_at`,
		func(r *sql.Rows) ([]sheets.Cell, error) {
			var offered time.Time
			var product, status, provider, backing string
			var amount, fee int64
			var decided, disbursed, repay sql.NullTime
			if err := r.Scan(&offered, &product, &amount, &fee, &status, &decided, &disbursed, &repay, &provider, &backing); err != nil {
				return nil, err
			}
			return []sheets.Cell{sheets.DateTime(offered, loc), sheets.Text(words(product)), sheets.Money(amount), sheets.Money(fee),
				sheets.Text(status), optDateTime(decided, loc), optDateTime(disbursed, loc), optDate(repay), sheets.Text(backing),
				sheets.Text(provider)}, nil
		})
	return sheets.Tab{Title: "Financing",
		Headers: []string{"Offered", "Product", "Amount", "Fee", "Status", "Decided", "Paid out", "Repay by", "Backed by invoices", "Provider"},
		Rows:    rows}, err
}
