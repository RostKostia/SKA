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
	Number      string
	ClientName  string
	ClientEmail string
	AmountCents int64
	DueDate     time.Time
	PayToken    string
}

type Delivery struct {
	Provider       string // "jinius" or "mock"
	ExternalID     string
	PaymentLinkURL string
}

type Deliverer interface {
	Deliver(ctx context.Context, inv Invoice) (Delivery, error)
}

// Invoice statuses Jinius reports (GET /v3/invoices/{id}).
const (
	StatusWaitingApproval = "WaitingApproval"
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

var _ Client = Mock{}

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
