package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func postAdminVision(t *testing.T, app *App, session string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, pathAdminVision, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "session", Value: session})
	rec := httptest.NewRecorder()
	app.HandleAdminVision(rec, req)
	return rec
}

func TestAdminVisionSettings(t *testing.T) {
	db, s := openTestDB(t)
	s.VisionProvider = "ollama"
	s.OllamaURL = "http://env-host:11434"
	app := &App{Settings: s, DB: db}
	session := mustCreateSession(t, app, 1)
	t.Cleanup(resetVisionAnalyzer)
	resetVisionAnalyzer()

	// Environment only.
	vs := app.loadVisionSettings()
	if vs.Provider != "ollama" || vs.ProviderSource != visionSourceEnv || vs.OllamaURL != "http://env-host:11434" || vs.HasAdmin {
		t.Fatalf("env settings=%+v", vs)
	}
	if an, err := app.visionAnalyzer(); err != nil || an.Name() != "ollama" {
		t.Fatalf("analyzer=%v err=%v", an, err)
	}

	// Claude without any key is refused.
	rec := postAdminVision(t, app, session, url.Values{"provider": {"anthropic"}})
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "error=key") {
		t.Fatalf("missing key: location=%q", loc)
	}
	// Bad Ollama URL is refused.
	rec = postAdminVision(t, app, session, url.Values{"provider": {"ollama"}, "ollama_url": {"file:///etc"}})
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "error=url") {
		t.Fatalf("bad url: location=%q", loc)
	}

	// Saving Claude with a key overrides the env and is picked up without restart.
	rec = postAdminVision(t, app, session, url.Values{"provider": {"anthropic"}, "api_key": {"sk-ant-test-0123456789"}, "model": {"claude-test"}})
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "saved=1") {
		t.Fatalf("save: location=%q", loc)
	}
	vs = app.loadVisionSettings()
	if vs.Provider != "anthropic" || vs.APIKeySource != visionSourceAdmin || vs.Model != "claude-test" {
		t.Fatalf("saved settings=%+v", vs)
	}
	an, err := app.visionAnalyzer()
	if err != nil || an.Name() != "anthropic" || an.Model() != "claude-test" {
		t.Fatalf("analyzer after save=%v err=%v", an, err)
	}

	// Saving again with an empty key keeps the stored one.
	postAdminVision(t, app, session, url.Values{"provider": {"anthropic"}})
	if vs = app.loadVisionSettings(); vs.APIKey != "sk-ant-test-0123456789" {
		t.Fatalf("key should be kept, got %q", vs.APIKey)
	}

	// "off" disables the scan even though the env says ollama.
	postAdminVision(t, app, session, url.Values{"provider": {"off"}})
	if an, _ := app.visionAnalyzer(); an != nil {
		t.Fatal("scan should be disabled")
	}

	// The page renders the masked key, never the full key.
	if got := maskSecret("sk-ant-test-0123456789"); strings.Contains(got, "0123456") {
		t.Fatalf("mask leaks the key: %q", got)
	}

	// Reset falls back to the environment.
	rec = postAdminVision(t, app, session, url.Values{"action": {"reset"}})
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "saved=reset") {
		t.Fatalf("reset: location=%q", loc)
	}
	if vs = app.loadVisionSettings(); vs.Provider != "ollama" || vs.HasAdmin {
		t.Fatalf("after reset=%+v", vs)
	}
	if an, err := app.visionAnalyzer(); err != nil || an.Name() != "ollama" {
		t.Fatalf("analyzer after reset=%v err=%v", an, err)
	}
}
