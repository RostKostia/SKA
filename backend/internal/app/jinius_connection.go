package app

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/RostKostia/SKA/backend/internal/jinius"
)

// Connecting a Jinius account. Jinius has no user login: an account is an OAuth2 client id and
// secret, and "connecting" means checking them with a token request. The secret is stored encrypted
// (TokenBox, key from KERDOS_TOKEN_KEY) and is never sent back to the browser, logged or audited.

func jiniusAD(userID string) []byte { return []byte("jinius_connections:" + userID) }

// JiniusStatus is what the profile page shows. It has no secret, only a mask.
type JiniusStatus struct {
	Connected     bool       `json:"connected"`
	Environment   string     `json:"environment,omitempty"`
	ClientID      string     `json:"client_id,omitempty"`
	SecretMask    string     `json:"secret_mask,omitempty"`
	Status        string     `json:"status,omitempty"` // connected or failed
	LastError     string     `json:"last_error,omitempty"`
	ConnectedAt   *time.Time `json:"connected_at,omitempty"`
	LastCheckedAt *time.Time `json:"last_checked_at,omitempty"`
	// TODO(jinius-fields): the legal entity this account belongs to. The integration reference lists
	// GET /v3/legalEntities but not how to ask for "my own" entity or the field that names it.
	LegalEntity string `json:"legal_entity,omitempty"`
	// Ready says whether this server can connect accounts at all, and Production whether it can use production.
	Ready      bool `json:"ready"`
	Production bool `json:"production"`
}

const secretMask = "••••••••"

type tokenEntry struct {
	source *jinius.TokenSource
	secret string // what the source was built with, to notice a changed secret
}

func (a *App) jiniusBase(environment string) (string, error) {
	switch environment {
	case "integration":
		if a.JiniusURL != "" {
			return a.JiniusURL, nil
		}
		return jinius.IntegrationURL, nil
	case "production":
		if a.JiniusProductionURL == "" {
			return "", conflict("production_unavailable", "The production Jinius address is not set on this server (JINIUS_PRODUCTION_URL), so only the integration environment can be used.")
		}
		return a.JiniusProductionURL, nil
	}
	return "", badRequest("bad_environment", "environment must be integration or production")
}

// ConnectJinius checks the client id and secret with a token request, and only if Jinius accepts
// them stores them (the secret encrypted) for the user.
func (a *App) ConnectJinius(ctx context.Context, u User, environment, clientID, clientSecret string) (JiniusStatus, error) {
	clientID = strings.TrimSpace(clientID)
	if clientID == "" || len(clientID) > 200 || clientSecret == "" || len(clientSecret) > 500 {
		return JiniusStatus{}, badRequest("bad_credentials", "enter both the client id and the client secret")
	}
	base, err := a.jiniusBase(environment)
	if err != nil {
		return JiniusStatus{}, err
	}
	if a.TokenBox == nil {
		return JiniusStatus{}, &Error{Status: http.StatusServiceUnavailable, Code: "secret_key_missing",
			Message: "This server has no KERDOS_TOKEN_KEY, so it cannot store a Jinius secret safely."}
	}
	source := &jinius.TokenSource{BaseURL: base, ClientID: clientID, ClientSecret: clientSecret}
	if _, err := source.Token(ctx); err != nil {
		var je *jinius.Error
		if errors.As(err, &je) {
			return JiniusStatus{}, badRequest("jinius_rejected", "Jinius did not accept these credentials: "+je.Detail+".")
		}
		return JiniusStatus{}, &Error{Status: http.StatusBadGateway, Code: "jinius_unreachable", Message: "Could not reach Jinius. Try again in a moment."}
	}
	secretEnc, err := a.TokenBox.Seal([]byte(clientSecret), jiniusAD(u.ID))
	if err != nil {
		return JiniusStatus{}, err
	}
	_, err = a.DB.ExecContext(ctx, `INSERT INTO jinius_connections (user_id, environment, client_id, client_secret_enc, status, last_error, connected_at, last_checked_at)
		VALUES ($1, $2, $3, $4, 'connected', NULL, now(), now())
		ON CONFLICT (user_id) DO UPDATE SET environment = EXCLUDED.environment, client_id = EXCLUDED.client_id,
			client_secret_enc = EXCLUDED.client_secret_enc, status = 'connected', last_error = NULL, connected_at = now(), last_checked_at = now()`,
		u.ID, environment, clientID, secretEnc)
	if err != nil {
		return JiniusStatus{}, err
	}
	a.jiniusTokens.Store(u.ID, &tokenEntry{source: source, secret: clientSecret})
	a.forgetJiniusSwitch()
	a.afterJiniusAccountChange(u)
	a.audit(ctx, a.DB, u.ID, "jinius.connected", "user", u.ID, map[string]any{"environment": environment, "client_id": clientID})
	return a.JiniusConnection(ctx, u.ID)
}

