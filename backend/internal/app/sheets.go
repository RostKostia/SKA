package app

// Export to Google Sheets. An owner connects Google Drive once (scope drive.file: Kerdos only
// ever sees the files it created). Then each export rewrites the Kerdos tabs of that owner's
// one spreadsheet with the books as they are now (see sheets_tabs.go). The refresh token is kept
// encrypted (package sealed); access tokens are refreshed when they run out.

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/RostKostia/SKA/backend/internal/google"
	"github.com/RostKostia/SKA/backend/internal/sealed"
	"github.com/RostKostia/SKA/backend/internal/sheets"
)

var (
	errDriveNotConnected = conflict("google_drive_not_connected",
		"Connect your Google Drive first, so Kerdos can create the spreadsheet there.")
	errDriveExpired = conflict("google_drive_not_connected",
		"Kerdos's access to your Google Drive expired or was removed in your Google account. Connect Google Drive again.")
	errDriveKeyChanged = conflict("google_drive_not_connected",
		"KERDOS_TOKEN_KEY changed, so Kerdos can't read the saved Google access. Connect Google Drive again.")
	errExportRunning = conflict("export_running", "An export to Google Sheets is already running. Try again in a moment.")
	errDriveFailed   = &Error{Code: "google_drive_failed", Message: "Connecting Google Drive didn't work. Try again."}
)

// One export at a time: a double click must not create two spreadsheets.
var exportMu sync.Mutex

// sheetsReady says what's missing on the server, if anything.
func (a *App) sheetsReady() error {
	switch {
	case a.Google == nil:
		return conflict("sheets_off", "Google isn't set up on this server: set GOOGLE_CLIENT_ID and GOOGLE_CLIENT_SECRET.")
	case a.TokenBox == nil:
		return conflict("sheets_off", "Saving Google access isn't set up on this server: set KERDOS_TOKEN_KEY (openssl rand -base64 32).")
	case a.Sheets == nil:
		return conflict("sheets_off", "The Google Sheets client isn't set up on this server.")
	}
	return nil
}

// tokenAD binds a sealed token to its user and kind, so it can't be moved to another row.
func tokenAD(userID, kind string) []byte { return []byte("google_tokens:" + userID + ":" + kind) }

// ---------------------------------------------------------------- connecting Drive

// ConnectDrive starts the Google consent for Drive access and returns the page to send the
// browser to. Google comes back to the same callback as sign-in, which then redirects to
// returnTo with ?google=drive_connected (or ?auth_error=…).
func (a *App) ConnectDrive(ctx context.Context, u User, returnTo string) (string, error) {
	if err := a.sheetsReady(); err != nil {
		return "", err
	}
	return a.GoogleStart(ctx, "sheets", u.ID, "", returnTo)
}

// driveLoginHint pre-fills the Google account: the one already connected, else the one used
// to sign in, else the Kerdos email.
func (a *App) driveLoginHint(ctx context.Context, userID string) string {
	var hint string
	_ = a.DB.QueryRowContext(ctx, `SELECT coalesce((SELECT account_email FROM google_tokens WHERE user_id = u.id), u.google_email, u.email)
		FROM users u WHERE u.id = $1`, userID).Scan(&hint)
	return hint
}

