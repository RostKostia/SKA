// Package jinius is Kerdos's side of Jinius (BoC's B2B platform): delivering invoices and, for
// getting paid, the payments and statuses Jinius reports. Only the mock exists so far; a real client
// implements Client.
package jinius

import (
	"context"
	"time"
)

type Invoice struct {
	ID          string
	Number      string // Kerdos's serial number, e.g. KRD-2026-0001: also the Jinius documentNumber
	ClientName  string
	ClientEmail string
	AmountCents int64
	DueDate     time.Time
	PayToken    string

	// For a real e-invoice (HTTP); the mock ignores them.
	IssueDate       time.Time
	Currency        string
	Description     string
	Lines           []Line
	Issuer          Party
	Recipient       Party
	ExemptionReason string // for exempt / zero-rated lines; a default per category when empty
	PDF             []byte
	PDFName         string
}

// Line is one invoice line with Kerdos's own rounding: net = round(qty × price), VAT = round(net × rate).
type Line struct {
	Code           string
	Description    string
	QuantityMilli  int64
	Unit           string // a Jinius unit: Hours, Days, Pieces, Activity… (see UnitCode)
	UnitPriceCents int64
	TaxCode        string // a Jinius tax percentage: NineteenPercent, NinePercent, Exempted… (see TaxCodes)
	NetCents       int64
	VATCents       int64
}

// Party is a legal entity on an invoice: the issuer (us) or the recipient (the client).
type Party struct {
	Name        string `json:"name"`
	VATNumber   string `json:"vat_number"`
	TaxID       string `json:"tax_id"`     // TIC
	RegNumber   string `json:"reg_number"` // company registration number
	Address     string `json:"address"`
	City        string `json:"city"`
	Postcode    string `json:"postcode"`
	Country     string `json:"country"`
	CountryCode string `json:"country_code"`
	Email       string `json:"email,omitempty"`
	IBAN        string `json:"iban,omitempty"`
}

type Delivery struct {
	Provider       string // "jinius" or "mock"
	ExternalID     string
	PaymentLinkURL string
	Status         string   // the Jinius status right after issuing, e.g. WaitingApproval
	Warnings       []string // things that didn't work but didn't stop delivery (e.g. the PDF upload)
}

// Directory finds legal entities: our own (Self) and a client's by their taxation fields.
type Directory interface {
	Self(ctx context.Context) (Party, error)
	LookupParty(ctx context.Context, ids Party) (Party, error)
}

type Deliverer interface {
	Deliver(ctx context.Context, inv Invoice) (Delivery, error)
}

// Invoice statuses Jinius reports (GET /v3/invoices/{id}).
const (
	StatusWaitingApproval = "WaitingApproval" // the guide also writes WaitingForApproval
	StatusApproved        = "Approved"
	StatusPaid            = "Paid"
	StatusRejected        = "Rejected"
	StatusVoided          = "Voided"
	StatusInReview        = "InReview"
)

// PaymentState is where a payment stands, in Kerdos's own words.
// TODO(jinius-fields): map Jinius's real payment status values onto these; the integration
// reference lists the endpoints but not the status field or its values.
type PaymentState string

const (
	PaymentCompleted PaymentState = "completed"
	PaymentPending   PaymentState = "pending"
	PaymentRejected  PaymentState = "rejected"
)

type Payment struct {
	ID    string
	State PaymentState
}

// Client is everything Kerdos asks of Jinius.
type Client interface {
	Deliverer
	// Name is what payments and invoices record as their provider: "jinius" or "mock".
	Name() string
	// CreatePayment is POST /v3/invoices/{id}/payments: the payer pays through Jinius OneBank.
	CreatePayment(ctx context.Context, invoiceID string) (Payment, error)
	// GetPayment is GET /v3/payments/{id}.
	GetPayment(ctx context.Context, paymentID string) (Payment, error)
	// InvoiceStatus is the status field of GET /v3/invoices/{id}.
	InvoiceStatus(ctx context.Context, invoiceID string) (string, error)
	// AcceptPayment and DeclinePayment are POST /v3/invoices/{id}/acceptPayment and /declinePayment:
	// the issuer answers a payment the payer declared with markAsPaid. Kerdos never calls the
	// issuer-only setAsPaid endpoints.
	AcceptPayment(ctx context.Context, invoiceID string) error
	DeclinePayment(ctx context.Context, invoiceID string) error
}

// Mock "sends" the invoice, points the payment link at Kerdos's own pay page, and stands in for
// Jinius's integration environment, where by default every payment completes.
type Mock struct {
	PublicURL string // the frontend, e.g. http://localhost:3000
	// Outcome is how a new payment starts: completed (the default), pending or rejected.
	Outcome PaymentState
	// Settled is what a pending payment turns into when it is asked about again (default completed).
	Settled PaymentState
	// Status is what InvoiceStatus reports (default Approved).
	Status string
}

var (
	_ Client    = Mock{}
	_ Directory = Mock{}
)

// Self: the mock has no company of its own; Kerdos's company settings fill the form.
func (m Mock) Self(context.Context) (Party, error) { return Party{}, nil }

// LookupParty: every client "exists" with the ids Kerdos already has.
func (m Mock) LookupParty(_ context.Context, ids Party) (Party, error) { return ids, nil }

func (m Mock) Name() string { return "mock" }

func (m Mock) Deliver(_ context.Context, inv Invoice) (Delivery, error) {
	return Delivery{Provider: "mock", ExternalID: "mock-" + inv.ID, PaymentLinkURL: m.PublicURL + "/pay/" + inv.PayToken}, nil
}

func (m Mock) CreatePayment(_ context.Context, invoiceID string) (Payment, error) {
	state := m.Outcome
	if state == "" {
		state = PaymentCompleted
	}
	return Payment{ID: "mock-pay-" + invoiceID, State: state}, nil
}

func (m Mock) GetPayment(_ context.Context, paymentID string) (Payment, error) {
	state := m.Outcome
	if state == "" {
		state = PaymentCompleted
	}
	if state == PaymentPending {
		state = m.Settled
		if state == "" {
			state = PaymentCompleted
		}
	}
	return Payment{ID: paymentID, State: state}, nil
}

func (m Mock) InvoiceStatus(context.Context, string) (string, error) {
	if m.Status == "" {
		return StatusApproved, nil
	}
	return m.Status, nil
}

func (m Mock) AcceptPayment(context.Context, string) error  { return nil }
func (m Mock) DeclinePayment(context.Context, string) error { return nil }
