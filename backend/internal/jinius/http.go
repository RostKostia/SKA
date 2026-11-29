package jinius

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// HTTP is the real Jinius Integrations API (v3), authenticated with a client id and secret
// (TokenSource). It issues Kerdos's invoices as e-invoices, attaches the PDF, and reads back
// their status and payments. See docs/jinius.md for the field mapping.
type HTTP struct {
	Tokens    *TokenSource
	PublicURL string // the frontend, for the pay link in emails
	HTTP      *http.Client
	// Issuer overrides or completes what Jinius reports about our own legal entity (JINIUS_ISSUER_*).
	Issuer Party
	// Log, when set, gets one line per call: method, full URL, status, time. Never the token.
	Log *slog.Logger

	mu   sync.Mutex
	self *Party
}

var (
	_ Client    = (*HTTP)(nil)
	_ Directory = (*HTTP)(nil)
)

func (c *HTTP) Name() string { return "jinius" }

func (c *HTTP) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second}
}

func (c *HTTP) base() string { return strings.TrimRight(c.Tokens.BaseURL, "/") }

// do sends one authenticated request. body is JSON-encoded unless it is already a *bytes.Buffer
// (with contentType set). out, when not nil, receives the decoded JSON answer.
func (c *HTTP) do(ctx context.Context, method, path string, body any, contentType string, out any) error {
	token, err := c.Tokens.Token(ctx)
	if err != nil {
		return err
	}
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case *bytes.Buffer:
		rd = b
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			return err
		}
		rd, contentType = bytes.NewReader(raw), "application/json"
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base()+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	start := time.Now()
	resp, err := c.client().Do(req)
	if err != nil {
		if c.Log != nil {
			c.Log.Warn("jinius call failed", "method", method, "url", c.base()+path, "err", err)
		}
		return fmt.Errorf("could not reach Jinius at %s: %w", c.base(), err)
	}
	defer resp.Body.Close()
	if c.Log != nil {
		c.Log.Info("jinius call", "method", method, "url", c.base()+path, "status", resp.StatusCode, "ms", time.Since(start).Milliseconds())
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return errorFrom(resp.StatusCode, raw)
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("Jinius answered %s %s with unexpected JSON: %w", method, path, err)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Payload types (the parts of the v3 Document that Kerdos uses)
// ---------------------------------------------------------------------------

type legalEntityDetails struct {
	RegisteredBusinessName      string `json:"registeredBusinessName,omitempty"`
	RegisteredAddress           string `json:"registeredAddress,omitempty"`
	RegisteredAddressCity       string `json:"registeredAddressCity,omitempty"`
	RegisteredAddressPostalCode string `json:"registeredAddressPostalCode,omitempty"`
	RegisteredCountry           string `json:"registeredCountry,omitempty"`
	RegisteredCountryCode       string `json:"registeredCountryCode,omitempty"`
}

type lineItem struct {
	Code          string      `json:"code"`
	Description   string      `json:"description"`
	Quantity      json.Number `json:"quantity"`
	Unit          flex        `json:"unit"`
	Price         json.Number `json:"price"`
	TaxPercentage flex        `json:"taxPercentage"`
	Discount      json.Number `json:"discount"`
	LineTotal     json.Number `json:"lineTotal"`
	TaxAmount     json.Number `json:"taxAmount"`
}

type exemption struct {
	TaxPercentageCode string `json:"taxPercentageCode"`
	ReasonText        string `json:"reasonText"`
}

type document struct {
	ID                                 string              `json:"id,omitempty"`
	DocumentNumber                     string              `json:"documentNumber"`
	Currency                           string              `json:"currency,omitempty"`
	Status                             flex                `json:"status,omitempty"`
	IssueDate                          string              `json:"issueDate"`
	DueDate                            string              `json:"dueDate"`
	Description                        string              `json:"description,omitempty"`
	IssuerVatNumber                    string              `json:"issuerVatNumber,omitempty"`
	IssuerTaxIdNumber                  string              `json:"issuerTaxIdNumber,omitempty"`
	IssuerCompanyRegistrationNumber    string              `json:"issuerCompanyRegistrationNumber,omitempty"`
	IssuerLegalEntityDetails           *legalEntityDetails `json:"issuerLegalEntityDetails,omitempty"`
	RecipientVatNumber                 string              `json:"recipientVatNumber,omitempty"`
	RecipientTaxIdNumber               string              `json:"recipientTaxIdNumber,omitempty"`
	RecipientCompanyRegistrationNumber string              `json:"recipientCompanyRegistrationNumber,omitempty"`
	RecipientLegalEntityDetails        *legalEntityDetails `json:"recipientLegalEntityDetails,omitempty"`
	OrderReference                     string              `json:"orderReference,omitempty"`
	VatExemptionReasons                []exemption         `json:"vatExemptionReasons,omitempty"`
	LineItems                          []lineItem          `json:"lineItems"`
	Net                                json.Number         `json:"net"`
	VatAmount                          json.Number         `json:"vatAmount"`
	TotalAmount                        json.Number         `json:"totalAmount"`
	Discount                           json.Number         `json:"discount"`
	Initial                            json.Number         `json:"initial"`
	Payments                           []docPayment        `json:"payments,omitempty"`
}

type docPayment struct {
	Kind   string  `json:"kind"`
	ID     string  `json:"id"`
	Amount float64 `json:"amount"`
	Status string  `json:"status"`
}

type documentList struct {
	Documents []document `json:"documents"`
}

// money turns cents into an exact JSON number: 12345 → 123.45, -5 → -0.05.
func money(cents int64) json.Number {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	return json.Number(fmt.Sprintf("%s%d.%02d", sign, cents/100, cents%100))
}

// quantity turns thousandths into a JSON number: 1500 → 1.5.
func quantity(milli int64) json.Number {
	s := strconv.FormatInt(milli/1000, 10)
	if f := milli % 1000; f != 0 {
		s += "." + strings.TrimRight(fmt.Sprintf("%03d", f), "0")
	}
	return json.Number(s)
}

func day(t time.Time) string { return t.Format("2006-01-02") + "T00:00:00Z" }

func details(p Party) *legalEntityDetails {
	d := legalEntityDetails{RegisteredBusinessName: p.Name, RegisteredAddress: p.Address, RegisteredAddressCity: p.City,
		RegisteredAddressPostalCode: p.Postcode, RegisteredCountry: p.Country, RegisteredCountryCode: p.CountryCode}
	// The object's fields are all required by the schema once it is sent, so send it only when complete.
	if d.RegisteredBusinessName == "" || d.RegisteredAddress == "" || d.RegisteredAddressCity == "" ||
		d.RegisteredAddressPostalCode == "" || d.RegisteredCountryCode == "" {
		return nil
	}
	if d.RegisteredCountry == "" {
		d.RegisteredCountry = countryName(d.RegisteredCountryCode)
	}
	return &d
}

func countryName(code string) string {
	switch strings.ToUpper(code) {
	case "CY":
		return "Cyprus"
	case "GR":
		return "Greece"
	}
	return strings.ToUpper(code)
}

// BuildDocument is the Jinius document for an invoice. Totals come from the lines, which already
// carry Kerdos's own per-line rounding: Jinius accepts a cent of difference per line.
func BuildDocument(inv Invoice) (document, error) {
	if len(inv.Lines) == 0 {
		return document{}, errors.New("an invoice needs at least one line")
	}
	doc := document{
		DocumentNumber: inv.Number, Currency: inv.Currency, IssueDate: day(inv.IssueDate), DueDate: day(inv.DueDate),
		Description:                        inv.Description,
		IssuerVatNumber:                    inv.Issuer.VATNumber,
		IssuerTaxIdNumber:                  inv.Issuer.TaxID,
		IssuerCompanyRegistrationNumber:    inv.Issuer.RegNumber,
		IssuerLegalEntityDetails:           details(inv.Issuer),
		RecipientVatNumber:                 inv.Recipient.VATNumber,
		RecipientTaxIdNumber:               inv.Recipient.TaxID,
		RecipientCompanyRegistrationNumber: inv.Recipient.RegNumber,
		RecipientLegalEntityDetails:        details(inv.Recipient),
	}
	if doc.Currency == "" {
		doc.Currency = "EUR"
	}
	var net, vat int64
	exempt := map[string]bool{}
	for i, l := range inv.Lines {
		code := l.TaxCode
		if code == "" {
			return document{}, fmt.Errorf("line %d has no VAT category", i+1)
		}
		if NeedsExemptionReason(code) && !exempt[code] {
			exempt[code] = true
			reason := inv.ExemptionReason
			if reason == "" {
				reason = DefaultExemptionReason(code)
			}
			doc.VatExemptionReasons = append(doc.VatExemptionReasons, exemption{TaxPercentageCode: code, ReasonText: reason})
		}
		lineCode := l.Code
		if lineCode == "" {
			lineCode = fmt.Sprintf("L%03d", i+1)
		}
		unit := l.Unit
		if unit == "" {
			unit = "Activity"
		}
		doc.LineItems = append(doc.LineItems, lineItem{Code: lineCode, Description: l.Description, Quantity: quantity(l.QuantityMilli),
			Unit: flex(unit), Price: money(l.UnitPriceCents), TaxPercentage: flex(code), Discount: money(0),
			LineTotal: money(l.NetCents + l.VATCents), TaxAmount: money(l.VATCents)})
		net += l.NetCents
		vat += l.VATCents
	}
	doc.Net, doc.VatAmount, doc.TotalAmount, doc.Discount, doc.Initial = money(net), money(vat), money(net+vat), money(0), money(net)
	return doc, nil
}

// ---------------------------------------------------------------------------
// Client
// ---------------------------------------------------------------------------

// ErrRecipientNotOnJinius means the client can't receive Jinius e-invoices: Kerdos has fewer than two
// of their VAT number, tax id and registration number, or Jinius doesn't know them.
var ErrRecipientNotOnJinius = errors.New("the client is not on Jinius")

func idCount(p Party) int {
	n := 0
	for _, v := range []string{p.VATNumber, p.TaxID, p.RegNumber} {
		if strings.TrimSpace(v) != "" {
			n++
		}
	}
	return n
}

// Deliver issues the invoice on Jinius (status WaitingApproval) and attaches its PDF. Issuing the
// same number twice is safe: Jinius answers 409 and the existing document is used.
func (c *HTTP) Deliver(ctx context.Context, inv Invoice) (Delivery, error) {
	if idCount(inv.Recipient) < 2 {
		return Delivery{}, fmt.Errorf("%w: add at least two of the client's VAT number, tax id (TIC) and company registration number", ErrRecipientNotOnJinius)
	}
	var warnings []string
	if idCount(inv.Issuer) < 2 {
		// Jinius knows the issuer from the token too, so a missing self-lookup isn't fatal.
		if self, err := c.Self(ctx); err == nil {
			inv.Issuer = mergeParty(inv.Issuer, self)
		} else {
			warnings = append(warnings, "issuer details left to Jinius: "+err.Error())
		}
	}
	doc, err := BuildDocument(inv)
	if err != nil {
		return Delivery{}, err
	}
	var created document
	err = c.do(ctx, http.MethodPost, "/v3/invoices", doc, "", &created)
	var je *Error
	switch {
	case errors.As(err, &je) && je.Status == http.StatusConflict:
		existing, findErr := c.findIssued(ctx, inv.Number)
		if findErr != nil {
			return Delivery{}, fmt.Errorf("Jinius already has invoice %s but it could not be found: %w", inv.Number, findErr)
		}
		created = existing
	case errors.As(err, &je) && je.Status == http.StatusNotFound:
		return Delivery{}, fmt.Errorf("%w: %s", ErrRecipientNotOnJinius, je.Detail)
	case err != nil:
		return Delivery{}, err
	}
	if created.ID == "" {
		return Delivery{}, errors.New("Jinius created the invoice but returned no id")
	}
	d := Delivery{Provider: c.Name(), ExternalID: created.ID, Status: string(created.Status), Warnings: warnings}
	if inv.PayToken != "" && c.PublicURL != "" {
		d.PaymentLinkURL = strings.TrimRight(c.PublicURL, "/") + "/pay/" + inv.PayToken
	}
	if len(inv.PDF) > 0 {
		if err := c.AttachPDF(ctx, created.ID, inv.PDFName, inv.PDF); err != nil {
			d.Warnings = append(d.Warnings, "PDF not attached on Jinius: "+err.Error())
		}
	}
	return d, nil
}

func (c *HTTP) findIssued(ctx context.Context, number string) (document, error) {
	var list documentList
	if err := c.do(ctx, http.MethodGet, "/v3/invoices/receivable?documentNumber="+url.QueryEscape(number), nil, "", &list); err != nil {
		return document{}, err
	}
	for _, d := range list.Documents {
		if d.DocumentNumber == number {
			return d, nil
		}
	}
	return document{}, errors.New("not in the list of issued invoices")
}

// AttachPDF uploads the invoice PDF (POST /v3/invoices/{id}/attachPdf, multipart field "file").
func (c *HTTP) AttachPDF(ctx context.Context, jiniusID, name string, pdf []byte) error {
	if name == "" {
		name = "invoice.pdf"
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreatePart(map[string][]string{
		"Content-Disposition": {`form-data; name="file"; filename="` + strings.ReplaceAll(name, `"`, "") + `"`},
		"Content-Type":        {"application/pdf"},
	})
	if err != nil {
		return err
	}
	if _, err := part.Write(pdf); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.do(ctx, http.MethodPost, "/v3/invoices/"+url.PathEscape(jiniusID)+"/attachPdf", &buf, w.FormDataContentType(), nil)
}

func (c *HTTP) get(ctx context.Context, jiniusID string) (document, error) {
	var d document
	err := c.do(ctx, http.MethodGet, "/v3/invoices/"+url.PathEscape(jiniusID), nil, "", &d)
	return d, err
}

func (c *HTTP) InvoiceStatus(ctx context.Context, jiniusID string) (string, error) {
	d, err := c.get(ctx, jiniusID)
	return string(d.Status), err
}

func cents(f float64) int64 {
	if f < 0 {
		return -int64(-f*100 + 0.5)
	}
	return int64(f*100 + 0.5)
}

func total(d document) int64 {
	f, _ := d.TotalAmount.Float64()
	return cents(f)
}

func paid(d document) int64 {
	var sum int64
	for _, p := range d.Payments {
		if strings.EqualFold(p.Status, "Completed") {
			sum += cents(p.Amount)
		}
	}
	return sum
}

// CreatePayment pays the open amount through OneBank (POST /v3/invoices/{id}/payments). Jinius
// returns no payment id, so the invoice id stands in for it.
func (c *HTTP) CreatePayment(ctx context.Context, jiniusID string) (Payment, error) {
	d, err := c.get(ctx, jiniusID)
	if err != nil {
		return Payment{}, err
	}
	open := total(d) - paid(d)
	if open <= 0 {
		return Payment{ID: jiniusID, State: PaymentCompleted}, nil
	}
	var out struct {
		PaymentStatus string `json:"paymentStatus"`
	}
	if err := c.do(ctx, http.MethodPost, "/v3/invoices/"+url.PathEscape(jiniusID)+"/payments",
		map[string]any{"paymentAmount": money(open)}, "", &out); err != nil {
		return Payment{}, err
	}
	return Payment{ID: jiniusID, State: paymentState(out.PaymentStatus)}, nil
}

func paymentState(s string) PaymentState {
	switch strings.ToLower(s) {
	case "completed", "paid":
		return PaymentCompleted
	case "rejected", "failed", "declined":
		return PaymentRejected
	}
	return PaymentPending
}

// GetPayment re-reads the invoice: paid means completed.
func (c *HTTP) GetPayment(ctx context.Context, paymentID string) (Payment, error) {
	d, err := c.get(ctx, paymentID)
	if err != nil {
		return Payment{}, err
	}
	if string(d.Status) == StatusPaid {
		return Payment{ID: paymentID, State: PaymentCompleted}, nil
	}
	for _, p := range d.Payments {
		if paymentState(p.Status) == PaymentRejected {
			return Payment{ID: paymentID, State: PaymentRejected}, nil
		}
	}
	return Payment{ID: paymentID, State: PaymentPending}, nil
}

// AcceptPayment accepts the manual payment the client declared (by matching amount).
func (c *HTTP) AcceptPayment(ctx context.Context, jiniusID string) error {
	d, err := c.get(ctx, jiniusID)
	if err != nil {
		return err
	}
	var amount int64
	for _, p := range d.Payments {
		if strings.Contains(strings.ToLower(p.Status), "pending") {
			amount = cents(p.Amount)
		}
	}
	if amount == 0 {
		amount = total(d) - paid(d)
	}
	return c.do(ctx, http.MethodPost, "/v3/invoices/"+url.PathEscape(jiniusID)+"/acceptPayment",
		map[string]any{"paymentAmount": money(amount)}, "", nil)
}

func (c *HTTP) DeclinePayment(ctx context.Context, jiniusID string) error {
	return c.do(ctx, http.MethodPost, "/v3/invoices/"+url.PathEscape(jiniusID)+"/declinePayment", nil, "", nil)
}

// ---------------------------------------------------------------------------
// Legal entities
// ---------------------------------------------------------------------------

type legalEntity struct {
	Name                      string `json:"name"`
	TaxIDNumber               string `json:"taxIdNumber"`
	VatNumber                 string `json:"vatNumber"`
	CompanyRegistrationNumber string `json:"companyRegistrationNumber"`
	BusinessUnits             []struct {
		Name        string `json:"name"`
		Address     string `json:"address"`
		City        string `json:"city"`
		Postcode    string `json:"postcode"`
		CountryCode string `json:"countryCode"`
	} `json:"businessUnits"`
}

// LookupParty finds a legal entity on Jinius by its taxation fields (GET /v3/legalEntities). It
// returns ErrRecipientNotOnJinius when Jinius doesn't know it.
func (c *HTTP) LookupParty(ctx context.Context, ids Party) (Party, error) {
	q := url.Values{}
	if ids.VATNumber != "" {
		q.Set("VatNumber", ids.VATNumber)
	}
	if ids.TaxID != "" {
		q.Set("TaxIdentificationNumber", ids.TaxID)
	}
	if ids.RegNumber != "" {
		q.Set("CompanyRegistrationNumber", ids.RegNumber)
	}
	if len(q) == 0 {
		return Party{}, fmt.Errorf("%w: no VAT number, tax id or registration number", ErrRecipientNotOnJinius)
	}
	var out struct {
		LegalEntities []legalEntity `json:"legalEntities"`
	}
	err := c.do(ctx, http.MethodGet, "/v3/legalEntities?"+q.Encode(), nil, "", &out)
	var je *Error
	if errors.As(err, &je) && je.Status == http.StatusNotFound || err == nil && len(out.LegalEntities) == 0 {
		return Party{}, ErrRecipientNotOnJinius
	}
	if err != nil {
		return Party{}, err
	}
	e := out.LegalEntities[0]
	p := Party{Name: e.Name, VATNumber: e.VatNumber, TaxID: e.TaxIDNumber, RegNumber: e.CompanyRegistrationNumber}
	for _, bu := range e.BusinessUnits {
		if bu.Address != "" {
			p.Address, p.City, p.Postcode, p.CountryCode = bu.Address, bu.City, bu.Postcode, bu.CountryCode
			break
		}
	}
	p.Country = countryName(p.CountryCode)
	return mergeParty(p, ids), nil
}

// Self is our own legal entity. Jinius has no "who am I" endpoint, so: the taxation fields in the
// access token's claims (or JINIUS_ISSUER_*), completed by a Legal Entity Search; failing that, the
// issuer of an invoice we already issued.
func (c *HTTP) Self(ctx context.Context) (Party, error) {
	c.mu.Lock()
	if c.self != nil {
		p := *c.self
		c.mu.Unlock()
		return p, nil
	}
	c.mu.Unlock()

	ids := c.Issuer
	if idCount(ids) < 2 {
		token, err := c.Tokens.Token(ctx)
		if err != nil {
			return Party{}, err
		}
		ids = mergeParty(ids, ClaimsParty(token))
	}
	var self Party
	if idCount(ids) >= 1 {
		if p, err := c.LookupParty(ctx, ids); err == nil {
			self = mergeParty(c.Issuer, p)
		}
	}
	if idCount(self) < 2 {
		// A search without filters: if it returns exactly one entity, that's us.
		var out struct {
			LegalEntities []legalEntity `json:"legalEntities"`
		}
		if err := c.do(ctx, http.MethodGet, "/v3/legalEntities", nil, "", &out); err == nil && len(out.LegalEntities) == 1 {
			e := out.LegalEntities[0]
			p := Party{Name: e.Name, VATNumber: e.VatNumber, TaxID: e.TaxIDNumber, RegNumber: e.CompanyRegistrationNumber}
			for _, bu := range e.BusinessUnits {
				if bu.Address != "" {
					p.Address, p.City, p.Postcode, p.CountryCode = bu.Address, bu.City, bu.Postcode, bu.CountryCode
					break
				}
			}
			self = mergeParty(self, p)
		}
	}
	if idCount(self) < 2 {
		var list documentList
		if err := c.do(ctx, http.MethodGet, "/v3/invoices/receivable?page=1&pageSize=1", nil, "", &list); err == nil && len(list.Documents) > 0 {
			d := list.Documents[0]
			p := Party{VATNumber: d.IssuerVatNumber, TaxID: d.IssuerTaxIdNumber, RegNumber: d.IssuerCompanyRegistrationNumber}
			if le := d.IssuerLegalEntityDetails; le != nil {
				p.Name, p.Address, p.City, p.Postcode, p.Country, p.CountryCode = le.RegisteredBusinessName, le.RegisteredAddress,
					le.RegisteredAddressCity, le.RegisteredAddressPostalCode, le.RegisteredCountry, le.RegisteredCountryCode
			}
			self = mergeParty(mergeParty(self, ids), p)
		}
	}
	if idCount(self) < 2 {
		// The recipient of an invoice we received is us.
		var list documentList
		if err := c.do(ctx, http.MethodGet, "/v3/invoices/payable?page=1&pageSize=1", nil, "", &list); err == nil && len(list.Documents) > 0 {
			d := list.Documents[0]
			p := Party{VATNumber: d.RecipientVatNumber, TaxID: d.RecipientTaxIdNumber, RegNumber: d.RecipientCompanyRegistrationNumber}
			if le := d.RecipientLegalEntityDetails; le != nil {
				p.Name, p.Address, p.City, p.Postcode, p.Country, p.CountryCode = le.RegisteredBusinessName, le.RegisteredAddress,
					le.RegisteredAddressCity, le.RegisteredAddressPostalCode, le.RegisteredCountry, le.RegisteredCountryCode
			}
			if idCount(p) >= 1 {
				if found, err := c.LookupParty(ctx, p); err == nil {
					p = mergeParty(found, p) // Jinius's register first
				}
			}
			self = mergeParty(mergeParty(self, ids), p)
		}
	}
	self = mergeParty(self, ids)
	if idCount(self) < 2 {
		return Party{}, errors.New("Jinius did not say which company this account belongs to: set two of JINIUS_ISSUER_VAT, JINIUS_ISSUER_TIC and JINIUS_ISSUER_REG (as registered on Jinius)")
	}
	c.mu.Lock()
	c.self = &self
	c.mu.Unlock()
	return self, nil
}

// mergeParty keeps a's fields and fills the empty ones from b.
func mergeParty(a, b Party) Party {
	pick := func(x, y string) string {
		if strings.TrimSpace(x) != "" {
			return x
		}
		return y
	}
	return Party{Name: pick(a.Name, b.Name), VATNumber: pick(a.VATNumber, b.VATNumber), TaxID: pick(a.TaxID, b.TaxID),
		RegNumber: pick(a.RegNumber, b.RegNumber), Address: pick(a.Address, b.Address), City: pick(a.City, b.City),
		Postcode: pick(a.Postcode, b.Postcode), Country: pick(a.Country, b.Country), CountryCode: pick(a.CountryCode, b.CountryCode),
		Email: pick(a.Email, b.Email), IBAN: pick(a.IBAN, b.IBAN)}
}

// ClaimsParty reads taxation fields from a JWT's claims, whatever the claim names (vat…, tax…/tic…,
// registration…/crn…, …name). It never checks the signature: the token came from Jinius itself.
func ClaimsParty(token string) Party {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return Party{}
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return Party{}
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil {
		return Party{}
	}
	var p Party
	var walk func(m map[string]any)
	walk = func(m map[string]any) {
		for k, v := range m {
			if sub, ok := v.(map[string]any); ok {
				walk(sub)
				continue
			}
			s, ok := v.(string)
			if !ok || s == "" {
				continue
			}
			key := strings.ToLower(strings.NewReplacer("_", "", "-", "", ".", "", ":", "").Replace(k))
			if i := strings.LastIndex(key, "/"); i >= 0 { // URI-style claim names
				key = key[i+1:]
			}
			switch {
			case strings.Contains(key, "vat"):
				p.VATNumber = pick(p.VATNumber, s)
			case strings.Contains(key, "registration") || key == "crn" || strings.Contains(key, "regnumber") || strings.Contains(key, "regnum"):
				p.RegNumber = pick(p.RegNumber, s)
			case strings.Contains(key, "taxid") || key == "tic" || key == "tin" || strings.Contains(key, "taxidentification") || strings.Contains(key, "taxnumber"):
				p.TaxID = pick(p.TaxID, s)
			case strings.Contains(key, "legalentityname") || strings.Contains(key, "companyname") || strings.Contains(key, "businessname"):
				p.Name = pick(p.Name, s)
			}
		}
	}
	walk(claims)
	return p
}

func pick(have, s string) string {
	if have != "" {
		return have
	}
	return s
}
