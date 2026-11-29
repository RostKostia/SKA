// Package config reads the backend's settings from the environment. A .env file in the
// working directory or the repo root is loaded first; real environment variables win.
package config

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	HTTPAddr    string // KERDOS_HTTP_ADDR, default ":8080"
	DatabaseURL string // KERDOS_DATABASE_URL
	PublicURL   string // KERDOS_PUBLIC_URL: the frontend, used for pay links. Default http://localhost:3000
	Demo        bool   // KERDOS_DEMO=1 enables /api/demo/* (skip time, reset)
	SeedFile    string // KERDOS_SEED_FILE, default ../db/seed/sample.sql
	MockupDir   string // KERDOS_MOCKUP_DIR, default ../mockup: served at /mockup/ when the folder exists. "off" disables it
	AuthMode    string // KERDOS_AUTH: "dev" (default) signs every request in as the first admin; "accounts" needs sign-in

	WorkerInterval time.Duration // KERDOS_WORKER_INTERVAL, default 1m: reminder and email worker
	FinancingFeeBP int64         // KERDOS_MOCK_FINANCING_FEE_BP, default 150 (1.5%): sample fee on simulated offers

	AnthropicAPIKey  string // ANTHROPIC_API_KEY: empty means the rule-based parser
	AnthropicModel   string // ANTHROPIC_MODEL, default claude-haiku-5-5
	AnthropicBaseURL string // ANTHROPIC_BASE_URL, default https://api.anthropic.com

	SMTPHost     string // SMTP_HOST: empty means emails are logged, not sent
	SMTPPort     string // SMTP_PORT, default 587
	SMTPUser     string
	SMTPPassword string
	SMTPFrom     string

	BankMode        string // KERDOS_BANK: "mock" (default) or "boc"
	BoCBaseURL      string // BOC_BASE_URL
	BoCClientID     string // BOC_CLIENT_ID
	BoCClientSecret string // BOC_CLIENT_SECRET
	BoCRedirectURI  string // BOC_REDIRECT_URI: must point at GET /api/bank/callback

	GoogleClientID     string // GOOGLE_CLIENT_ID: empty means no "Continue with Google"
	GoogleClientSecret string // GOOGLE_CLIENT_SECRET
	GoogleRedirectURI  string // GOOGLE_REDIRECT_URI, default http://localhost:8080/api/auth/google/callback
	GoogleAuthURL      string // GOOGLE_AUTH_URL: only for tests against a fake Google
	GoogleTokenURL     string // GOOGLE_TOKEN_URL: only for tests against a fake Google

	JiniusBaseURL       string // JINIUS_BASE_URL: the integration environment, default https://api.integration.platform.cy
	JiniusProductionURL string // JINIUS_PRODUCTION_URL: the production API address. Not published in the integration guide, so empty means production cannot be chosen
	// The company's own Jinius account, for issuing e-invoices (Kerdos → Jinius). With both set the
	// real Jinius is used unless KERDOS_JINIUS=mock.
	JiniusMode         string        // KERDOS_JINIUS: real or mock; empty means real when the client id and secret are set
	JiniusClientID     string        // JINIUS_CLIENT_ID (Jinius → Settings → Developer)
	JiniusClientSecret string        // JINIUS_CLIENT_SECRET
	JiniusIssuerVAT    string        // JINIUS_ISSUER_VAT: only if Jinius doesn't say who the account belongs to
	JiniusIssuerTIC    string        // JINIUS_ISSUER_TIC
	JiniusIssuerReg    string        // JINIUS_ISSUER_REG
	JiniusSyncInterval time.Duration // KERDOS_JINIUS_SYNC_INTERVAL: push unsent invoices and pull statuses, default 15m
	PayLinkURL         string        // KERDOS_PAY_LINK_URL: how pay links look in emails, default https://pay.kerdos.cy; "off" uses KERDOS_PUBLIC_URL
	MockPayments       bool          // KERDOS_MOCK_PAYMENTS: TEMPORARY "Pay now" on every invoice with made-up results, default 1
	TokenKey           string        // KERDOS_TOKEN_KEY: 32 random bytes in base64, encrypts stored Google tokens and Jinius client secrets. Empty: no Sheets export and no Jinius connection
}

