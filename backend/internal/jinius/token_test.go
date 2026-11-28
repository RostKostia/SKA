package jinius

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeJinius is the token endpoint of Jinius's integration environment.
type fakeJinius struct {
	requests  atomic.Int32
	expiresIn string // "" leaves expires_in out of the answer
	lastForm  map[string]string
	reject    bool
}

func (f *fakeJinius) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.requests.Add(1)
	if r.URL.Path != "/oauth/token" || r.Method != http.MethodPost || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		http.Error(w, "wrong request", http.StatusBadRequest)
		return
	}
	_ = r.ParseForm()
	f.lastForm = map[string]string{"grant_type": r.PostForm.Get("grant_type"), "client_id": r.PostForm.Get("client_id"), "client_secret": r.PostForm.Get("client_secret")}
	if f.reject {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"StatusCode": 401, "Detail": "Invalid client - The secret is wrong"})
		return
	}
	body := map[string]any{"access_token": "token-" + string(rune('A'+f.requests.Load()-1)), "token_type": "Bearer"}
	if f.expiresIn != "" {
		var n int
		_ = json.Unmarshal([]byte(f.expiresIn), &n)
		body["expires_in"] = n
	}
	_ = json.NewEncoder(w).Encode(body)
}

func source(t *testing.T, f *fakeJinius, now *time.Time) *TokenSource {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	ts := &TokenSource{BaseURL: srv.URL, ClientID: "my-id", ClientSecret: "my-secret"}
	ts.now = func() time.Time { return *now }
	return ts
}

func TestTokenIsRequestedWithClientCredentials(t *testing.T) {
	f := &fakeJinius{expiresIn: "3600"}
	now := time.Now()
	tok, err := source(t, f, &now).Token(context.Background())
	if err != nil || tok != "token-A" {
		t.Fatalf("token: %q, %v", tok, err)
	}
	if f.lastForm["grant_type"] != "client_credentials" || f.lastForm["client_id"] != "my-id" || f.lastForm["client_secret"] != "my-secret" {
		t.Errorf("the request form: %v", f.lastForm)
	}
}

func TestTokenIsCachedAndRefreshedBeforeItExpires(t *testing.T) {
	f := &fakeJinius{expiresIn: "600"}
	now := time.Now()
	ts := source(t, f, &now)
	ctx := context.Background()
	first, _ := ts.Token(ctx)
	second, _ := ts.Token(ctx)
	if first != second || f.requests.Load() != 1 {
		t.Fatalf("a fresh token should be reused: %q %q after %d requests", first, second, f.requests.Load())
	}
	now = now.Add(8 * time.Minute) // still valid for 2 more minutes
	if again, _ := ts.Token(ctx); again != first || f.requests.Load() != 1 {
		t.Error("refreshed too early")
	}
	now = now.Add(90 * time.Second) // within a minute of expiry: refresh before it lapses
	refreshed, err := ts.Token(ctx)
	if err != nil || refreshed == first || f.requests.Load() != 2 {
		t.Errorf("not refreshed before expiry: %q (%d requests, %v)", refreshed, f.requests.Load(), err)
	}
}

func TestTokenLastsFiveMinutesWhenTheAnswerSaysNothing(t *testing.T) {
	f := &fakeJinius{} // no expires_in
	now := time.Now()
	ts := source(t, f, &now)
	ctx := context.Background()
	_, _ = ts.Token(ctx)
	now = now.Add(3 * time.Minute)
	_, _ = ts.Token(ctx)
	if f.requests.Load() != 1 {
		t.Errorf("the default lifetime should be 5 minutes: %d requests after 3", f.requests.Load())
	}
	now = now.Add(90 * time.Second) // 4.5 minutes: inside the one minute safety margin
	_, _ = ts.Token(ctx)
	if f.requests.Load() != 2 {
		t.Errorf("should refresh before the 5 minutes are up: %d requests", f.requests.Load())
	}
}

func TestJiniusErrorsKeepTheirMessages(t *testing.T) {
	f := &fakeJinius{reject: true}
	now := time.Now()
	_, err := source(t, f, &now).Token(context.Background())
	je, ok := err.(*Error)
	if !ok || je.Status != 401 || je.Detail != "Invalid client - The secret is wrong" {
		t.Fatalf("error: %#v", err)
	}
	if msgs := je.Messages(); len(msgs) != 2 || msgs[0] != "Invalid client" || msgs[1] != "The secret is wrong" {
		t.Errorf("messages: %v", msgs)
	}
	if strings.Contains(je.Error(), "my-secret") {
		t.Error("the secret leaked into an error message")
	}
}
