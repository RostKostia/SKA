package google

// Google Drive access for the Sheets export. Separate from sign-in: an owner grants it once,
// when they first export. The scope is drive.file, so Kerdos can only see and change the files
// it created itself, not the rest of the owner's Drive.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const DriveFileScope = "https://www.googleapis.com/auth/drive.file"

// ErrInvalidGrant means the refresh token no longer works: the owner removed Kerdos's access in
// their Google account, or (while the Google project is in "Testing") it expired after 7 days.
var ErrInvalidGrant = errors.New("google: the Drive access was revoked or has expired")

// Tokens is what Google's token endpoint returns for Drive access.
type Tokens struct {
	AccessToken  string
	RefreshToken string // only on the first consent (prompt=consent makes Google send it again)
	ExpiresAt    time.Time
	Scopes       []string
	Email        string // the Google account, from the ID token (only on the code exchange)
}

func (t Tokens) Has(scope string) bool {
	for _, s := range t.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// DriveAuthURL is the Google consent page for Drive access. access_type=offline and
// prompt=consent make Google return a refresh token, so later exports need no browser.
func (c *Client) DriveAuthURL(state, codeChallenge, loginHint string) string {
	q := url.Values{
		"client_id":              {c.ClientID},
		"redirect_uri":           {c.RedirectURI},
		"response_type":          {"code"},
		"scope":                  {"openid email " + DriveFileScope},
		"state":                  {state},
		"code_challenge":         {codeChallenge},
		"code_challenge_method":  {"S256"},
		"access_type":            {"offline"},
		"prompt":                 {"consent"},
		"include_granted_scopes": {"true"},
	}
	if loginHint != "" {
		q.Set("login_hint", loginHint)
	}
	return c.authURL() + "?" + q.Encode()
}

// ExchangeTokens swaps the callback's code for Drive tokens and the Google account's email.
func (c *Client) ExchangeTokens(ctx context.Context, code, verifier string) (Tokens, error) {
	t, idToken, err := c.postToken(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {c.ClientID},
		"client_secret": {c.ClientSecret},
		"redirect_uri":  {c.RedirectURI},
		"code_verifier": {verifier},
	})
	if err != nil {
		return t, err
	}
	if idToken != "" {
		if id, err := c.parseIDToken(idToken, time.Now()); err == nil {
			t.Email = id.Email
		}
	}
	return t, nil
}

// Refresh gets a new access token. ErrInvalidGrant means the owner must connect again.
func (c *Client) Refresh(ctx context.Context, refreshToken string) (Tokens, error) {
	t, _, err := c.postToken(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {c.ClientID},
		"client_secret": {c.ClientSecret},
	})
	return t, err
}

func (c *Client) postToken(ctx context.Context, form url.Values) (Tokens, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL(), strings.NewReader(form.Encode()))
	if err != nil {
		return Tokens{}, "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	httpc := c.HTTP
	if httpc == nil {
		httpc = &http.Client{Timeout: 15 * time.Second}
	}
	res, err := httpc.Do(req)
	if err != nil {
		return Tokens{}, "", fmt.Errorf("google: token request: %w", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	var body struct {
		AccessToken      string `json:"access_token"`
		RefreshToken     string `json:"refresh_token"`
		ExpiresIn        int64  `json:"expires_in"`
		Scope            string `json:"scope"`
		IDToken          string `json:"id_token"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	_ = json.Unmarshal(raw, &body)
	if res.StatusCode != http.StatusOK || body.AccessToken == "" {
		switch {
		case body.Error == "invalid_grant":
			return Tokens{}, "", ErrInvalidGrant
		case body.Error != "":
			return Tokens{}, "", fmt.Errorf("google: token request: %s %s", body.Error, body.ErrorDescription)
		}
		return Tokens{}, "", fmt.Errorf("google: token request: HTTP %d", res.StatusCode)
	}
	if body.ExpiresIn <= 0 {
		body.ExpiresIn = 3600
	}
	return Tokens{
		AccessToken:  body.AccessToken,
		RefreshToken: body.RefreshToken,
		ExpiresAt:    time.Now().Add(time.Duration(body.ExpiresIn) * time.Second),
		Scopes:       strings.Fields(body.Scope),
	}, body.IDToken, nil
}
