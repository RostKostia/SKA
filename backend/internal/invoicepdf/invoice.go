package invoicepdf

import (
	"fmt"
	"strconv"
	"strings"
)

// Party is one side of the invoice: the seller (us) or the buyer (the client).
type Party struct {
	Name    string
	Address []string // already split into lines: street, "1065 Nicosia", "Cyprus"
	VAT     string
	TIC     string
	RegNo   string
	Email   string
}

// Line is one product or service, with amounts already rounded the way the invoice is stored.
type Line struct {
	Description    string
	Detail         string // small grey text under the description, e.g. "3 hours × €40.00"
	Quantity       string
	UnitPriceCents int64
	VATLabel       string // "19%", "Exempt"…
	NetCents       int64
	VATCents       int64
}

// VATRow is one line of the VAT summary: the tax charged at one rate (or category) and its base.
type VATRow struct {
	Label     string
	BaseCents int64
	VATCents  int64
}

// Invoice is everything printed on the form.
type Invoice struct {
	Number     string // the serial number, e.g. KRD-2026-0001
	IssueDate  string
	DueDate    string
	Status     string // printed as a stamp when not empty: "PAID", "CANCELLED"
	Currency   string // "EUR"
	Seller     Party
	Buyer      Party
	Lines      []Line
	VATRows    []VATRow
	NetCents   int64
	VATCents   int64
	TotalCents int64
	PaidCents  int64
	Notes      []string // "Additional Notes": exemption reasons, references
	IBAN       string
	PayURL     string
	Reference  string // the e-invoice id on Jinius, when issued there
	Terms      []string
}

// Money prints cents like the app: €1,234.56 (or "-€5.00").
func Money(cents int64, currency string) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	sym := currency + " "
	switch currency {
	case "", "EUR":
		sym = "€"
	case "GBP":
		sym = "£"
	case "USD":
		sym = "$"
	}
	whole := strconv.FormatInt(cents/100, 10)
	var b strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return fmt.Sprintf("%s%s%s.%02d", sign, sym, b.String(), cents%100)
}

const (
	left   = 40.0
	right  = pageW - 40.0
	mid    = pageW / 2
	bottom = pageH - 60
)

