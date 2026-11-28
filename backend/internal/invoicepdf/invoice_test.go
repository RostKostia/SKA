package invoicepdf

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func sample() Invoice {
	return Invoice{
		Number: "KRD-2026-0007", IssueDate: "28 Nov 2026", DueDate: "12 Dec 2026", Currency: "EUR",
		Seller: Party{Name: "Kerdos Demo Ltd", Address: []string{"1 Makariou Ave", "1065 Nicosia", "Cyprus"}, VAT: "10101011C", TIC: "10101011C", RegNo: "CY10101011", Email: "owner@kerdos.cy"},
		Buyer:  Party{Name: "Κώστας Plumbing (Kostas)", Address: []string{"4275 Lemesos St", "3036 Limassol"}, VAT: "10101010C", TIC: "10101010C"},
		Lines: []Line{
			{Description: "Plumbing work, bathroom refit", Detail: "3 hours × €40.00", Quantity: "3", UnitPriceCents: 4000, VATLabel: "19%", NetCents: 12000, VATCents: 2280},
			{Description: "Pipe fittings", Detail: "1.5 items", Quantity: "1.5", UnitPriceCents: 333, VATLabel: "5%", NetCents: 500, VATCents: 25},
			{Description: "Safety training (exempt)", Quantity: "1", UnitPriceCents: 5000, VATLabel: "Exempt", NetCents: 5000},
		},
		VATRows:  []VATRow{{"19%", 12000, 2280}, {"5%", 500, 25}, {"Exempt", 5000, 0}},
		NetCents: 17500, VATCents: 2305, TotalCents: 19805,
		Notes: []string{"Exempt: Exempt from VAT"},
		IBAN:  "CY17 0020 0128 0000 0012 0052 7600", PayURL: "http://localhost:3000/pay/abc", Reference: "jin-123",
		Terms: []string{"Payment is due within 14 days of the invoice date.", "Please quote the invoice number with your payment."},
	}
}

func TestRender(t *testing.T) {
	b := Render(sample())
	if !bytes.HasPrefix(b, []byte("%PDF-1.4")) || !bytes.HasSuffix(b, []byte("%%EOF\n")) {
		t.Fatal("not a PDF")
	}
	for _, want := range []string{"KRD-2026-0007", "Kostas Plumbing", "\x80198.05", "VAT 19% on \x80120.00"} {
		if !bytes.Contains(b, []byte(want)) {
			t.Errorf("missing %q", want)
		}
	}
	if dir := os.Getenv("PDF_OUT"); dir != "" {
		_ = os.WriteFile(dir+"/sample.pdf", b, 0o644)
		long := sample()
		for i := 0; i < 40; i++ {
			long.Lines = append(long.Lines, long.Lines[0])
		}
		_ = os.WriteFile(dir+"/long.pdf", Render(long), 0o644)
	}
}

func TestMoneyAndWrap(t *testing.T) {
	if Money(123456789, "EUR") != "€1,234,567.89" || Money(-5, "") != "-€0.05" {
		t.Fatal(Money(123456789, "EUR"))
	}
	for _, l := range wrap(strings.Repeat("word ", 50), 9, false, 100) {
		if width(l, 9, false) > 100 {
			t.Fatal("too wide", l)
		}
	}
}
