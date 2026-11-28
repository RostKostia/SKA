package jinius

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// RemoteInvoice is an invoice as Jinius has it, for importing it into Kerdos.
type RemoteInvoice struct {
	ID          string
	Number      string
	Status      string
	Currency    string
	IssueDate   time.Time
	DueDate     time.Time
	Description string
	NetCents    int64
	VATCents    int64
	TotalCents  int64
	PaidCents   int64 // completed payments
	Discount    bool  // the document has discounts: its lines can't be rebuilt exactly
	Other       Party // the other side: the recipient of an issued invoice, the issuer of a received one
	Lines       []Line
}

// Importer lists the invoices on Jinius: "receivable" (issued by us) or "payable" (issued to us).
type Importer interface {
	ListInvoices(ctx context.Context, direction string) ([]RemoteInvoice, error)
}

var _ Importer = (*HTTP)(nil)

func parseDay(s string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
		}
	}
	return time.Time{}
}

func num(n interface{ Float64() (float64, error) }) int64 {
	f, _ := n.Float64()
	return cents(f)
}

// ListInvoices pages through GET /v3/invoices/{receivable|payable} (50 a page, at most 2,000).
func (c *HTTP) ListInvoices(ctx context.Context, direction string) ([]RemoteInvoice, error) {
	if direction != "receivable" && direction != "payable" {
		return nil, fmt.Errorf("direction must be receivable or payable")
	}
	var out []RemoteInvoice
	for page := 1; page <= 40; page++ {
		var list struct {
			Documents    []document `json:"documents"`
			PageResponse struct {
				CurrentPage int `json:"currentPage"`
				TotalPages  int `json:"totalPages"`
			} `json:"pageResponse"`
		}
		path := fmt.Sprintf("/v3/invoices/%s?page=%d&pageSize=50&orderBy=issueDate&sortOrder=Asc", direction, page)
		if err := c.do(ctx, http.MethodGet, path, nil, "", &list); err != nil {
			return out, err
		}
		for _, d := range list.Documents {
			out = append(out, remote(d, direction))
		}
		if len(list.Documents) < 50 || list.PageResponse.TotalPages <= page {
			break
		}
	}
	return out, nil
}

func remote(d document, direction string) RemoteInvoice {
	r := RemoteInvoice{ID: d.ID, Number: d.DocumentNumber, Status: string(d.Status), Currency: strings.ToUpper(d.Currency),
		IssueDate: parseDay(d.IssueDate), DueDate: parseDay(d.DueDate), Description: d.Description,
		NetCents: num(d.Net), VATCents: num(d.VatAmount), TotalCents: num(d.TotalAmount), PaidCents: paid(d),
		Discount: num(d.Discount) != 0}
	if r.Currency == "" {
		r.Currency = "EUR"
	}
	if direction == "receivable" {
		r.Other = Party{VATNumber: d.RecipientVatNumber, TaxID: d.RecipientTaxIdNumber, RegNumber: d.RecipientCompanyRegistrationNumber}
		if le := d.RecipientLegalEntityDetails; le != nil {
			r.Other.Name, r.Other.Address, r.Other.City, r.Other.Postcode, r.Other.Country, r.Other.CountryCode = le.RegisteredBusinessName,
				le.RegisteredAddress, le.RegisteredAddressCity, le.RegisteredAddressPostalCode, le.RegisteredCountry, le.RegisteredCountryCode
		}
	} else {
		r.Other = Party{VATNumber: d.IssuerVatNumber, TaxID: d.IssuerTaxIdNumber, RegNumber: d.IssuerCompanyRegistrationNumber}
		if le := d.IssuerLegalEntityDetails; le != nil {
			r.Other.Name, r.Other.Address, r.Other.City, r.Other.Postcode, r.Other.Country, r.Other.CountryCode = le.RegisteredBusinessName,
				le.RegisteredAddress, le.RegisteredAddressCity, le.RegisteredAddressPostalCode, le.RegisteredCountry, le.RegisteredCountryCode
		}
	}
	for _, l := range d.LineItems {
		q, _ := l.Quantity.Float64()
		if num(l.Discount) != 0 {
			r.Discount = true
		}
		r.Lines = append(r.Lines, Line{Code: l.Code, Description: l.Description, QuantityMilli: int64(q*1000 + 0.5), Unit: enum(l.Unit, unitByNumber),
			UnitPriceCents: num(l.Price), TaxCode: enum(l.TaxPercentage, taxByNumber), NetCents: num(l.LineTotal) - num(l.TaxAmount), VATCents: num(l.TaxAmount)})
	}
	return r
}

// flex reads a JSON string or number: Jinius accepts and may return enums either way.
type flex string

func (f *flex) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" {
		*f = ""
		return nil
	}
	if strings.HasPrefix(s, `"`) {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*f = flex(v)
		return nil
	}
	*f = flex(s)
	return nil
}

