package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLibraryUnassignedDelete(t *testing.T) {
	db, s := openTestDB(t)
	app := &App{Settings: s, DB: db}
	id := func(q string, args ...any) int64 {
		t.Helper()
		v, err := app.insertLibraryRowID(q, args...)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	free := id(`INSERT INTO manga_phys_works (title, tome, status, user_id, updated_at) VALUES ('Erreur', 1, 'À lire', 1, CURRENT_TIMESTAMP)`)
	placed := id(`INSERT INTO manga_phys_works (title, tome, status, user_id, updated_at) VALUES ('Rangé', 1, 'À lire', 1, CURRENT_TIMESTAMP)`)
	bd := id(`INSERT INTO bd_works (title, tome, status, user_id, updated_at) VALUES ('BD', 1, 'À lire', 1, CURRENT_TIMESTAMP)`)
	furn := id(`INSERT INTO library_furniture (user_id, name, updated_at) VALUES (1, 'Billy', CURRENT_TIMESTAMP)`)
	shelf := id(`INSERT INTO library_shelves (furniture_id, label, case_count, sort_order) VALUES (?, 'A', 1, 0)`, furn)
	id(`INSERT INTO library_placements (user_id, shelf_id, case_num, position, media_kind, work_id, volume, updated_at) VALUES (1, ?, 1, 1, 'manga', ?, 1, CURRENT_TIMESTAMP)`, shelf, placed)
	id(`INSERT INTO users (id, username, password, validated) VALUES (2, 'other', 'x', 1)`)
	other := id(`INSERT INTO manga_phys_works (title, tome, status, user_id, updated_at) VALUES ('Autre', 1, 'À lire', 2, CURRENT_TIMESTAMP)`)

	body, _ := json.Marshal(map[string]any{"items": []any{
		map[string]any{"kind": "manga", "id": free},
		map[string]any{"kind": "manga", "id": placed}, // placed: kept
		map[string]any{"kind": "bd", "id": bd},
		map[string]any{"kind": "manga", "id": other}, // another user's: kept
	}})
	req := httptest.NewRequest(http.MethodPost, pathAPILibraryUnassignedDelete, bytes.NewReader(body))
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.AddCookie(&http.Cookie{Name: "session", Value: mustCreateSession(t, app, 1)})
	rec := httptest.NewRecorder()
	app.HandleAPILibraryUnassignedDelete(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusOK || out["deleted"].(float64) != 2 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM manga_phys_works`).Scan(&n)
	if n != 2 {
		t.Fatalf("manga left=%d, want the placed one and the other user's", n)
	}
}
