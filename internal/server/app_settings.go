package server

import (
	"database/sql"
	"errors"
	"strings"
)

// Instance-wide settings edited from the admin UI, stored in app_settings (key/value).

// loadAppSettings returns every stored setting whose key starts with prefix.
func (a *App) loadAppSettings(prefix string) (map[string]string, error) {
	out := map[string]string{}
	if a.DB == nil {
		return out, nil
	}
	rows, err := a.DB.Query(`SELECT key, value FROM app_settings WHERE key LIKE ?`, prefix+"%")
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return out, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (a *App) setAppSetting(key, value string) error {
	_, err := a.DB.Exec(
		`INSERT INTO app_settings (key, value, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP`,
		key, value,
	)
	return err
}

func (a *App) deleteAppSettings(keys ...string) error {
	for _, k := range keys {
		if _, err := a.DB.Exec(`DELETE FROM app_settings WHERE key = ?`, k); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return nil
}

// maskSecret keeps only enough of a secret to recognise it.
func maskSecret(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= 12 {
		return "••••"
	}
	return string(r[:7]) + "…" + string(r[len(r)-4:])
}