// JiniusConnection is the user's connection, with the secret masked.
func (a *App) JiniusConnection(ctx context.Context, userID string) (JiniusStatus, error) {
	st := JiniusStatus{Ready: a.TokenBox != nil, Production: a.JiniusProductionURL != ""}
	var lastErr sql.NullString
	var checked sql.NullTime
	var connected time.Time
	err := a.DB.QueryRowContext(ctx, `SELECT environment, client_id, status, last_error, connected_at, last_checked_at
		FROM jinius_connections WHERE user_id = $1`, userID).Scan(&st.Environment, &st.ClientID, &st.Status, &lastErr, &connected, &checked)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st.Connected, st.SecretMask, st.LastError, st.ConnectedAt, st.LastCheckedAt = true, secretMask, lastErr.String, &connected, timePtr(checked)
	return st, nil
}

// DisconnectJinius forgets the user's credentials.
func (a *App) DisconnectJinius(ctx context.Context, u User) error {
	if _, err := a.DB.ExecContext(ctx, `DELETE FROM jinius_connections WHERE user_id = $1`, u.ID); err != nil {
		return err
	}
	a.jiniusTokens.Delete(u.ID)
	a.forgetJiniusSwitch()
	a.afterJiniusAccountChange(u)
	a.audit(ctx, a.DB, u.ID, "jinius.disconnected", "user", u.ID, nil)
	return nil
}

// JiniusToken returns a valid Jinius access token for a connected user, from the cache or, after a
// restart, by decrypting their stored secret. The user never enters their credentials again.
func (a *App) JiniusToken(ctx context.Context, userID string) (string, error) {
	entry, err := a.jiniusEntry(ctx, userID)
	if err != nil {
		return "", err
	}
	return a.freshToken(ctx, userID, entry)
}

// jiniusEntry is the user's token source, from the cache or rebuilt from the stored secret.
func (a *App) jiniusEntry(ctx context.Context, userID string) (*tokenEntry, error) {
	if v, ok := a.jiniusTokens.Load(userID); ok {
		return v.(*tokenEntry), nil
	}
	var environment, clientID string
	var secretEnc []byte
	err := a.DB.QueryRowContext(ctx, `SELECT environment, client_id, client_secret_enc FROM jinius_connections WHERE user_id = $1`, userID).
		Scan(&environment, &clientID, &secretEnc)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, conflict("jinius_not_connected", "Connect your Jinius account on the Account page first.")
	}
	if err != nil {
		return nil, err
	}
	var secret string
	if a.TokenBox != nil {
		plain, openErr := a.TokenBox.Open(secretEnc, jiniusAD(userID))
		secret, err = string(plain), openErr
	} else {
		err = errors.New("no token key")
	}
	if err != nil {
		return nil, &Error{Status: http.StatusServiceUnavailable, Code: "secret_key_missing", Message: "The stored Jinius secret cannot be opened with this server's KERDOS_TOKEN_KEY."}
	}
	base, err := a.jiniusBase(environment)
	if err != nil {
		return nil, err
	}
	entry := &tokenEntry{source: &jinius.TokenSource{BaseURL: base, ClientID: clientID, ClientSecret: secret}, secret: secret}
	a.jiniusTokens.Store(userID, entry)
	return entry, nil
}

// freshToken asks the entry's source and records on the connection whether Jinius still accepts it.
func (a *App) freshToken(ctx context.Context, userID string, e *tokenEntry) (string, error) {
	token, err := e.source.Token(ctx)
	if err != nil {
		var je *jinius.Error
		if errors.As(err, &je) {
			_, _ = a.DB.ExecContext(ctx, `UPDATE jinius_connections SET status = 'failed', last_error = $2, last_checked_at = now() WHERE user_id = $1`, userID, je.Detail)
		}
		return "", err
	}
	_, _ = a.DB.ExecContext(ctx, `UPDATE jinius_connections SET status = 'connected', last_error = NULL, last_checked_at = now() WHERE user_id = $1`, userID)
	return token, nil
}
