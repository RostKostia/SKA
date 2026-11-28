package jinius

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// IntegrationURL is Jinius's integration (test) environment.
const IntegrationURL = "https://api.integration.platform.cy"

// Error is how Jinius reports a failure: {StatusCode, Detail}, with several messages joined by " - ".
type Error struct {
	Status int
	Code   string // when Jinius gives one, e.g. "InvalidArgument"
	Detail string
}

func (e *Error) Error() string {
	return fmt.Sprintf("Jinius %d %s: %s", e.Status, e.Code, e.Detail)
}

// Messages are the individual messages of Detail.
func (e *Error) Messages() []string {
	var out []string
	for _, m := range strings.Split(e.Detail, " - ") {
		if m = strings.TrimSpace(m); m != "" {
			out = append(out, m)
		}
	}
	return out
}

// TokenSource gets Jinius access tokens with OAuth2 client credentials (POST /oauth/token), keeps the
// current one, and asks for a new one a minute before it expires. Jinius has no user login: a
// connected account is a client id and secret, and this is how they become a token.
type TokenSource struct {
	BaseURL      string
	ClientID     string
	ClientSecret string
	HTTP         *http.Client

	now       func() time.Time
	mu        sync.Mutex
	token     string
	expiresAt time.Time
}

const (
	defaultLifetime = 5 * time.Minute // when the answer has no expires_in
	refreshMargin   = time.Minute
)

// Token returns a valid access token, requesting a new one only when the current one is about to expire.
func (t *TokenSource) Token(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now
	if t.now != nil {
		now = t.now
	}
	if t.token != "" && now().Before(t.expiresAt.Add(-refreshMargin)) {
		return t.token, nil
	}
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {t.ClientID}, "client_secret": {t.ClientSecret}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(t.BaseURL, "/")+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := t.HTTP
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("could not reach Jinius: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", errorFrom(resp.StatusCode, body)
	}
	var ok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &ok); err != nil || ok.AccessToken == "" {
		return "", &Error{Status: resp.StatusCode, Detail: "Jinius answered without an access token"}
	}
	lifetime := defaultLifetime
	if ok.ExpiresIn > 0 {
		lifetime = time.Duration(ok.ExpiresIn) * time.Second
	}
	t.token, t.expiresAt = ok.AccessToken, now().Add(lifetime)
	return t.token, nil
}

func errorFrom(status int, body []byte) *Error {
	var e struct {
		StatusCode int    `json:"StatusCode"`
		Code       string `json:"Code"`
		Detail     string `json:"Detail"`
	}
	_ = json.Unmarshal(body, &e)
	if e.Detail == "" {
		e.Detail = http.StatusText(status)
	}
	return &Error{Status: status, Code: e.Code, Detail: e.Detail}
}