// finishDriveConnect is the callback's work for purpose "sheets": swap the code for tokens and
// store them encrypted.
func (a *App) finishDriveConnect(ctx context.Context, userID, code, verifier string) error {
	if err := a.sheetsReady(); err != nil {
		return err
	}
	t, err := a.Google.ExchangeTokens(ctx, code, verifier)
	if err != nil {
		a.Log.Error("google drive connect", "err", err)
		return errDriveFailed
	}
	if !t.Has(google.DriveFileScope) {
		return &Error{http.StatusForbidden, "drive_not_granted",
			"Kerdos needs permission to create files in your Google Drive. Connect again and tick the Google Drive box."}
	}
	accessEnc, err := a.TokenBox.Seal([]byte(t.AccessToken), tokenAD(userID, "access"))
	if err != nil {
		return err
	}
	var refreshEnc []byte
	if t.RefreshToken != "" {
		if refreshEnc, err = a.TokenBox.Seal([]byte(t.RefreshToken), tokenAD(userID, "refresh")); err != nil {
			return err
		}
	} else {
		// Google sends a refresh token only with a fresh consent. Keep the one already stored,
		// if it still opens with this key.
		var old []byte
		var version int16
		err := a.DB.QueryRowContext(ctx, `SELECT refresh_token_enc, key_version FROM google_tokens WHERE user_id = $1`, userID).Scan(&old, &version)
		if err == nil && version == sealed.Version {
			if _, openErr := a.TokenBox.Open(old, tokenAD(userID, "refresh")); openErr == nil {
				refreshEnc = old
			}
		}
		if refreshEnc == nil {
			a.Log.Error("google drive connect: no refresh token in the reply")
			return &Error{Code: "google_drive_failed", Message: "Google didn't give Kerdos lasting access. Remove Kerdos at myaccount.google.com/permissions, then connect again."}
		}
	}
	_, err = a.DB.ExecContext(ctx, `INSERT INTO google_tokens (user_id, refresh_token_enc, access_token_enc, access_expires_at, scopes, key_version, account_email, updated_at, revoked_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now(), NULL)
		ON CONFLICT (user_id) DO UPDATE SET refresh_token_enc = EXCLUDED.refresh_token_enc, access_token_enc = EXCLUDED.access_token_enc,
			access_expires_at = EXCLUDED.access_expires_at, scopes = EXCLUDED.scopes, key_version = EXCLUDED.key_version,
			account_email = EXCLUDED.account_email, updated_at = now(), revoked_at = NULL`,
		userID, refreshEnc, accessEnc, t.ExpiresAt, t.Scopes, sealed.Version, nullable(t.Email))
	if err != nil {
		return err
	}
	a.audit(ctx, a.DB, userID, "sheets.drive_connected", "user", userID, map[string]any{"google_email": t.Email})
	return nil
}

// DisconnectDrive forgets the stored Google access. The spreadsheet stays in the owner's Drive;
// connecting the same Google account again finds it.
func (a *App) DisconnectDrive(ctx context.Context, u User) error {
	if _, err := a.DB.ExecContext(ctx, `DELETE FROM google_tokens WHERE user_id = $1`, u.ID); err != nil {
		return err
	}
	a.audit(ctx, a.DB, u.ID, "sheets.drive_disconnected", "user", u.ID, nil)
	return nil
}

// driveToken returns a working access token, refreshing it when it has (nearly) run out.
func (a *App) driveToken(ctx context.Context, userID string) (token, email string, err error) {
	var refreshEnc, accessEnc []byte
	var expires sql.NullTime
	var hasDrive bool
	var version int16
	var account sql.NullString
	var revoked bool
	err = a.DB.QueryRowContext(ctx, `SELECT refresh_token_enc, access_token_enc, access_expires_at, $2 = ANY (scopes), key_version, account_email,
		revoked_at IS NOT NULL FROM google_tokens WHERE user_id = $1`, userID, google.DriveFileScope).
		Scan(&refreshEnc, &accessEnc, &expires, &hasDrive, &version, &account, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", errDriveNotConnected
	}
	if err != nil {
		return "", "", err
	}
	email = account.String
	if revoked {
		return "", email, errDriveExpired
	}
	if !hasDrive {
		return "", email, errDriveNotConnected
	}
	// Access sealed under another key can never be opened again: count it as disconnected, so the
	// account page offers "Connect Google Drive" instead of showing it as connected.
	keyChanged := func() (string, string, error) {
		_, _ = a.DB.ExecContext(ctx, `UPDATE google_tokens SET revoked_at = now(), access_token_enc = NULL WHERE user_id = $1`, userID)
		return "", email, errDriveKeyChanged
	}
	if version != sealed.Version {
		return keyChanged()
	}
	if accessEnc != nil && expires.Valid && time.Until(expires.Time) > time.Minute {
		if plain, err := a.TokenBox.Open(accessEnc, tokenAD(userID, "access")); err == nil {
			return string(plain), email, nil
		}
	}
	refresh, err := a.TokenBox.Open(refreshEnc, tokenAD(userID, "refresh"))
	if err != nil {
		return keyChanged()
	}
	t, err := a.Google.Refresh(ctx, string(refresh))
	if errors.Is(err, google.ErrInvalidGrant) {
		_, _ = a.DB.ExecContext(ctx, `UPDATE google_tokens SET revoked_at = now(), access_token_enc = NULL WHERE user_id = $1`, userID)
		return "", email, errDriveExpired
	}
	if err != nil {
		a.Log.Error("google token refresh", "err", err)
		return "", email, errGoogleUnreachable
	}
	newAccess, err := a.TokenBox.Seal([]byte(t.AccessToken), tokenAD(userID, "access"))
	if err != nil {
		return "", email, err
	}
	newRefresh := refreshEnc
	if t.RefreshToken != "" { // Google may rotate it
		if newRefresh, err = a.TokenBox.Seal([]byte(t.RefreshToken), tokenAD(userID, "refresh")); err != nil {
			return "", email, err
		}
	}
	// A refresh reply lists the scopes granted; keep the stored ones if it doesn't.
	_, err = a.DB.ExecContext(ctx, `UPDATE google_tokens SET access_token_enc = $2, access_expires_at = $3, refresh_token_enc = $4,
		scopes = CASE WHEN cardinality($5::text[]) > 0 THEN $5::text[] ELSE scopes END, updated_at = now()
		WHERE user_id = $1`, userID, newAccess, t.ExpiresAt, newRefresh, t.Scopes)
	return t.AccessToken, email, err
}

