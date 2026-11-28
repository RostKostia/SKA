package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/RostKostia/SKA/backend/internal/jinius"
	"github.com/RostKostia/SKA/backend/internal/sealed"
)

const testSecret = "s3cr3t-DO-NOT-LEAK-0123456789"

// fakeJiniusAPI answers the token endpoint for one client id and secret, and counts the requests.
type fakeJiniusAPI struct {
	requests atomic.Int32
	srv      *httptest.Server
}

func newFakeJinius(t *testing.T, clientID, secret string) *fakeJiniusAPI {
	t.Helper()
	f := &fakeJiniusAPI{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests.Add(1)
		_ = r.ParseForm()
		if r.URL.Path != "/oauth/token" || r.PostForm.Get("client_id") != clientID || r.PostForm.Get("client_secret") != secret {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"StatusCode": 401, "Detail": "Invalid client - Wrong id or secret"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-for-" + clientID, "expires_in": 3600})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func connectedApp(t *testing.T) (*App, *sql.DB, *fakeJiniusAPI, User) {
	t.Helper()
	a, db := testApp(t, jinius.Mock{})
	a.TokenBox = testBox(t, 9)
	f := newFakeJinius(t, "client-1", testSecret)
	a.JiniusURL = f.srv.URL
	if _, err := db.Exec(`DELETE FROM jinius_connections`); err != nil {
		t.Fatal(err)
	}
	return a, db, f, User{ID: ownerID(t, db)}
}

func TestConnectingChecksTheCredentialsWithATokenAndKeepsTheSecretEncrypted(t *testing.T) {
	a, db, f, u := connectedApp(t)
	ctx := context.Background()

	st, err := a.ConnectJinius(ctx, u, "integration", "client-1", testSecret)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Connected || st.Environment != "integration" || st.ClientID != "client-1" || st.Status != "connected" || f.requests.Load() != 1 {
		t.Fatalf("status after connecting: %+v (%d token requests)", st, f.requests.Load())
	}

	// The secret is in the database only as ciphertext.
	var enc []byte
	if err := db.QueryRow(`SELECT client_secret_enc FROM jinius_connections WHERE user_id = $1`, u.ID).Scan(&enc); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(enc, []byte(testSecret)) || len(enc) == 0 {
		t.Error("the secret is stored in plain text")
	}
	var dump string
	_ = db.QueryRow(`SELECT coalesce(string_agg(t::text, ' '), '') FROM jinius_connections t`).Scan(&dump)
	_ = db.QueryRow(`SELECT $1 || coalesce(string_agg(details::text, ' '), '') FROM audit_log`, dump).Scan(&dump)
	if strings.Contains(dump, testSecret) {
		t.Error("the secret appears in the connection row or the audit log")
	}
}

func TestTheSecretNeverComesBackOut(t *testing.T) {
	a, _, _, u := connectedApp(t)
	ctx := context.Background()
	if _, err := a.ConnectJinius(ctx, u, "integration", "client-1", testSecret); err != nil {
		t.Fatal(err)
	}
	st, err := a.JiniusConnection(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(st)
	if strings.Contains(string(raw), testSecret) || !strings.Contains(string(raw), "••••") {
		t.Errorf("status JSON should show a mask, never the secret: %s", raw)
	}
}

func TestWrongCredentialsAreRefusedWithJiniusMessageAndNothingIsStored(t *testing.T) {
	a, db, _, u := connectedApp(t)
	_, err := a.ConnectJinius(context.Background(), u, "integration", "client-1", "the-wrong-secret")
	if errCode(err) != "jinius_rejected" || !strings.Contains(err.Error(), "Wrong id or secret") {
		t.Fatalf("wrong secret: %v", err)
	}
	if strings.Contains(err.Error(), "the-wrong-secret") {
		t.Error("the error message repeats the secret")
	}
	var n int
	_ = db.QueryRow(`SELECT count(*) FROM jinius_connections`).Scan(&n)
	if n != 0 {
		t.Error("a failed connection was stored")
	}
	if st, _ := a.JiniusConnection(context.Background(), u.ID); st.Connected {
		t.Error("reported as connected after a failure")
	}
}

func TestConnectingIsRefusedWhenItCannotBeDoneSafely(t *testing.T) {
	a, _, _, u := connectedApp(t)
	ctx := context.Background()
	for name, c := range map[string]struct{ env, id, secret, code string }{
		"no client id":          {"integration", " ", testSecret, "bad_credentials"},
		"no secret":             {"integration", "client-1", "", "bad_credentials"},
		"an unknown environment": {"staging", "client-1", testSecret, "bad_environment"},
		"production without an address": {"production", "client-1", testSecret, "production_unavailable"},
	} {
		if _, err := a.ConnectJinius(ctx, u, c.env, c.id, c.secret); errCode(err) != c.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	a.TokenBox = nil
	if _, err := a.ConnectJinius(ctx, u, "integration", "client-1", testSecret); errCode(err) != "secret_key_missing" {
		t.Errorf("no encryption key: %v", err)
	}
}

func TestProductionUsesItsOwnAddress(t *testing.T) {
	a, _, _, u := connectedApp(t)
	prod := newFakeJinius(t, "prod-client", "prod-secret")
	a.JiniusProductionURL = prod.srv.URL
	st, err := a.ConnectJinius(context.Background(), u, "production", "prod-client", "prod-secret")
	if err != nil || st.Environment != "production" || prod.requests.Load() != 1 {
		t.Fatalf("production: %+v, %v", st, err)
	}
}

func TestAConnectedUserGetsTokensWithoutEnteringCredentialsAgain(t *testing.T) {
	a, _, f, u := connectedApp(t)
	ctx := context.Background()
	if _, err := a.ConnectJinius(ctx, u, "integration", "client-1", testSecret); err != nil {
		t.Fatal(err)
	}
	first, err := a.JiniusToken(ctx, u.ID)
	second, _ := a.JiniusToken(ctx, u.ID)
	if err != nil || first != "tok-for-client-1" || first != second {
		t.Fatalf("tokens: %q %q %v", first, second, err)
	}
	if f.requests.Load() != 1 {
		t.Errorf("the token should be cached: %d requests", f.requests.Load())
	}

	// After a restart there is no cache: the stored, encrypted secret is used.
	a.jiniusTokens.Delete(u.ID)
	again, err := a.JiniusToken(ctx, u.ID)
	if err != nil || again != first || f.requests.Load() != 2 {
		t.Errorf("after a restart: %q, %v, %d requests", again, err, f.requests.Load())
	}
}

func TestDisconnectingForgetsTheAccount(t *testing.T) {
	a, db, _, u := connectedApp(t)
	ctx := context.Background()
	if _, err := a.ConnectJinius(ctx, u, "integration", "client-1", testSecret); err != nil {
		t.Fatal(err)
	}
	if _, err := a.JiniusToken(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.DisconnectJinius(ctx, u); err != nil {
		t.Fatal(err)
	}
	if st, _ := a.JiniusConnection(ctx, u.ID); st.Connected {
		t.Error("still connected after disconnecting")
	}
	if _, err := a.JiniusToken(ctx, u.ID); errCode(err) != "jinius_not_connected" {
		t.Errorf("a token after disconnecting: %v", err)
	}
	var n int
	_ = db.QueryRow(`SELECT count(*) FROM jinius_connections`).Scan(&n)
	if n != 0 {
		t.Error("the stored credentials are still there")
	}
}

func TestOneUsersConnectionIsNotAnothers(t *testing.T) {
	a, db, _, owner := connectedApp(t)
	other := User{ID: newUser(t, db, "jinius-other@example.com")}
	if _, err := a.ConnectJinius(context.Background(), owner, "integration", "client-1", testSecret); err != nil {
		t.Fatal(err)
	}
	if _, err := a.JiniusToken(context.Background(), other.ID); errCode(err) != "jinius_not_connected" {
		t.Errorf("another user got a token: %v", err)
	}
	if st, _ := a.JiniusConnection(context.Background(), other.ID); st.Connected {
		t.Error("another user sees the connection")
	}
}

func testBox(t *testing.T, fill byte) *sealed.Box {
	t.Helper()
	box, err := sealed.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{fill}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return box
}
