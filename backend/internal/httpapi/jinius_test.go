package httpapi_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RostKostia/SKA/backend/internal/sealed"
)

const routeSecret = "route-secret-DO-NOT-LEAK-42"

func TestJiniusConnectionRoutes(t *testing.T) {
	b, a, db := newDevServer(t)
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("client_id") != "client-9" || r.PostForm.Get("client_secret") != routeSecret {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"StatusCode": 401, "Detail": "Invalid client - Wrong id or secret"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "t", "expires_in": 3600})
	}))
	defer fake.Close()
	a.TokenBox = testBox(t, 5)
	a.JiniusURL = fake.URL
	if _, err := db.Exec(`DELETE FROM jinius_connections`); err != nil {
		t.Fatal(err)
	}

	var st struct {
		Connected  bool   `json:"connected"`
		Ready      bool   `json:"ready"`
		SecretMask string `json:"secret_mask"`
	}
	b.call("GET", "/api/me/jinius", nil, 200, &st)
	if st.Connected || !st.Ready {
		t.Fatalf("before connecting: %+v", st)
	}

	if code := errCode(t, b, "PUT", "/api/me/jinius", map[string]string{"environment": "integration", "client_id": "client-9", "client_secret": "wrong"}, 400); code != "jinius_rejected" {
		t.Errorf("wrong secret: %q", code)
	}
	good := map[string]string{"environment": "integration", "client_id": "client-9", "client_secret": routeSecret}
	b.call("PUT", "/api/me/jinius", good, 200, &st)
	if !st.Connected || st.SecretMask == "" {
		t.Fatalf("after connecting: %+v", st)
	}

	// Neither the answer to saving nor the one to reading contains the secret.
	for _, method := range []string{"PUT", "GET"} {
		var raw json.RawMessage
		var body any
		if method == "PUT" {
			body = good
		}
		b.call(method, "/api/me/jinius", body, 200, &raw)
		if strings.Contains(string(raw), routeSecret) {
			t.Errorf("%s response contains the secret: %s", method, raw)
		}
	}

	b.call("DELETE", "/api/me/jinius", nil, 200, nil)
	b.call("GET", "/api/me/jinius", nil, 200, &st)
	if st.Connected {
		t.Error("still connected after disconnecting")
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
