package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLibraryCaseMoveAndMerge(t *testing.T) {
	db, s := openTestDB(t)
	app := &App{Settings: s, DB: db}
	exec := func(q string, args ...any) int64 {
		t.Helper()
		id, err := app.insertLibraryRowID(q, args...)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return id
	}
	furn := exec(`INSERT INTO library_furniture (user_id, name, updated_at) VALUES (1, 'Billy', CURRENT_TIMESTAMP)`)
	shelf := exec(`INSERT INTO library_shelves (furniture_id, label, case_count, books_per_case, sort_order) VALUES (?, 'A', 3, 2, 0)`, furn)
	var ids []int64
	for i := 1; i <= 5; i++ {
		w := exec(`INSERT INTO manga_phys_works (title, tome, status, user_id, updated_at) VALUES ('Naruto', ?, 'À lire', 1, CURRENT_TIMESTAMP)`, i)
		c := 1
		if i > 3 {
			c = 2
		}
		ids = append(ids, exec(`INSERT INTO library_placements (user_id, shelf_id, case_num, position, media_kind, work_id, volume, updated_at) VALUES (1, ?, ?, ?, 'manga', ?, ?, CURRENT_TIMESTAMP)`,
			shelf, c, map[bool]int{true: i, false: i - 3}[c == 1], w, i))
	}
	session := mustCreateSession(t, app, 1)
	post := func(path string, body any, h func(http.ResponseWriter, *http.Request), pathID string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		req.AddCookie(&http.Cookie{Name: "session", Value: session})
		if pathID != "" {
			req.SetPathValue("id", pathID)
		}
		rec := httptest.NewRecorder()
		h(rec, req)
		return rec
	}
	layout := func() map[int64][2]int {
		out := map[int64][2]int{}
		rows, _ := db.Query(`SELECT id, case_num, position FROM library_placements`)
		defer rows.Close()
		for rows.Next() {
			var id int64
			var c, p int
			_ = rows.Scan(&id, &c, &p)
			out[id] = [2]int{c, p}
		}
		return out
	}

	// Move volume 2 (A1, position 2) to A2: appended after the 2 volumes there, A1 renumbered.
	if rec := post("/api/library/placements/x", map[string]any{"shelf_id": shelf, "case_num": 2}, app.HandleAPILibraryPlacementsPatch, itoa64(ids[1])); rec.Code != http.StatusOK {
		t.Fatalf("move status=%d %s", rec.Code, rec.Body.String())
	}
	l := layout()
	if l[ids[1]] != [2]int{2, 3} || l[ids[2]] != [2]int{1, 2} || l[ids[0]] != [2]int{1, 1} {
		t.Fatalf("after move=%v", l)
	}

	// Merge A2 into A1: everything ends in A1, 1..5, A1's volumes first.
	rec := post(pathAPILibraryCaseMerge, map[string]any{"from_shelf_id": shelf, "from_case": 2, "to_shelf_id": shelf, "to_case": 1}, app.HandleAPILibraryCaseMerge, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("merge status=%d %s", rec.Code, rec.Body.String())
	}
	l = layout()
	want := map[int64][2]int{ids[0]: {1, 1}, ids[2]: {1, 2}, ids[3]: {1, 3}, ids[4]: {1, 4}, ids[1]: {1, 5}}
	for id, w := range want {
		if l[id] != w {
			t.Fatalf("after merge=%v want %v", l, want)
		}
	}
	var bpc int
	_ = db.QueryRow(`SELECT books_per_case FROM library_shelves WHERE id = ?`, shelf).Scan(&bpc)
	if bpc != 5 {
		t.Fatalf("books_per_case=%d", bpc)
	}

	// Remove volume at position 2: the cubby is renumbered without a gap.
	req := httptest.NewRequest(http.MethodPost, "/x", nil)
	req.AddCookie(&http.Cookie{Name: "session", Value: session})
	req.SetPathValue("id", itoa64(ids[2]))
	app.HandleAPILibraryPlacementsDelete(httptest.NewRecorder(), req)
	l = layout()
	if l[ids[3]] != [2]int{1, 2} || l[ids[1]] != [2]int{1, 4} {
		t.Fatalf("after delete=%v", l)
	}

	// Out of range cubby and someone else's shelf are refused.
	if rec := post(pathAPILibraryCaseMerge, map[string]any{"from_shelf_id": shelf, "from_case": 1, "to_shelf_id": shelf, "to_case": 9}, app.HandleAPILibraryCaseMerge, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("out of range status=%d", rec.Code)
	}
	if rec := post(pathAPILibraryCaseMerge, map[string]any{"from_shelf_id": shelf, "from_case": 1, "to_shelf_id": 999, "to_case": 1}, app.HandleAPILibraryCaseMerge, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign shelf status=%d", rec.Code)
	}
}

func itoa64(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
