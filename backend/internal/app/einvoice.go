package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/RostKostia/SKA/backend/internal/invoicepdf"
	"github.com/RostKostia/SKA/backend/internal/jinius"
)

// E-invoicing: every receivable is issued on Jinius (Kerdos → Jinius) with its serial number,
// its lines and their VAT categories, and the same data is printed on the PDF that rides on the
// invoice email and on every reminder. See docs/jinius.md.

// einvoice is one invoice as both the Jinius document and the printed form.
type einvoice struct {
	Jinius jinius.Invoice
	Form   invoicepdf.Invoice
}

type companyRow struct {
	name, legalName, taxID, vat, reg, email, address, city, postcode, country, iban, currency string
	terms                                                                                     int64
	vatRegistered                                                                             bool
	vatRate                                                                                   string
}

func (a *App) loadCompany(ctx context.Context, q querier) (companyRow, error) {
	var c companyRow
	err := q.QueryRowContext(ctx, `SELECT name, coalesce(legal_name, ''), coalesce(tax_id, ''), coalesce(vat_number, ''),
		coalesce(company_reg_number, ''), coalesce(email, ''), coalesce(address, ''), coalesce(city, ''), coalesce(postcode, ''),
		coalesce(country_code, ''), coalesce(iban, ''), currency::text, payment_terms_days, vat_registered, vat_rate_percent::text FROM company`).
		Scan(&c.name, &c.legalName, &c.taxID, &c.vat, &c.reg, &c.email, &c.address, &c.city, &c.postcode, &c.country, &c.iban,
			&c.currency, &c.terms, &c.vatRegistered, &c.vatRate)
	return c, err
}

// defaultTaxCode is the VAT category a line gets when none is given: the company's rate, or none
// (0%) when it isn't VAT registered.
func (c companyRow) defaultTaxCode() string {
	if !c.vatRegistered {
		return "None"
	}
	if code, ok := jinius.TaxCodeForRate(c.vatRate); ok {
		return code
	}
	return "NineteenPercent"
}

// CounterpartyTax is a client as a Jinius legal entity: what Jinius needs to deliver an e-invoice.
type CounterpartyTax struct {
	CounterpartyID string `json:"counterparty_id"`
	Name           string `json:"name"`
	VATNumber      string `json:"vat_number"`
	TaxID          string `json:"tax_id"`
	RegNumber      string `json:"reg_number"`
	Address        string `json:"address"`
	City           string `json:"city"`
	Postcode       string `json:"postcode"`
	CountryCode    string `json:"country_code"`
	// OnJinius: whether e-invoices can go to them (true), can't (false) or wasn't checked (null).
	OnJinius *bool  `json:"on_jinius"`
	Note     string `json:"note,omitempty"`
}

func (a *App) counterpartyTax(ctx context.Context, q querier, id string) (CounterpartyTax, string, error) {
	var t CounterpartyTax
	var email string
	err := q.QueryRowContext(ctx, `SELECT id::text, name, coalesce(email, ''), coalesce(vat_number, ''), coalesce(tax_id, ''),
		coalesce(company_reg_number, ''), coalesce(address, ''), coalesce(city, ''), coalesce(postcode, ''), coalesce(country_code, '')
		FROM counterparties WHERE id = $1`, id).
		Scan(&t.CounterpartyID, &t.Name, &email, &t.VATNumber, &t.TaxID, &t.RegNumber, &t.Address, &t.City, &t.Postcode, &t.CountryCode)
	if errors.Is(err, sql.ErrNoRows) {
		return t, "", notFound("counterparty")
	}
	return t, email, err
}

func (t CounterpartyTax) party() jinius.Party {
	return jinius.Party{Name: t.Name, VATNumber: t.VATNumber, TaxID: t.TaxID, RegNumber: t.RegNumber, Address: t.Address,
		City: t.City, Postcode: t.Postcode, CountryCode: t.CountryCode}
}

