package app

import (
	"context"
	"sync"
	"time"

	"github.com/RostKostia/SKA/backend/internal/jinius"
)

// JiniusSwitch issues invoices with the Jinius account connected on the Account page (the
// owner's first, else any connected member's). With none connected it falls back to the mock, so
// the app keeps working; connecting an account switches it to the real Jinius without a restart.
type JiniusSwitch struct {
	App  *App
	Mock jinius.Mock

	mu       sync.Mutex
	checked  time.Time
	userID   string
	clientID string
	secret   string
	real     *jinius.HTTP
}

var (
	_ jinius.Client    = (*JiniusSwitch)(nil)
	_ jinius.Directory = (*JiniusSwitch)(nil)
)

// current is the real client for the connected account, or nil for the mock.
func (s *JiniusSwitch) current(ctx context.Context) *jinius.HTTP {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.checked) < 15*time.Second {
		return s.real
	}
	s.checked = time.Now()
	var userID string
	err := s.App.DB.QueryRowContext(ctx, `SELECT j.user_id::text FROM jinius_connections j JOIN users u ON u.id = j.user_id
		ORDER BY (u.role = 'admin') DESC, (j.status = 'connected') DESC, j.connected_at LIMIT 1`).Scan(&userID)
	if err != nil {
		s.real = nil
		return nil
	}
	entry, err := s.App.jiniusEntry(ctx, userID)
	if err != nil {
		s.App.Log.Warn("Jinius connection not usable, using the mock", "err", err)
		s.real = nil
		return nil
	}
	src := entry.source
	if s.real == nil || s.userID != userID || s.clientID != src.ClientID || s.secret != entry.secret {
		s.real = &jinius.HTTP{Tokens: src, PublicURL: s.Mock.PublicURL, Log: s.App.Log}
		s.App.Log.Info("using the Jinius account from the Account page", "base_url", src.BaseURL, "client_id", src.ClientID)
		s.userID, s.clientID, s.secret = userID, src.ClientID, entry.secret
	}
	return s.real
}

// Forget makes the next call look at the connections again (after connect or disconnect).
func (s *JiniusSwitch) Forget() {
	s.mu.Lock()
	s.checked = time.Time{}
	s.mu.Unlock()
}

func (s *JiniusSwitch) ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}

func (s *JiniusSwitch) Name() string {
	ctx, cancel := s.ctx()
	defer cancel()
	if s.current(ctx) != nil {
		return "jinius"
	}
	return s.Mock.Name()
}

func (s *JiniusSwitch) Deliver(ctx context.Context, inv jinius.Invoice) (jinius.Delivery, error) {
	if c := s.current(ctx); c != nil {
		return c.Deliver(ctx, inv)
	}
	return s.Mock.Deliver(ctx, inv)
}

func (s *JiniusSwitch) CreatePayment(ctx context.Context, id string) (jinius.Payment, error) {
	if c := s.current(ctx); c != nil {
		return c.CreatePayment(ctx, id)
	}
	return s.Mock.CreatePayment(ctx, id)
}

func (s *JiniusSwitch) GetPayment(ctx context.Context, id string) (jinius.Payment, error) {
	if c := s.current(ctx); c != nil {
		return c.GetPayment(ctx, id)
	}
	return s.Mock.GetPayment(ctx, id)
}

func (s *JiniusSwitch) InvoiceStatus(ctx context.Context, id string) (string, error) {
	if c := s.current(ctx); c != nil {
		return c.InvoiceStatus(ctx, id)
	}
	return s.Mock.InvoiceStatus(ctx, id)
}

func (s *JiniusSwitch) AcceptPayment(ctx context.Context, id string) error {
	if c := s.current(ctx); c != nil {
		return c.AcceptPayment(ctx, id)
	}
	return s.Mock.AcceptPayment(ctx, id)
}

func (s *JiniusSwitch) DeclinePayment(ctx context.Context, id string) error {
	if c := s.current(ctx); c != nil {
		return c.DeclinePayment(ctx, id)
	}
	return s.Mock.DeclinePayment(ctx, id)
}

func (s *JiniusSwitch) Self(ctx context.Context) (jinius.Party, error) {
	if c := s.current(ctx); c != nil {
		return c.Self(ctx)
	}
	return s.Mock.Self(ctx)
}

func (s *JiniusSwitch) LookupParty(ctx context.Context, ids jinius.Party) (jinius.Party, error) {
	if c := s.current(ctx); c != nil {
		return c.LookupParty(ctx, ids)
	}
	return s.Mock.LookupParty(ctx, ids)
}

func (a *App) forgetJiniusSwitch() {
	if s, ok := a.Deliverer.(*JiniusSwitch); ok {
		s.Forget()
	}
}

var _ jinius.Importer = (*JiniusSwitch)(nil)

// ListInvoices lists the invoices on the connected Jinius account; none with the mock.
func (s *JiniusSwitch) ListInvoices(ctx context.Context, direction string) ([]jinius.RemoteInvoice, error) {
	if c := s.current(ctx); c != nil {
		return c.ListInvoices(ctx, direction)
	}
	return nil, nil
}

var _ jinius.EmailFinder = (*JiniusSwitch)(nil)

// KnownEmails: the emails on the connected Jinius account; none with the mock.
func (s *JiniusSwitch) KnownEmails(ctx context.Context) ([]jinius.PartyEmail, error) {
	if c := s.current(ctx); c != nil {
		return c.KnownEmails(ctx)
	}
	return nil, nil
}

var _ jinius.ManualPayer = (*JiniusSwitch)(nil)

// MarkAsPaid tells the connected Jinius a received invoice was paid; nothing with the mock.
func (s *JiniusSwitch) MarkAsPaid(ctx context.Context, id string, amount int64, on time.Time, ref string) (string, error) {
	if c := s.current(ctx); c != nil {
		return c.MarkAsPaid(ctx, id, amount, on, ref)
	}
	return "", nil
}