func Load() Config {
	for _, f := range []string{".env", "../.env"} {
		loadDotEnv(f)
	}
	return Config{
		HTTPAddr:         get("KERDOS_HTTP_ADDR", ":8080"),
		DatabaseURL:      get("KERDOS_DATABASE_URL", "postgres://kerdos:kerdos@127.0.0.1:5432/kerdos?sslmode=disable"),
		PublicURL:        strings.TrimRight(get("KERDOS_PUBLIC_URL", "http://localhost:3000"), "/"),
		Demo:             get("KERDOS_DEMO", "1") == "1",
		SeedFile:         get("KERDOS_SEED_FILE", "../db/seed/sample.sql"),
		MockupDir:        get("KERDOS_MOCKUP_DIR", "../mockup"),
		AuthMode:         get("KERDOS_AUTH", "dev"),
		WorkerInterval:   duration("KERDOS_WORKER_INTERVAL", time.Minute),
		FinancingFeeBP:   int64(number("KERDOS_MOCK_FINANCING_FEE_BP", 150)),
		AnthropicAPIKey:  get("ANTHROPIC_API_KEY", ""),
		AnthropicModel:   get("ANTHROPIC_MODEL", "claude-haiku-5-5"),
		AnthropicBaseURL: strings.TrimRight(get("ANTHROPIC_BASE_URL", "https://api.anthropic.com"), "/"),
		SMTPHost:         get("SMTP_HOST", ""),
		SMTPPort:         get("SMTP_PORT", "587"),
		SMTPUser:         get("SMTP_USER", ""),
		SMTPPassword:     get("SMTP_PASSWORD", ""),
		SMTPFrom:         get("SMTP_FROM", ""),
		BankMode:         get("KERDOS_BANK", "mock"),
		BoCBaseURL:       strings.TrimRight(get("BOC_BASE_URL", "https://sandbox-apis.bankofcyprus.com/df-boc-org-sb/sb/psd2"), "/"),
		BoCClientID:      get("BOC_CLIENT_ID", ""),
		BoCClientSecret:  get("BOC_CLIENT_SECRET", ""),
		BoCRedirectURI:   get("BOC_REDIRECT_URI", ""),

		GoogleClientID:     get("GOOGLE_CLIENT_ID", ""),
		GoogleClientSecret: get("GOOGLE_CLIENT_SECRET", ""),
		GoogleRedirectURI:  get("GOOGLE_REDIRECT_URI", "http://localhost:8080/api/auth/google/callback"),
		GoogleAuthURL:      get("GOOGLE_AUTH_URL", ""),
		GoogleTokenURL:     get("GOOGLE_TOKEN_URL", ""),

		JiniusBaseURL:       get("JINIUS_BASE_URL", ""),
		JiniusProductionURL: get("JINIUS_PRODUCTION_URL", ""),
		JiniusMode:          strings.ToLower(get("KERDOS_JINIUS", "")),
		JiniusClientID:      strings.TrimSpace(get("JINIUS_CLIENT_ID", "")),
		JiniusClientSecret:  strings.TrimSpace(get("JINIUS_CLIENT_SECRET", "")),
		JiniusIssuerVAT:     strings.TrimSpace(get("JINIUS_ISSUER_VAT", "")),
		JiniusIssuerTIC:     strings.TrimSpace(get("JINIUS_ISSUER_TIC", "")),
		JiniusIssuerReg:     strings.TrimSpace(get("JINIUS_ISSUER_REG", "")),
		JiniusSyncInterval:  duration("KERDOS_JINIUS_SYNC_INTERVAL", 15*time.Minute),
		MockPayments:        get("KERDOS_MOCK_PAYMENTS", "1") == "1",
		PayLinkURL:          strings.TrimRight(get("KERDOS_PAY_LINK_URL", "https://pay.kerdos.cy"), "/"),
		TokenKey:            get("KERDOS_TOKEN_KEY", ""),
	}
}

func get(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func number(key string, def int) int {
	if n, err := strconv.Atoi(get(key, "")); err == nil {
		return n
	}
	return def
}

func duration(key string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(get(key, "")); err == nil && d > 0 {
		return d
	}
	return def
}

// loadDotEnv sets KEY=VALUE lines from path that are not already set. Missing files are ignored.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(strings.TrimPrefix(k, "export "))
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if _, exists := os.LookupEnv(k); !exists {
			os.Setenv(k, v)
		}
	}
}
