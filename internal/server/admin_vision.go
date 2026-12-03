package server

// Admin › Photo scan: choose the vision provider used by the library photo scan.
// Values saved here override the BOOKSTORAGE_VISION_* environment variables.

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"bookstorage/internal/vision"
)

const (
	pathAdminVision        = "/admin/vision"
	pathAPIAdminVisionTest = "/api/admin/vision/test"

	settingVisionProvider = "vision.provider" // "off", "anthropic" or "ollama"
	settingVisionModel    = "vision.model"
	settingVisionAPIKey   = "vision.anthropic_api_key" // #nosec G101 -- nom de la clé de réglage, pas un secret
	settingVisionOllama   = "vision.ollama_url"

	visionProviderOff = "off"
)

var visionSettingKeys = []string{settingVisionProvider, settingVisionModel, settingVisionAPIKey, settingVisionOllama, settingVisionShared}

// Where a value comes from, shown next to each field.
const (
	visionSourceAdmin = "admin"
	visionSourceEnv   = "env"
)

type visionSettings struct {
	Provider       string // "", "anthropic" or "ollama" ("" = disabled)
	Model          string
	APIKey         string
	OllamaURL      string
	ProviderSource string
	ModelSource    string
	APIKeySource   string
	OllamaSource   string
	Shared         bool // every account may use this provider (otherwise: personal keys only)
	SharedSource   string
	HasAdmin       bool // at least one value saved from the admin UI
}

func normalizeVisionProvider(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "anthropic", "claude":
		return "anthropic"
	case "ollama":
		return "ollama"
	case "", visionProviderOff, "none", "disabled":
		return ""
	}
	return strings.ToLower(strings.TrimSpace(p))
}

// loadVisionSettings merges admin values (app_settings) over the environment.
func (a *App) loadVisionSettings() visionSettings {
	var vs visionSettings
	pick := func(dst, src *string, admin map[string]string, key, env string) {
		if v, ok := admin[key]; ok && strings.TrimSpace(v) != "" {
			*dst, *src = strings.TrimSpace(v), visionSourceAdmin
			return
		}
		if strings.TrimSpace(env) != "" {
			*dst, *src = strings.TrimSpace(env), visionSourceEnv
		}
	}
	admin, err := a.loadAppSettings("vision.")
	if err != nil {
		log.Printf("[library-scan] settings: %v", err)
	}
	vs.HasAdmin = len(admin) > 0
	var envProvider, envModel, envKey, envURL string
	if a.Settings != nil {
		envProvider, envModel, envKey, envURL = a.Settings.VisionProvider, a.Settings.VisionModel, a.Settings.AnthropicAPIKey, a.Settings.OllamaURL
	}
	// The provider row wins even when it says "off".
	if v, ok := admin[settingVisionProvider]; ok {
		vs.Provider, vs.ProviderSource = normalizeVisionProvider(v), visionSourceAdmin
	} else if strings.TrimSpace(envProvider) != "" {
		vs.Provider, vs.ProviderSource = normalizeVisionProvider(envProvider), visionSourceEnv
	}
	pick(&vs.Model, &vs.ModelSource, admin, settingVisionModel, envModel)
	pick(&vs.APIKey, &vs.APIKeySource, admin, settingVisionAPIKey, envKey)
	pick(&vs.OllamaURL, &vs.OllamaSource, admin, settingVisionOllama, envURL)
	if v, ok := admin[settingVisionShared]; ok {
		vs.Shared, vs.SharedSource = v == "1", visionSourceAdmin
	} else if a.Settings != nil && a.Settings.VisionShared {
		vs.Shared, vs.SharedSource = true, visionSourceEnv
	}
	return vs
}

func (vs visionSettings) config() vision.Config {
	return vision.Config{Provider: vs.Provider, Model: vs.Model, AnthropicAPIKey: vs.APIKey, OllamaURL: vs.OllamaURL}
}

func validOllamaURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}