// Render draws the invoice and returns the PDF file.
func Render(inv Invoice) []byte {
	d := &doc{}
	d.newPage()
	m := func(c int64) string { return Money(c, inv.Currency) }

	// Header: INVOICE on the left; number and dates on the right.
	d.text(left, 72, 28, true, black, "INVOICE")
	labelX, valueRight := mid+20, right
	rows := [][2]string{{"Invoice Number", inv.Number}, {"Invoice Date", inv.IssueDate}, {"Due Date", inv.DueDate}}
	for i, r := range rows {
		y := 52 + float64(i)*16
		d.text(labelX, y, 9.5, true, black, r[0])
		d.textRight(valueRight, y, 9.5, false, black, r[1])
	}
	if inv.Status != "" {
		d.text(left, 92, 10, true, gray, strings.ToUpper(inv.Status))
	}
	d.rect(left, 104, right-left, 2.5, light)

	// Seller and buyer.
	y := 130.0
	colW := mid - left - 20
	d.text(left, y, 13, true, black, "From")
	d.text(mid+20, y, 13, true, black, "Bill To")
	yl := party(d, left, y+22, colW, inv.Seller)
	yr := party(d, mid+20, y+22, colW, inv.Buyer)
	y = maxf(yl, yr) + 6
	d.line(left, y, right, y, 0.6, light, true)

	// Products.
	y += 26
	d.text(left, y, 13, true, black, "Products")
	y += 10
	cols := struct{ desc, qty, price, vat, amount float64 }{left + 8, 318, 400, 455, right - 8}
	header := func(y float64) float64 {
		d.rect(left, y, right-left, 26, headerBg)
		d.text(cols.desc, y+16.5, 9, true, white, "Description")
		d.textRight(cols.qty, y+16.5, 9, true, white, "Quantity")
		d.textRight(cols.price, y+16.5, 9, true, white, "Unit Price")
		d.textRight(cols.vat, y+16.5, 9, true, white, "VAT")
		d.textRight(cols.amount, y+16.5, 9, true, white, "Amount")
		return y + 26
	}
	y = header(y)
	descW := cols.qty - 60 - cols.desc
	for _, l := range inv.Lines {
		descLines := wrap(l.Description, 9.5, true, descW)
		h := 12 + float64(len(descLines))*12
		if l.Detail != "" {
			h += 11
		}
		if y+h > bottom-120 {
			footer(d, inv)
			d.newPage()
			y = header(50)
		}
		ty := y + 15
		for _, s := range descLines {
			d.text(cols.desc, ty, 9.5, true, black, s)
			ty += 12
		}
		if l.Detail != "" {
			d.text(cols.desc, ty, 8.5, false, gray, l.Detail)
		}
		d.textRight(cols.qty, y+15, 9.5, false, black, l.Quantity)
		d.textRight(cols.price, y+15, 9.5, false, black, m(l.UnitPriceCents))
		d.textRight(cols.vat, y+15, 9.5, false, black, l.VATLabel)
		d.textRight(cols.amount, y+15, 9.5, false, black, m(l.NetCents))
		y += h
		d.line(left, y, right, y, 0.5, light, false)
	}

	// Totals, on the right; VAT shown per rate.
	need := 30 + float64(len(inv.VATRows))*15 + 60
	if y+need > bottom {
		footer(d, inv)
		d.newPage()
		y = 50
	}
	y += 22
	tl, tr := 300.0, right-8
	d.text(tl, y, 9.5, false, black, "Subtotal (net)")
	d.textRight(tr, y, 9.5, false, black, m(inv.NetCents))
	for _, r := range inv.VATRows {
		y += 15
		label := r.Label
		if strings.HasSuffix(label, "%") {
			label = "VAT " + label
		}
		d.text(tl, y, 9.5, false, black, label+" on "+m(r.BaseCents))
		d.textRight(tr, y, 9.5, false, black, m(r.VATCents))
	}
	if len(inv.VATRows) == 0 {
		y += 15
		d.text(tl, y, 9.5, false, black, "VAT")
		d.textRight(tr, y, 9.5, false, black, m(inv.VATCents))
	}
	y += 12
	d.line(tl, y, right, y, 0.6, light, false)
	y += 24
	d.text(tl, y, 10, false, black, "Total")
	d.textRight(tr, y+2, 20, true, black, m(inv.TotalCents))
	if inv.PaidCents > 0 {
		y += 18
		d.text(tl, y, 9.5, false, black, "Paid")
		d.textRight(tr, y, 9.5, false, black, "-"+m(inv.PaidCents))
		y += 15
		d.text(tl, y, 9.5, true, black, "Amount due")
		d.textRight(tr, y, 9.5, true, black, m(inv.TotalCents-inv.PaidCents))
	}

	// Payment and notes.
	y += 36
	var notes []string
	if inv.IBAN != "" {
		notes = append(notes, "Pay by bank transfer to IBAN "+inv.IBAN+", quoting "+inv.Number+".")
	}
	if inv.PayURL != "" {
		notes = append(notes, "Pay online: "+inv.PayURL)
	}
	if inv.Reference != "" {
		notes = append(notes, "Jinius e-invoice: "+inv.Reference)
	}
	notes = append(notes, inv.Notes...)
	if len(notes) == 0 {
		notes = []string{"No additional notes"}
	}
	noteLines := []string{}
	for _, n := range notes {
		noteLines = append(noteLines, wrap(n, 9, false, right-200)...)
	}
	if y+float64(len(noteLines))*12 > bottom-40 {
		footer(d, inv)
		d.newPage()
		y = 60
	}
	d.text(left, y, 11, true, black, "Additional Notes")
	for i, s := range noteLines {
		d.text(200, y+float64(i)*12, 9, false, black, s)
	}
	footer(d, inv)
	return d.bytes()
}

// party prints a labelled block (Company, Address, VAT…) and returns the y below it.
func party(d *doc, x, y, w float64, p Party) float64 {
	field := func(label string, values ...string) {
		var vs []string
		for _, v := range values {
			if strings.TrimSpace(v) != "" {
				vs = append(vs, v)
			}
		}
		if len(vs) == 0 {
			return
		}
		d.text(x, y, 8.5, true, black, label)
		y += 12
		for _, v := range vs {
			for _, s := range wrap(v, 9, false, w) {
				d.text(x, y, 9, false, black, s)
				y += 11.5
			}
		}
		y += 7
	}
	field("Company", p.Name)
	field("Address", p.Address...)
	ids := []string{}
	if p.VAT != "" {
		ids = append(ids, "VAT No. "+p.VAT)
	}
	if p.TIC != "" {
		ids = append(ids, "TIC "+p.TIC)
	}
	if p.RegNo != "" {
		ids = append(ids, "Reg. No. "+p.RegNo)
	}
	field("Tax Details", ids...)
	field("Email", p.Email)
	return y
}

// footer prints the terms at the bottom of the current page.
func footer(d *doc, inv Invoice) {
	if len(inv.Terms) == 0 {
		return
	}
	var terms []string
	for i, t := range inv.Terms {
		terms = append(terms, wrap(fmt.Sprintf("%d. %s", i+1, t), 7, false, right-left)...)
	}
	y := pageH - 40 - float64(len(terms))*9.5 - 14
	d.rect(left, y-10, right-left, 1.5, light)
	d.text(left, y+4, 7, true, black, "TERMS AND CONDITIONS")
	for i, t := range terms {
		d.text(left, y+15+float64(i)*9.5, 7, false, black, t)
	}
}

func maxf(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