var errGoogleUnreachable = &Error{http.StatusBadGateway, "google_unreachable", "Kerdos couldn't reach Google. Check the internet connection and try again."}

// googleError turns a failure from the Sheets or Drive API into something the owner can act on.
// Google's own message is kept: for an API that isn't turned on, it says where to turn it on.
func googleError(err error) error {
	var apiErr *sheets.APIError
	if errors.As(err, &apiErr) {
		return &Error{http.StatusBadGateway, "google_failed", "Google Sheets refused the export: " + apiErr.Message}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return errGoogleUnreachable
	}
	var appErr *Error
	if errors.As(err, &appErr) {
		return err
	}
	return errGoogleUnreachable
}

// ---------------------------------------------------------------- status and export

type SheetsStatus struct {
	Available      bool       `json:"available"`         // the server has Google and KERDOS_TOKEN_KEY set up
	Problem        string     `json:"problem,omitempty"` // what's missing on the server, when not available
	Connected      bool       `json:"connected"`         // this user's Drive access is stored and not revoked
	GoogleEmail    string     `json:"google_email,omitempty"`
	SpreadsheetURL string     `json:"spreadsheet_url,omitempty"`
	LastExportedAt *time.Time `json:"last_exported_at,omitempty"`
}

func (a *App) SheetsStatus(ctx context.Context, u User) (SheetsStatus, error) {
	st := SheetsStatus{Available: true}
	if err := a.sheetsReady(); err != nil {
		st.Available, st.Problem = false, err.(*Error).Message
	}
	var email, url sql.NullString
	var connected sql.NullBool
	var last sql.NullTime
	err := a.DB.QueryRowContext(ctx, `SELECT
			(SELECT revoked_at IS NULL AND $2 = ANY (scopes) FROM google_tokens WHERE user_id = $1),
			(SELECT account_email FROM google_tokens WHERE user_id = $1),
			(SELECT spreadsheet_url FROM sheet_exports WHERE user_id = $1),
			(SELECT last_exported_at FROM sheet_exports WHERE user_id = $1)`, u.ID, google.DriveFileScope).
		Scan(&connected, &email, &url, &last)
	if err != nil {
		return st, err
	}
	st.Connected = connected.Valid && connected.Bool
	st.GoogleEmail, st.SpreadsheetURL, st.LastExportedAt = email.String, url.String, timePtr(last)
	return st, nil
}

type SheetsTab struct {
	Title string `json:"title"`
	Rows  int    `json:"rows"`
}