// HandleAdminVision renders (GET) and saves (POST) the photo scan settings.
func (a *App) HandleAdminVision(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.renderAdminVision(w, r)
	case http.MethodPost:
		a.saveAdminVision(w, r)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (a *App) renderAdminVision(w http.ResponseWriter, r *http.Request) {
	vs := a.loadVisionSettings()
	status, statusErr := "off", ""
	if an, err := a.visionAnalyzer(); err == nil && an != nil {
		status = "on"
	} else if err != nil && !errors.Is(err, vision.ErrDisabled) {
		status, statusErr = "error", err.Error()
	}
	selected := vs.Provider
	if selected == "" {
		selected = visionProviderOff
	}
	a.renderTemplate(w, r, "admin_vision", a.mergeData(r, map[string]any{
		"AdminTab":           "vision",
		"Vision":             vs,
		"VisionSelected":     selected,
		"VisionKeyMasked":    maskSecret(vs.APIKey),
		"VisionUserKeys":     a.countUserVisionKeys(),
		"VisionStatus":       status,
		"VisionStatusError":  statusErr,
		"VisionDefaultModel": map[string]string{"anthropic": vision.DefaultAnthropicModel, "ollama": vision.DefaultOllamaModel},
		"VisionDefaultURL":   vision.DefaultOllamaURL,
		"VisionSaved":        r.URL.Query().Get("saved"),
		"VisionError":        r.URL.Query().Get("error"),
	}))
}

func (a *App) saveAdminVision(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, pathAdminVision+"?error=form", http.StatusSeeOther)
		return
	}
	fail := func(code string) { http.Redirect(w, r, pathAdminVision+"?error="+code, http.StatusSeeOther) }

	if r.PostFormValue("action") == "reset" {
		if err := a.deleteAppSettings(visionSettingKeys...); err != nil {
			fail("database")
			return
		}
		resetVisionAnalyzer()
		a.logAdminAction(r, "vision_settings_reset", "settings", "vision", nil)
		http.Redirect(w, r, pathAdminVision+"?saved=reset", http.StatusSeeOther)
		return
	}

	provider := normalizeVisionProvider(r.PostFormValue("provider"))
	if provider != "" && provider != "anthropic" && provider != "ollama" {
		fail("provider")
		return
	}
	model := strings.TrimSpace(r.PostFormValue("model"))
	apiKey := strings.TrimSpace(r.PostFormValue("api_key"))
	clearKey := r.PostFormValue("clear_key") == "1"
	ollamaURL := strings.TrimRight(strings.TrimSpace(r.PostFormValue("ollama_url")), "/")
	if len(model) > 200 || len(apiKey) > 500 || len(ollamaURL) > 500 {
		fail("form")
		return
	}
	if ollamaURL != "" && !validOllamaURL(ollamaURL) {
		fail("url")
		return
	}

	// Refuse a configuration that cannot work: Claude without any key.
	current := a.loadVisionSettings()
	if provider == "anthropic" && apiKey == "" {
		envKey := ""
		if a.Settings != nil {
			envKey = strings.TrimSpace(a.Settings.AnthropicAPIKey)
		}
		if (clearKey || current.APIKeySource != visionSourceAdmin) && envKey == "" {
			fail("key")
			return
		}
	}

	stored := provider
	if stored == "" {
		stored = visionProviderOff
	}
	var err error
	save := func(key, value string) {
		if err != nil {
			return
		}
		if value == "" {
			err = a.deleteAppSettings(key)
		} else {
			err = a.setAppSetting(key, value)
		}
	}
	save(settingVisionProvider, stored)
	shared := "0"
	if r.PostFormValue("shared") == "1" {
		shared = "1"
	}
	save(settingVisionShared, shared)
	save(settingVisionModel, model)
	save(settingVisionOllama, ollamaURL)
	switch {
	case apiKey != "":
		save(settingVisionAPIKey, apiKey)
	case clearKey:
		save(settingVisionAPIKey, "")
	}
	if err != nil {
		log.Printf("[admin-vision] save: %v", err)
		fail("database")
		return
	}
	resetVisionAnalyzer()
	a.logAdminAction(r, "vision_settings_update", "settings", "vision", map[string]any{
		"provider":    stored,
		"shared":      shared == "1",
		"model":       model,
		"ollama_url":  ollamaURL,
		"key_changed": apiKey != "" || clearKey,
	})
	http.Redirect(w, r, pathAdminVision+"?saved=1", http.StatusSeeOther)
}

// HandleAPIAdminVisionTest checks the saved configuration (reachability, key, model).
func (a *App) HandleAPIAdminVisionTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	an, err := a.visionAnalyzer()
	if err != nil || an == nil {
		msg := "disabled"
		if err != nil && !errors.Is(err, vision.ErrDisabled) {
			msg = err.Error()
		}
		writeScanJSON(w, http.StatusOK, map[string]any{"ok": false, "error": msg})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	started := time.Now()
	if err := an.Check(ctx); err != nil {
		writeScanJSON(w, http.StatusOK, map[string]any{"ok": false, "provider": an.Name(), "model": an.Model(), "error": err.Error()})
		return
	}
	writeScanJSON(w, http.StatusOK, map[string]any{
		"ok": true, "provider": an.Name(), "model": an.Model(), "ms": time.Since(started).Milliseconds(),
	})
}
