package google

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestDriveAuthURL(t *testing.T) {
	c := &Client{ClientID: "id", RedirectURI: "http://api/cb"}
	u, err := url.Parse(c.DriveAuthURL("state-1", "challenge-1", "anna@example.com"))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	want := map[string]string{"scope": "openid email " + DriveFileScope, "access_type": "offline", "prompt": "consent",
		"include_granted_scopes": "true", "state": "state-1", "code_challenge": "challenge-1", "code_challenge_method": "S256",
		"login_hint": "anna@example.com", "redirect_uri": "http://api/cb", "response_type": "code"}
	for k, v := range want {
		if q.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, q.Get(k), v)
		}
	}
}

func TestRefresh(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.PostForm.Get("refresh_token") {
		case "good":
			_, _ = w.Write([]byte(`{"access_token":"new","expires_in":3599,"scope":"` + DriveFileScope + `","token_type":"Bearer"}`))
		case "revoked":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	c := &Client{ClientID: "id", ClientSecret: "s", TokenURL: srv.URL}
	tok, err := c.Refresh(context.Background(), "good")
	if err != nil || tok.AccessToken != "new" || !tok.Has(DriveFileScope) || tok.RefreshToken != "" || tok.ExpiresAt.IsZero() {
		t.Errorf("good refresh: %+v %v", tok, err)
	}
	if _, err := c.Refresh(context.Background(), "revoked"); !errors.Is(err, ErrInvalidGrant) {
		t.Errorf("revoked refresh: %v", err)
	}
	if _, err := c.Refresh(context.Background(), "broken"); err == nil || errors.Is(err, ErrInvalidGrant) || !strings.Contains(err.Error(), "500") {
		t.Errorf("server error: %v", err)
	}
}