type SheetsExport struct {
	SpreadsheetID string      `json:"spreadsheet_id"`
	URL           string      `json:"url"`
	Created       bool        `json:"created"` // a new spreadsheet (first export, or the old one was deleted)
	GoogleEmail   string      `json:"google_email,omitempty"`
	ExportedAt    time.Time   `json:"exported_at"`
	AsOf          Date        `json:"as_of"` // the business date the numbers describe (demo clock included)
	Tabs          []SheetsTab `json:"tabs"`
}

// ExportSheets writes the books into the user's spreadsheet, creating it on the first export.
func (a *App) ExportSheets(ctx context.Context, u User) (SheetsExport, error) {
	var out SheetsExport
	if err := a.sheetsReady(); err != nil {
		return out, err
	}
	if !exportMu.TryLock() {
		return out, errExportRunning
	}
	defer exportMu.Unlock()

	token, email, err := a.driveToken(ctx, u.ID)
	if err != nil {
		return out, err
	}
	book, err := a.buildBook(ctx, u, email)
	if err != nil {
		return out, err
	}
	var prevID string
	err = a.DB.QueryRowContext(ctx, `SELECT spreadsheet_id FROM sheet_exports WHERE user_id = $1`, u.ID).Scan(&prevID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}

	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	doc, err := a.Sheets.Export(ctx, token, prevID, book.Title, "en_GB", book.TimeZone, book.Tabs)
	if errors.Is(err, sheets.ErrUnauthorized) && !doc.Created {
		// The access token stopped working before its time (revoked, or the clock is off):
		// refresh once and try again.
		_, _ = a.DB.ExecContext(ctx, `UPDATE google_tokens SET access_expires_at = now() WHERE user_id = $1`, u.ID)
		if token, email, err = a.driveToken(ctx, u.ID); err != nil {
			return out, err
		}
		doc, err = a.Sheets.Export(ctx, token, prevID, book.Title, "en_GB", book.TimeZone, book.Tabs)
	}
	// Remember a new spreadsheet even if filling it failed, so the next try fills the same one.
	if doc.ID != "" && (err == nil || doc.Created) {
		if _, dbErr := a.DB.ExecContext(ctx, `INSERT INTO sheet_exports (user_id, spreadsheet_id, spreadsheet_url, last_exported_at)
			VALUES ($1, $2, $3, CASE WHEN $4::boolean THEN now() END)
			ON CONFLICT (user_id) DO UPDATE SET spreadsheet_id = EXCLUDED.spreadsheet_id, spreadsheet_url = EXCLUDED.spreadsheet_url,
				last_exported_at = CASE WHEN $4::boolean THEN now()
					WHEN sheet_exports.spreadsheet_id = EXCLUDED.spreadsheet_id THEN sheet_exports.last_exported_at END,
				created_at = CASE WHEN sheet_exports.spreadsheet_id = EXCLUDED.spreadsheet_id THEN sheet_exports.created_at ELSE now() END`,
			u.ID, doc.ID, doc.URL, err == nil); dbErr != nil && err == nil {
			return out, dbErr
		}
	}
	if errors.Is(err, sheets.ErrUnauthorized) {
		_, _ = a.DB.ExecContext(ctx, `UPDATE google_tokens SET revoked_at = now(), access_token_enc = NULL WHERE user_id = $1`, u.ID)
		return out, errDriveExpired
	}
	if err != nil {
		a.Log.Error("sheets export", "err", err)
		return out, googleError(err)
	}

	out = SheetsExport{SpreadsheetID: doc.ID, URL: doc.URL, Created: doc.Created, GoogleEmail: email,
		ExportedAt: book.ExportedAt, AsOf: Date{book.AsOf}, Tabs: []SheetsTab{}}
	for _, t := range book.Tabs {
		out.Tabs = append(out.Tabs, SheetsTab{Title: t.Title, Rows: len(t.Rows)})
	}
	a.audit(ctx, a.DB, u.ID, "sheets.exported", "spreadsheet", doc.ID, map[string]any{"created": doc.Created, "tabs": len(out.Tabs), "as_of": out.AsOf})
	return out, nil
}
