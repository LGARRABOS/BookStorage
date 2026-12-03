package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"bookstorage/internal/vision"
)

func TestVisionAnalyzerPerAccount(t *testing.T) {
	db, s := openTestDB(t)
	s.VisionProvider = "ollama"
	app := &App{Settings: s, DB: db}
	t.Cleanup(resetVisionAnalyzer)
	resetVisionAnalyzer()

	// The server's provider is not shared by default.
	if _, _, err := app.visionAnalyzerFor(1); !errors.Is(err, vision.ErrDisabled) {
		t.Fatalf("not shared: err=%v", err)
	}
	if app.libraryScanEnabledFor(1) {
		t.Fatal("scan should be off without a key")
	}

	// Shared from the admin UI: everyone uses it.
	session := mustCreateSession(t, app, 1)
	postAdminVision(t, app, session, url.Values{"provider": {"ollama"}, "shared": {"1"}})
	an, src, err := app.visionAnalyzerFor(1)
	if err != nil || an.Name() != "ollama" || src != visionFromShared {
		t.Fatalf("shared: an=%v src=%q err=%v", an, src, err)
	}

	// A personal key wins over the shared provider.
	if err := app.setUserVisionKey(1, "sk-ant-user-0123456789"); err != nil {
		t.Fatal(err)
	}
	an, src, err = app.visionAnalyzerFor(1)
	if err != nil || an.Name() != "anthropic" || src != visionFromUser {
		t.Fatalf("user key: an=%v src=%q err=%v", an, src, err)
	}

	// Unsharing keeps the users who have a key.
	postAdminVision(t, app, session, url.Values{"provider": {"ollama"}})
	if !app.libraryScanEnabledFor(1) {
		t.Fatal("user with a key should keep the scan")
	}
	if _, err := db.Exec(`INSERT INTO users (id, username, password, validated) VALUES (2, 'other', 'x', 1)`); err != nil {
		t.Fatal(err)
	}
	if app.libraryScanEnabledFor(2) {
		t.Fatal("user without a key should not scan when unshared")
	}

	// Deleting the key from the profile.
	form := url.Values{"action": {"delete"}}
	req := httptest.NewRequest(http.MethodPost, pathProfileVisionKey, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "session", Value: session})
	rec := httptest.NewRecorder()
	app.HandleProfileVisionKey(rec, req)
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "ai=deleted") {
		t.Fatalf("delete: location=%q", loc)
	}
	if app.userVisionKey(1) != "" {
		t.Fatal("key should be gone")
	}

	// A malformed key is refused before any API call.
	form = url.Values{"api_key": {"sk ant with spaces"}}
	req = httptest.NewRequest(http.MethodPost, pathProfileVisionKey, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "session", Value: session})
	rec = httptest.NewRecorder()
	app.HandleProfileVisionKey(rec, req)
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "ai=form") {
		t.Fatalf("bad key: location=%q", loc)
	}
}
