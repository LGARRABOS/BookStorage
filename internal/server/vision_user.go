package server

// Photo scan AI per account: each user brings their own Claude API key (Profile › Integrations).
// The server's provider (Admin › Photo scan) is only used by everyone when an admin shares it.

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"bookstorage/internal/vision"
)

const (
	pathProfileVisionKey = "/profile/vision-key"

	settingVisionShared = "vision.shared" // "1" = every account may use the server's provider
)

// Where the analyzer of a user comes from.
const (
	visionFromUser   = "user"
	visionFromShared = "shared"
)

var (
	userVisionMu    sync.Mutex
	userVisionCache = map[int]userVisionEntry{}
)

type userVisionEntry struct {
	app *App
	key string
	an  vision.Analyzer
}

// visionSharedEnabled reports whether the server's provider is shared with every account.
// The admin setting wins over BOOKSTORAGE_VISION_SHARED.
func (a *App) visionSharedEnabled() bool {
	return a.loadVisionSettings().Shared
}

// userVisionKey returns the user's own Claude API key, or "".
func (a *App) userVisionKey(userID int) string {
	if a.DB == nil || userID <= 0 {
		return ""
	}
	var key string
	if err := a.DB.QueryRow(`SELECT api_key FROM user_vision_keys WHERE user_id = ?`, userID).Scan(&key); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("[library-scan] user key: %v", err)
		}
		return ""
	}
	return strings.TrimSpace(key)
}

func (a *App) countUserVisionKeys() int {
	var n int
	_ = a.DB.QueryRow(`SELECT COUNT(*) FROM user_vision_keys`).Scan(&n)
	return n
}

func (a *App) setUserVisionKey(userID int, key string) error {
	_, err := a.DB.Exec(
		`INSERT INTO user_vision_keys (user_id, api_key, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT (user_id) DO UPDATE SET api_key = excluded.api_key, updated_at = CURRENT_TIMESTAMP`,
		userID, key,
	)
	return err
}

func (a *App) deleteUserVisionKey(userID int) error {
	_, err := a.DB.Exec(`DELETE FROM user_vision_keys WHERE user_id = ?`, userID)
	return err
}

// userVisionAnalyzer builds (and caches) the Claude analyzer of a personal key.
func (a *App) userVisionAnalyzer(userID int, key string) (vision.Analyzer, error) {
	userVisionMu.Lock()
	defer userVisionMu.Unlock()
	if e, ok := userVisionCache[userID]; ok && e.app == a && e.key == key {
		return e.an, nil
	}
	an, err := vision.New(vision.Config{Provider: "anthropic", AnthropicAPIKey: key})
	if err != nil {
		return nil, err
	}
	userVisionCache[userID] = userVisionEntry{app: a, key: key, an: an}
	return an, nil
}

// visionAnalyzerFor returns the analyzer a user's scans run with: their own key first,
// then the server's provider when it is shared. vision.ErrDisabled when neither applies.
func (a *App) visionAnalyzerFor(userID int) (vision.Analyzer, string, error) {
	if visionOverride != nil {
		return visionOverride, visionFromShared, nil
	}
	if key := a.userVisionKey(userID); key != "" {
		an, err := a.userVisionAnalyzer(userID, key)
		return an, visionFromUser, err
	}
	if !a.visionSharedEnabled() {
		return nil, "", vision.ErrDisabled
	}
	an, err := a.visionAnalyzer()
	return an, visionFromShared, err
}

// sharedVisionReady reports whether the server's provider is shared and works.
func (a *App) sharedVisionReady() bool {
	if !a.visionSharedEnabled() {
		return false
	}
	an, err := a.visionAnalyzer()
	return err == nil && an != nil
}

// libraryScanEnabledFor tells the templates whether this user can scan.
func (a *App) libraryScanEnabledFor(userID int) bool {
	an, _, err := a.visionAnalyzerFor(userID)
	return err == nil && an != nil
}

// HandleProfileVisionKey saves (action=save), checks then saves, or removes (action=delete)
// the user's own Claude API key.
func (a *App) HandleProfileVisionKey(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	userID, ok := a.currentUserID(r)
	if !ok {
		http.Redirect(w, r, loginRedirectURL(r), http.StatusFound)
		return
	}
	back := func(q string) {
		http.Redirect(w, r, "/profile?tab=integrations&ai="+q+"#ai-key", http.StatusSeeOther)
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		back("form")
		return
	}
	if r.PostFormValue("action") == "delete" {
		if err := a.deleteUserVisionKey(userID); err != nil {
			log.Printf("[profile] vision key delete: %v", err)
			back("database")
			return
		}
		back("deleted")
		return
	}
	key := strings.TrimSpace(r.PostFormValue("api_key"))
	if key == "" || len(key) > 500 || strings.ContainsAny(key, " \t\r\n") {
		back("form")
		return
	}
	an, err := vision.New(vision.Config{Provider: "anthropic", AnthropicAPIKey: key})
	if err != nil {
		back("form")
		return
	}
	// Refuse a key Anthropic rejects; keep it when the check fails for another reason (network…).
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	checkErr := an.Check(ctx)
	if errors.Is(checkErr, vision.ErrInvalidKey) {
		back("invalid")
		return
	}
	if err := a.setUserVisionKey(userID, key); err != nil {
		log.Printf("[profile] vision key save: %v", err)
		back("database")
		return
	}
	if checkErr != nil {
		log.Printf("[profile] vision key check user=%d: %v", userID, checkErr)
		back("unchecked")
		return
	}
	back("saved")
}
