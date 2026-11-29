package app

import (
	"context"
	"sync"
	"time"

	"github.com/RostKostia/SKA/backend/internal/jinius"
)

// JiniusSwitch issues invoices with the Jinius account connected on the Account page (the most
// recently connected one), else with the keys in .env (Env), else the mock. Connecting another
// account switches to it without a restart.
type JiniusSwitch struct {
	App  *App
	Mock jinius.Mock
	Env  *jinius.HTTP // JINIUS_CLIENT_ID / JINIUS_CLIENT_SECRET; nil when unset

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
	err := s.App.DB.QueryRowContext(ctx, `SELECT user_id::text FROM jinius_connections
		ORDER BY (status = 'connected') DESC, connected_at DESC LIMIT 1`).Scan(&userID)
	if err != nil {
		s.real, s.userID = s.Env, ""
		return s.Env
	}
	entry, err := s.App.jiniusEntry(ctx, userID)
	if err != nil {
		s.App.Log.Warn("Jinius connection not usable, using the .env keys or the mock", "err", err)
		s.real, s.userID = s.Env, ""
		return s.Env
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

// Account is the client id of the Jinius account in use, "" with the mock.
func (s *JiniusSwitch) Account(ctx context.Context) string {
	if c := s.current(ctx); c != nil {
		return c.Tokens.ClientID
	}
	return ""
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

// jiniusAccount is the client id of the Jinius account in use ("" with the mock).
func (a *App) jiniusAccount(ctx context.Context) string {
	switch d := a.Deliverer.(type) {
	case *JiniusSwitch:
		return d.Account(ctx)
	case *jinius.HTTP:
		return d.Tokens.ClientID
	}
	return ""
}

// afterJiniusAccountChange loads the new account's company details and invoices, in the
// background, so the app shows the new account's data at once.
func (a *App) afterJiniusAccountChange(u User) {
	if !a.SyncOnAccountChange {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := a.SyncJiniusCompany(ctx); err != nil {
			a.Log.Warn("company details from the new Jinius account", "err", err)
		}
		if res, err := a.ImportFromJinius(ctx, u); err != nil {
			a.Log.Warn("import from the new Jinius account", "err", err)
		} else {
			a.Log.Info("imported from the new Jinius account", "imported", res.Imported, "existing", res.Existing, "errors", res.Errors)
		}
	}()
}