// GetCounterpartyTax returns a client's tax details.
func (a *App) GetCounterpartyTax(ctx context.Context, id string) (CounterpartyTax, error) {
	if !ValidID(id) {
		return CounterpartyTax{}, notFound("counterparty")
	}
	t, _, err := a.counterpartyTax(ctx, a.DB, id)
	return t, err
}

// SaveCounterpartyTax stores a client's VAT number, TIC, registration number and address. With the
// real Jinius it then looks the client up there: found, the address Jinius has fills the gaps.
func (a *App) SaveCounterpartyTax(ctx context.Context, u User, id string, in CounterpartyTax) (CounterpartyTax, error) {
	if !ValidID(id) {
		return CounterpartyTax{}, notFound("counterparty")
	}
	clean := func(s string) string { return strings.TrimSpace(s) }
	in.VATNumber, in.TaxID, in.RegNumber = strings.ToUpper(clean(in.VATNumber)), strings.ToUpper(clean(in.TaxID)), strings.ToUpper(clean(in.RegNumber))
	in.Address, in.City, in.Postcode, in.CountryCode = clean(in.Address), clean(in.City), clean(in.Postcode), strings.ToUpper(clean(in.CountryCode))
	if in.CountryCode != "" && len(in.CountryCode) != 2 {
		return CounterpartyTax{}, badRequest("bad_country", "the country is a two-letter code, e.g. CY")
	}
	res, err := a.DB.ExecContext(ctx, `UPDATE counterparties SET vat_number = $2, tax_id = $3, company_reg_number = $4, address = $5,
		city = $6, postcode = $7, country_code = coalesce($8, 'CY'), updated_at = now() WHERE id = $1`,
		id, nullable(in.VATNumber), nullable(in.TaxID), nullable(in.RegNumber), nullable(in.Address), nullable(in.City),
		nullable(in.Postcode), nullable(in.CountryCode))
	if err != nil {
		return CounterpartyTax{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return CounterpartyTax{}, notFound("counterparty")
	}
	a.audit(ctx, a.DB, u.ID, "counterparty.tax_updated", "counterparty", id, nil)
	return a.checkOnJinius(ctx, id)
}

// checkOnJinius looks the client up on Jinius (real Jinius only) and saves the address it has.
func (a *App) checkOnJinius(ctx context.Context, id string) (CounterpartyTax, error) {
	t, _, err := a.counterpartyTax(ctx, a.DB, id)
	if err != nil {
		return t, err
	}
	ids := t.party()
	n := 0
	for _, v := range []string{ids.VATNumber, ids.TaxID, ids.RegNumber} {
		if v != "" {
			n++
		}
	}
	if n < 2 {
		f := false
		t.OnJinius, t.Note = &f, "Add at least two of VAT number, TIC and registration number to send e-invoices through Jinius. Until then invoices go by email only."
		return t, nil
	}
	dir, ok := a.Deliverer.(jinius.Directory)
	if !ok || a.Deliverer.Name() != "jinius" {
		return t, nil
	}
	found, err := dir.LookupParty(ctx, ids)
	if errors.Is(err, jinius.ErrRecipientNotOnJinius) {
		f := false
		t.OnJinius, t.Note = &f, "Jinius has no company with these numbers. Check them, or invoices go by email only."
		return t, nil
	}
	if err != nil {
		t.Note = "Could not check on Jinius: " + err.Error()
		return t, nil
	}
	if _, err := a.DB.ExecContext(ctx, `UPDATE counterparties SET address = coalesce(address, nullif($2, '')), city = coalesce(city, nullif($3, '')),
		postcode = coalesce(postcode, nullif($4, '')), country_code = coalesce(nullif($5, ''), country_code) WHERE id = $1`,
		id, found.Address, found.City, found.Postcode, found.CountryCode); err != nil {
		return t, err
	}
	t, _, err = a.counterpartyTax(ctx, a.DB, id)
	tr := true
	t.OnJinius, t.Note = &tr, "On Jinius as "+found.Name+"."
	return t, err
}

// SyncJiniusCompany copies our own legal entity from Jinius into the company settings, so the form
// prints what Jinius has on record. Only with the real Jinius.
func (a *App) SyncJiniusCompany(ctx context.Context) error {
	dir, ok := a.Deliverer.(jinius.Directory)
	if !ok || a.Deliverer.Name() != "jinius" {
		return nil
	}
	acct := a.jiniusAccount(ctx)
	p, err := dir.Self(ctx)
	if err != nil {
		// Unknown company, but another account than last time: the old account's details must go.
		if _, cerr := a.DB.ExecContext(ctx, `UPDATE company SET legal_name = NULL, vat_number = NULL, tax_id = NULL,
			company_reg_number = NULL, city = NULL, postcode = NULL, address = NULL, jinius_account = $1,
			name = 'Jinius account ' || left($1, 8)
			WHERE jinius_account IS NOT NULL AND jinius_account IS DISTINCT FROM $1 AND $1 <> ''`, acct); cerr != nil {
			return cerr
		}
		return err
	}
	// Another Jinius account than last time: its details replace the old account's.
	if _, err := a.DB.ExecContext(ctx, `UPDATE company SET legal_name = NULL, vat_number = NULL, tax_id = NULL,
		company_reg_number = NULL, city = NULL, postcode = NULL, address = CASE WHEN jinius_account IS NULL THEN address END,
		name = CASE WHEN nullif($2, '') IS NOT NULL THEN $2 ELSE name END, jinius_account = $1
		WHERE jinius_account IS DISTINCT FROM $1 AND $1 <> ''`, acct, p.Name); err != nil {
		return err
	}
	_, err = a.DB.ExecContext(ctx, `UPDATE company SET legal_name = coalesce(nullif($1, ''), legal_name),
		vat_number = coalesce(nullif($2, ''), vat_number), tax_id = coalesce(nullif($3, ''), tax_id),
		company_reg_number = coalesce(nullif($4, ''), company_reg_number), address = coalesce(nullif($5, ''), address),
		city = coalesce(nullif($6, ''), city), postcode = coalesce(nullif($7, ''), postcode),
		country_code = coalesce(nullif($8, ''), country_code), jinius_synced_at = now(),
		vat_registered = vat_registered OR nullif($2, '') IS NOT NULL`, // a VAT number on Jinius means VAT registered
		p.Name, p.VATNumber, p.TaxID, p.RegNumber, p.Address, p.City, p.Postcode, p.CountryCode)
	return err
}

func addressLines(street, postcode, city, country string) []string {
	var out []string
	if street != "" {
		out = append(out, street)
	}
	if pc := strings.TrimSpace(postcode + " " + city); pc != "" {
		out = append(out, pc)
	}
	if country != "" && len(out) > 0 { // a country alone isn't an address
		switch strings.ToUpper(country) {
		case "CY":
			out = append(out, "Cyprus")
		case "GR":
			out = append(out, "Greece")
		default:
			out = append(out, strings.ToUpper(country))
		}
	}
	return out
}

func fmtDay(t time.Time) string { return t.Format("2 Jan 2006") }

// loadEinvoice reads an invoice with its lines, both parties and payments, and returns it as the
// Jinius document and as the printed form. withPDF also renders the PDF into the document.
func (a *App) loadEinvoice(ctx context.Context, q querier, id string, withPDF bool) (einvoice, error) {
	inv, err := a.getInvoice(ctx, q, id)
	if err != nil {
		return einvoice{}, err
	}
	payable := inv.Direction == "payable" // a supplier's invoice: they are the seller, we the buyer
	co, err := a.loadCompany(ctx, q)
	if err != nil {
		return einvoice{}, err
	}
	cp, email, err := a.counterpartyTax(ctx, q, inv.CounterpartyID)
	if err != nil {
		return einvoice{}, err
	}
	var exemption, jiniusStatus, external, provider string
	if err := q.QueryRowContext(ctx, `SELECT coalesce(exemption_reason, ''), coalesce(jinius_status, ''), coalesce(external_id, ''),
		coalesce(provider, '') FROM invoices WHERE id = $1`, id).Scan(&exemption, &jiniusStatus, &external, &provider); err != nil {
		return einvoice{}, err
	}
	rows, err := q.QueryContext(ctx, `SELECT position, description, quantity::text, unit, unit_price_cents,
		coalesce(tax_code, ''), vat_rate_percent::text, net_cents, vat_cents FROM invoice_lines WHERE invoice_id = $1 ORDER BY position`, id)
	if err != nil {
		return einvoice{}, err
	}
	var lines []jinius.Line
	var formLines []invoicepdf.Line
	type vatSum struct{ base, vat int64 }
	sums := map[string]*vatSum{}
	var order []string
	for rows.Next() {
		var pos int64
		var desc, qty, unit, code, rate string
		var price, net, vat int64
		if err := rows.Scan(&pos, &desc, &qty, &unit, &price, &code, &rate, &net, &vat); err != nil {
			rows.Close()
			return einvoice{}, err
		}
		if code == "" {
			code, _ = jinius.TaxCodeForRate(rate)
		}
		milli := parseMilli(qty)
		lines = append(lines, jinius.Line{Code: fmt.Sprintf("L%03d", pos), Description: desc, QuantityMilli: milli,
			Unit: jinius.UnitCode(unit), UnitPriceCents: price, TaxCode: code, NetCents: net, VATCents: vat})
		qtyText := trimQty(qty)
		detail := ""
		if unit == "hour" || unit == "day" {
			detail = qtyText + " " + unitWord(unit, qtyText) + " × " + invoicepdf.Money(price, inv.Currency)
		}
		formLines = append(formLines, invoicepdf.Line{Description: desc, Detail: detail, Quantity: qtyText, UnitPriceCents: price,
			VATLabel: jinius.TaxLabel(code), NetCents: net, VATCents: vat})
		label := jinius.TaxLabel(code)
		if sums[label] == nil {
			sums[label] = &vatSum{}
			order = append(order, label)
		}
		sums[label].base += net
		sums[label].vat += vat
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return einvoice{}, err
	}
	if len(lines) == 0 {
		// Imported invoices have no lines: one line for the whole amount, VAT as recorded.
		net := inv.AmountCents - inv.VATCents
		code := "None"
		if inv.VATCents > 0 {
			code = co.defaultTaxCode()
		}
		lines = []jinius.Line{{Code: "L001", Description: inv.Description, QuantityMilli: 1000, Unit: "Activity", UnitPriceCents: net,
			TaxCode: code, NetCents: net, VATCents: inv.VATCents}}
		formLines = []invoicepdf.Line{{Description: inv.Description, Quantity: "1", UnitPriceCents: net, VATLabel: jinius.TaxLabel(code),
			NetCents: net, VATCents: inv.VATCents}}
		order = []string{jinius.TaxLabel(code)}
		sums[order[0]] = &vatSum{net, inv.VATCents}
	}

	var notes []string
	seenReason := map[string]bool{}
	for _, l := range lines {
		if jinius.NeedsExemptionReason(l.TaxCode) && !seenReason[l.TaxCode] {
			seenReason[l.TaxCode] = true
			reason := exemption
			if reason == "" {
				reason = jinius.DefaultExemptionReason(l.TaxCode)
			}
			notes = append(notes, jinius.TaxLabel(l.TaxCode)+": "+reason)
		}
	}
	var vatRows []invoicepdf.VATRow
	for _, label := range order {
		vatRows = append(vatRows, invoicepdf.VATRow{Label: label, BaseCents: sums[label].base, VATCents: sums[label].vat})
	}

	sellerName := co.legalName
	if sellerName == "" {
		sellerName = co.name
	}
	seller := jinius.Party{Name: sellerName, VATNumber: co.vat, TaxID: co.taxID, RegNumber: co.reg, Address: co.address, City: co.city,
		Postcode: co.postcode, CountryCode: co.country, Email: co.email, IBAN: co.iban}
	buyer := cp.party()
	buyer.Email = email

	payURL := ""
	if inv.PaymentLinkURL != nil {
		payURL = *inv.PaymentLinkURL
	} else if inv.PayToken != "" && a.PublicURL != "" {
		payURL = a.PublicURL + "/pay/" + inv.PayToken
	}
	if strings.HasPrefix(payURL, "/") {
		payURL = a.PublicURL + payURL
	}
	// The form and PDF go to clients like the emails: show the presentable address (KERDOS_PAY_LINK_URL).
	if base := strings.TrimRight(a.PayLinkURL, "/"); base != "" && inv.PayToken != "" && strings.HasSuffix(payURL, "/pay/"+inv.PayToken) {
		payURL = base + "/" + inv.PayToken
	}
	reference := ""
	if provider == "jinius" && external != "" {
		reference = external
	}
	status := ""
	switch {
	case inv.Status == "cancelled":
		status = "Cancelled"
	case inv.Status == "paid":
		status = "Paid"
	case inv.Status == "draft":
		status = "Draft"
	}
	terms := []string{
		fmt.Sprintf("Payment is due within %d days of the invoice date, by %s.", int(inv.DueDate.Sub(inv.IssueDate.Time).Hours()/24), fmtDay(inv.DueDate.Time)),
		"Please quote the invoice number " + inv.Number + " with your payment.",
		"Amounts are in " + inv.Currency + ". VAT is calculated per line and rounded to the cent.",
	}
	if jiniusStatus != "" && jiniusStatus != "email_only" {
		terms = append(terms, "This invoice was also issued as an e-invoice on Jinius.")
	}
	sellerForm := invoicepdf.Party{Name: seller.Name, Address: addressLines(co.address, co.postcode, co.city, co.country),
		VAT: co.vat, TIC: co.taxID, RegNo: co.reg, Email: co.email}
	buyerForm := invoicepdf.Party{Name: cp.Name, Address: addressLines(cp.Address, cp.Postcode, cp.City, cp.CountryCode),
		VAT: cp.VATNumber, TIC: cp.TaxID, RegNo: cp.RegNumber, Email: email}
	if payable {
		sellerForm, buyerForm = buyerForm, sellerForm
		payURL, terms = "", []string{"Received from " + cp.Name + ". Due by " + fmtDay(inv.DueDate.Time) + "."}
		if reference != "" {
			terms = append(terms, "This invoice was received on Jinius.")
		}
	}
	form := invoicepdf.Invoice{
		Number: inv.Number, IssueDate: fmtDay(inv.IssueDate.Time), DueDate: fmtDay(inv.DueDate.Time), Status: status,
		Currency: inv.Currency,
		Seller:   sellerForm, Buyer: buyerForm,
		Lines: formLines, VATRows: vatRows, NetCents: inv.AmountCents - inv.VATCents, VATCents: inv.VATCents,
		TotalCents: inv.AmountCents, PaidCents: inv.PaidCents, Notes: notes, IBAN: co.iban, PayURL: payURL, Reference: reference,
		Terms: terms,
	}
	if payable {
		form.IBAN = ""
	}
	e := einvoice{Form: form, Jinius: jinius.Invoice{
		ID: inv.ID, Number: inv.Number, ClientName: inv.CounterpartyName, ClientEmail: email, AmountCents: inv.AmountCents,
		DueDate: inv.DueDate.Time, PayToken: inv.PayToken, IssueDate: inv.IssueDate.Time, Currency: inv.Currency,
		Description: inv.Description, Lines: lines, Issuer: seller, Recipient: buyer, ExemptionReason: exemption,
		PDFName: inv.Number + ".pdf",
	}}
	if withPDF {
		e.Jinius.PDF = invoicepdf.Render(form)
	}
	return e, nil
}

// InvoicePDF is the printable invoice, as attached to emails.
func (a *App) InvoicePDF(ctx context.Context, id string) ([]byte, string, error) {
	if !ValidID(id) {
		return nil, "", notFound("invoice")
	}
	e, err := a.loadEinvoice(ctx, a.DB, id, true)
	if err != nil {
		return nil, "", err
	}
	return e.Jinius.PDF, e.Jinius.PDFName, nil
}

// InvoiceForm is the same data as the PDF, as JSON for the invoice page.
func (a *App) InvoiceForm(ctx context.Context, id string) (invoicepdf.Invoice, error) {
	if !ValidID(id) {
		return invoicepdf.Invoice{}, notFound("invoice")
	}
	e, err := a.loadEinvoice(ctx, a.DB, id, false)
	return e.Form, err
}

func parseMilli(qty string) int64 {
	whole, frac, _ := strings.Cut(qty, ".")
	w, _ := strconv.ParseInt(whole, 10, 64)
	frac = (frac + "000")[:3]
	f, _ := strconv.ParseInt(frac, 10, 64)
	return w*1000 + f
}

func trimQty(qty string) string {
	if strings.Contains(qty, ".") {
		qty = strings.TrimRight(strings.TrimRight(qty, "0"), ".")
	}
	return qty
}

func unitWord(unit, qty string) string {
	if qty == "1" {
		return unit
	}
	return unit + "s"
}

// ---------------------------------------------------------------------------
// The sync job: push what isn't on Jinius yet, pull back what changed there.
// ---------------------------------------------------------------------------

// JiniusSyncResult is what one sync did, for the "Sync with Jinius" button.
type JiniusSyncResult struct {
	Provider string   `json:"provider"` // jinius or mock
	Sent     int      `json:"sent"`     // drafts issued and emailed now
	Updated  int      `json:"updated"`  // invoices whose Jinius status changed (paid, voided, rejected…)
	Errors   []string `json:"errors"`
	At       string   `json:"at"`
}

// SyncJinius pushes every draft receivable (one whose earlier send failed) and pulls the status of
// every invoice issued on Jinius. The worker runs it every KERDOS_JINIUS_SYNC_INTERVAL (15 minutes).
func (a *App) SyncJinius(ctx context.Context, u User) (JiniusSyncResult, error) {
	res := JiniusSyncResult{Provider: a.Deliverer.Name(), Errors: []string{}}
	if err := a.SyncJiniusCompany(ctx); err != nil {
		res.Errors = append(res.Errors, "company details: "+err.Error())
	}
	rows, err := a.DB.QueryContext(ctx, `SELECT i.id::text, i.number FROM invoices i
		WHERE i.direction = 'receivable' AND i.status = 'draft' AND EXISTS (SELECT 1 FROM invoice_lines l WHERE l.invoice_id = i.id)
		ORDER BY i.created_at LIMIT 50`)
	if err != nil {
		return res, err
	}
	type draft struct{ id, number string }
	var drafts []draft
	for rows.Next() {
		var d draft
		if err := rows.Scan(&d.id, &d.number); err != nil {
			rows.Close()
			return res, err
		}
		drafts = append(drafts, d)
	}
	rows.Close()
	for _, d := range drafts {
		if _, err := a.sendInvoice(ctx, u, d.id); err != nil {
			res.Errors = append(res.Errors, d.number+": "+errMessage(err))
			continue
		}
		res.Sent++
	}
	n, err := a.SyncJiniusInvoices(ctx)
	res.Updated = n
	if err != nil {
		res.Errors = append(res.Errors, "status: "+errMessage(err))
	}
	res.At = time.Now().UTC().Format(time.RFC3339)
	a.jiniusLastSync = time.Now()
	return res, nil
}

func errMessage(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Message
	}
	return err.Error()
}