var (
	taxByNumber  = []string{"None", "Exempted", "FivePercent", "NinePercent", "NineteenPercent", "ThreePercent", "ReverseCharge", "ExportItem", "EeaIntraCommunity", "OutsideVatScope"}
	unitByNumber = []string{"Boxes", "Kilos", "Pieces", "Litres", "Activity", "Months", "Days", "Hours", "SquareMeters", "CubicMeters", "Meters", "Kilometers", "KilowattHours"}
)

func enum(v flex, names []string) string {
	if n, err := strconv.Atoi(string(v)); err == nil {
		if n >= 0 && n < len(names) {
			return names[n]
		}
	}
	return string(v)
}

// PartyEmail is a company's email address as Jinius knows it.
type PartyEmail struct {
	Party
	Email string
}

// EmailFinder finds companies' email addresses on Jinius.
type EmailFinder interface {
	KnownEmails(ctx context.Context) ([]PartyEmail, error)
}

var _ EmailFinder = (*HTTP)(nil)

// KnownEmails reads the only emails the Jinius API carries: the supplier's address on remittance
// payments you sent in the last two years (GET /v3/remittances/sent/payments). Invoices themselves
// have no email. 404 (no remittances) is an empty list.
func (c *HTTP) KnownEmails(ctx context.Context) ([]PartyEmail, error) {
	from := time.Now().AddDate(-2, 0, 0).Format("2006-01-02")
	to := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	var out []PartyEmail
	for page := 1; page <= 20; page++ {
		var list struct {
			Payments []struct {
				Company string `json:"company"`
				Email   string `json:"email"`
				Tax     *struct {
					VatNumber                 string `json:"vatNumber"`
					CompanyRegistrationNumber string `json:"companyRegistrationNumber"`
					TaxIdentificationNumber   string `json:"taxIdentificationNumber"`
				} `json:"legalEntityTaxationFields"`
			} `json:"payments"`
			PageResponse struct {
				TotalPages int `json:"totalPages"`
			} `json:"pageResponse"`
		}
		path := fmt.Sprintf("/v3/remittances/sent/payments?submissionDateFrom=%s&submissionDateTo=%s&page=%d&pageSize=50", from, to, page)
		err := c.do(ctx, http.MethodGet, path, nil, "", &list)
		var je *Error
		if errors.As(err, &je) && je.Status == http.StatusNotFound {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		for _, p := range list.Payments {
			if strings.TrimSpace(p.Email) == "" {
				continue
			}
			pe := PartyEmail{Party: Party{Name: p.Company}, Email: strings.TrimSpace(p.Email)}
			if p.Tax != nil {
				pe.VATNumber, pe.RegNumber, pe.TaxID = p.Tax.VatNumber, p.Tax.CompanyRegistrationNumber, p.Tax.TaxIdentificationNumber
			}
			out = append(out, pe)
		}
		if len(list.Payments) < 50 || list.PageResponse.TotalPages <= page {
			break
		}
	}
	return out, nil
}

// EmailFor picks the address of the company matching p: by VAT number, TIC or registration
// number, else by name (ignoring case and "Ltd").
func EmailFor(known []PartyEmail, p Party) string {
	eq := func(a, b string) bool {
		return a != "" && strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	for _, k := range known {
		if eq(p.VATNumber, k.VATNumber) || eq(p.TaxID, k.TaxID) || eq(p.RegNumber, k.RegNumber) {
			return k.Email
		}
	}
	norm := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		for _, suf := range []string{" limited", " ltd.", " ltd"} {
			s = strings.TrimSuffix(s, suf)
		}
		return strings.TrimSpace(s)
	}
	for _, k := range known {
		if n := norm(p.Name); n != "" && n == norm(k.Name) {
			return k.Email
		}
	}
	return ""
}

// ManualPayer tells Jinius that a received invoice was paid outside Jinius (as its recipient).
type ManualPayer interface {
	MarkAsPaid(ctx context.Context, jiniusID string, amountCents int64, on time.Time, reference string) (string, error)
}

var _ ManualPayer = (*HTTP)(nil)

// MarkAsPaid is POST /v3/invoices/{id}/markAsPaid (recipient): the invoice goes to InReview until
// its issuer accepts the payment. Returns the invoice's new status.
func (c *HTTP) MarkAsPaid(ctx context.Context, jiniusID string, amountCents int64, on time.Time, reference string) (string, error) {
	var d document
	err := c.do(ctx, http.MethodPost, "/v3/invoices/"+url.PathEscape(jiniusID)+"/markAsPaid", map[string]any{
		"paymentAmount": money(amountCents), "paymentMethod": "Other", "invoicePaymentDate": day(on),
		"referenceNumber": reference, "comments": "Paid from Kerdos",
	}, "", &d)
	if err != nil {
		return "", err
	}
	if d.Status == "" {
		return StatusInReview, nil
	}
	return string(d.Status), nil
}
