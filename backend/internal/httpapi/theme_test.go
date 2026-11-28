package httpapi_test

import (
	"testing"

	"github.com/RostKostia/SKA/backend/internal/app"
)

func TestThemePreferenceIsStoredPerUser(t *testing.T) {
	b, _, db := newDevServer(t)
	// A previous run may have left a theme behind; DEFAULT is what a new user gets.
	if _, err := db.Exec(`UPDATE users SET theme = DEFAULT`); err != nil {
		t.Fatal(err)
	}

	var me app.Account
	b.call("GET", "/api/me", nil, 200, &me)
	if me.Theme != "system" {
		t.Fatalf("default theme = %q, want system", me.Theme)
	}

	b.call("PUT", "/api/me/theme", map[string]string{"theme": "dark"}, 200, &me)
	if me.Theme != "dark" {
		t.Fatalf("after saving dark: %q", me.Theme)
	}
	b.call("GET", "/api/me", nil, 200, &me)
	if me.Theme != "dark" {
		t.Errorf("a reload lost the theme: %q", me.Theme)
	}

	if code := errCode(t, b, "PUT", "/api/me/theme", map[string]string{"theme": "neon"}, 400); code != "bad_theme" {
		t.Errorf("unknown theme: %q", code)
	}
	b.call("GET", "/api/me", nil, 200, &me)
	if me.Theme != "dark" {
		t.Errorf("a rejected theme changed the stored one: %q", me.Theme)
	}
}
