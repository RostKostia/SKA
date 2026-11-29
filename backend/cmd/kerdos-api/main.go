// Command kerdos-api is the Kerdos backend prototype: a JSON API over the PostgreSQL schema
// in db/, with mock adapters (bank, Jinius, email, rule-based chat) so the demo runs without
// any keys. See backend/README.md.
package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/RostKostia/SKA/backend/internal/ai"
	"github.com/RostKostia/SKA/backend/internal/app"
	"github.com/RostKostia/SKA/backend/internal/boc"
	"github.com/RostKostia/SKA/backend/internal/config"
	"github.com/RostKostia/SKA/backend/internal/google"
	"github.com/RostKostia/SKA/backend/internal/httpapi"
	"github.com/RostKostia/SKA/backend/internal/jinius"
	"github.com/RostKostia/SKA/backend/internal/mail"
	"github.com/RostKostia/SKA/backend/internal/sealed"
	"github.com/RostKostia/SKA/backend/internal/sheets"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(log); err != nil {
		log.Error("kerdos-api stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg := config.Load()
	if cfg.AuthMode != "dev" && cfg.AuthMode != "accounts" {
		return errors.New(`KERDOS_AUTH must be "dev" or "accounts"`)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(10)
	if err := waitForDB(ctx, db, log); err != nil {
		return err
	}

	httpClient := &http.Client{Timeout: 20 * time.Second}
	a := &app.App{
		DB:        db,
		Log:       log,
		Parser:    ai.Rules{},
		Deliverer: jinius.Mock{PublicURL: cfg.PublicURL},
		Clock:     time.Now,
		Mailer:    mail.Log{Log: log},
		PublicURL: cfg.PublicURL,
		Demo:      cfg.Demo,
		SeedFile:  cfg.SeedFile,
		FeeBP:     cfg.FinancingFeeBP,
	}
	if cfg.AnthropicAPIKey != "" {
		a.Parser = &ai.Claude{APIKey: cfg.AnthropicAPIKey, Model: cfg.AnthropicModel, BaseURL: cfg.AnthropicBaseURL, HTTP: httpClient, Log: log}
	}
	a.JiniusURL, a.JiniusProductionURL = cfg.JiniusBaseURL, cfg.JiniusProductionURL
	a.JiniusSyncEvery = cfg.JiniusSyncInterval
	a.MockPayments = cfg.MockPayments
	a.SyncOnAccountChange = true
	if cfg.PayLinkURL != "off" {
		a.PayLinkURL = cfg.PayLinkURL
	}
	if cfg.JiniusMode != "mock" {
		// The Jinius account connected on the Account page (the latest one) comes first; the keys in
		// .env are the fallback; the mock when there is neither.
		var env *jinius.HTTP
		if cfg.JiniusClientID != "" && cfg.JiniusClientSecret != "" {
			base := cfg.JiniusBaseURL
			if base == "" {
				base = jinius.IntegrationURL
			}
			log.Info("Jinius keys in .env (used when no account is connected on the Account page)", "base_url", base, "client_id", cfg.JiniusClientID)
			env = &jinius.HTTP{
				Tokens:    &jinius.TokenSource{BaseURL: strings.TrimRight(base, "/"), ClientID: cfg.JiniusClientID, ClientSecret: cfg.JiniusClientSecret, HTTP: httpClient},
				PublicURL: cfg.PublicURL, HTTP: httpClient, Log: log,
				Issuer: jinius.Party{VATNumber: cfg.JiniusIssuerVAT, TaxID: cfg.JiniusIssuerTIC, RegNumber: cfg.JiniusIssuerReg},
			}
		} else if cfg.JiniusMode == "real" && cfg.TokenKey == "" {
			return errors.New("KERDOS_JINIUS=real needs JINIUS_CLIENT_ID and JINIUS_CLIENT_SECRET, or KERDOS_TOKEN_KEY and a Jinius account connected on the Account page")
		}
		a.Deliverer = &app.JiniusSwitch{App: a, Mock: jinius.Mock{PublicURL: cfg.PublicURL}, Env: env}
		// Invoices sent before accounts were told apart belong to the .env account.
		if cfg.JiniusClientID != "" {
			if _, err := db.ExecContext(ctx, `UPDATE invoices SET jinius_account = $1
				WHERE jinius_account IS NULL AND (provider = 'jinius' OR jinius_status IS NOT NULL)`, cfg.JiniusClientID); err != nil {
				log.Warn("tag earlier Jinius invoices", "err", err)
			}
		}
	}
	if cfg.SMTPHost != "" {
		a.Mailer = mail.SMTP{Host: cfg.SMTPHost, Port: cfg.SMTPPort, User: cfg.SMTPUser, Password: cfg.SMTPPassword, From: cfg.SMTPFrom}
	}
	if cfg.BankMode == "boc" {
		if cfg.BoCClientID == "" || cfg.BoCClientSecret == "" || cfg.BoCRedirectURI == "" {
			return errors.New("KERDOS_BANK=boc needs BOC_CLIENT_ID, BOC_CLIENT_SECRET and BOC_REDIRECT_URI")
		}
		a.BoC = &boc.Client{BaseURL: cfg.BoCBaseURL, ClientID: cfg.BoCClientID, ClientSecret: cfg.BoCClientSecret, RedirectURI: cfg.BoCRedirectURI, HTTP: httpClient}
	}
	if cfg.GoogleClientID != "" {
		if cfg.GoogleClientSecret == "" {
			return errors.New("GOOGLE_CLIENT_ID is set but GOOGLE_CLIENT_SECRET is not")
		}
		a.Google = &google.Client{ClientID: cfg.GoogleClientID, ClientSecret: cfg.GoogleClientSecret, RedirectURI: cfg.GoogleRedirectURI,
			AuthURL: cfg.GoogleAuthURL, TokenURL: cfg.GoogleTokenURL, HTTP: httpClient}
	}
	// Export to Google Sheets: needs Google (above) and a key to encrypt the stored Drive access.
	a.Sheets = &sheets.Client{HTTP: httpClient}
	if cfg.TokenKey != "" {
		if a.TokenBox, err = sealed.New(cfg.TokenKey); err != nil {
			return err
		}
	}
	// A Google sign-in may return to the frontend or to this server (the mockup).
	port := portOf(cfg.HTTPAddr)
	a.ReturnOrigins = []string{originOf(cfg.PublicURL), originOf(cfg.GoogleRedirectURI), "http://localhost" + port, "http://127.0.0.1" + port}
	parser := "rules"
	if cfg.AnthropicAPIKey != "" {
		parser = "claude (" + cfg.AnthropicModel + ")"
	}
	log.Info("kerdos-api starting", "addr", cfg.HTTPAddr, "bank", cfg.BankMode, "mailer", a.Mailer.Provider(), "jinius", a.Deliverer.Name(), "parser", parser, "demo", cfg.Demo, "auth", cfg.AuthMode, "google", a.Google != nil,
		"sheets", a.Google != nil && a.TokenBox != nil)

	mockupDir := ""
	if cfg.MockupDir != "off" {
		if st, err := os.Stat(cfg.MockupDir); err == nil && st.IsDir() {
			mockupDir = cfg.MockupDir
			log.Info("mockup on the API", "url", "http://localhost"+portOf(cfg.HTTPAddr)+"/mockup/")
		}
	}

	if a.Deliverer.Name() == "jinius" {
		// Our own company as Jinius knows it, for the invoice form. Not fatal: the worker retries.
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		if err := a.SyncJiniusCompany(cctx); err != nil {
			log.Warn("Jinius company details not loaded yet", "err", err)
		}
		cancel()
	}
	go a.Run(ctx, cfg.WorkerInterval)

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           (&httpapi.Server{App: a, Log: log, AuthMode: cfg.AuthMode, PublicURL: cfg.PublicURL, MockupDir: mockupDir}).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

// originOf turns "http://localhost:3000/x" into "http://localhost:3000".
func originOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// portOf turns ":8080" or "127.0.0.1:8080" into ":8080" for the log line.
func portOf(addr string) string {
	if i := strings.LastIndex(addr, ":"); i >= 0 {
		return addr[i:]
	}
	return ":" + addr
}

// waitForDB retries for up to 30 seconds, so `docker compose up` and the API can start together.
func waitForDB(ctx context.Context, db *sql.DB, log *slog.Logger) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := db.PingContext(pctx)
		cancel()
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return errors.New("database not reachable at KERDOS_DATABASE_URL: " + err.Error())
		}
		log.Info("waiting for the database", "err", err)
		time.Sleep(time.Second)
	}
}
