package server

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"bookstorage/internal/vision"
)

func TestTitleSimilarity(t *testing.T) {
	if s := titleSimilarity(normalizeScanTitle("Les Légendaires"), normalizeScanTitle("les legendaires")); s < 0.99 {
		t.Fatalf("accents/case: %v", s)
	}
	if s := titleSimilarity(normalizeScanTitle("One Piec"), normalizeScanTitle("One Piece")); s < scanSeriesMinSim {
		t.Fatalf("typo should match: %v", s)
	}
	if s := titleSimilarity(normalizeScanTitle("Naruto"), normalizeScanTitle("Blacksad")); s >= scanSeriesMinSim {
		t.Fatalf("different titles should not match: %v", s)
	}
}

func TestMatchScan(t *testing.T) {
	cands := []scanCandidate{
		{Kind: libraryMediaManga, WorkID: 1, Series: "One Piece", Tome: 1},
		{Kind: libraryMediaManga, WorkID: 2, Series: "One Piece", Tome: 2, PlacedAt: "Salon · A1-1"},
	}
	for i := range cands {
		cands[i].SeriesNorm = normalizeScanTitle(cands[i].Series)
	}
	scan := &vision.ShelfScan{Rows: []vision.Row{{Cases: []vision.Case{{Books: []vision.Book{
		{Title: "ONE PIECE", Volume: 1},
		{Title: "One Piece", Volume: 2},
		{Title: "One Piece", Volume: 1}, // same tome twice
		{Title: "One Piece", Volume: 9}, // not owned
		{Title: "One Piece", Volume: 0}, // unreadable number
		{Title: "Inconnu total", Volume: 4},
	}}}}}}
	res := matchScan(scan, cands)
	got := []string{}
	for _, b := range res.Rows[0].Cases[0].Books {
		got = append(got, b.Status)
	}
	want := []string{scanStatusMatched, scanStatusMatched, scanStatusDuplicate, scanStatusNotOwned, scanStatusVolumeUnknown, scanStatusUnknown}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("statuses=%v want %v", got, want)
		}
	}
	if res.Stats.Read != 6 || res.Stats.Matched != 2 || res.Rows[0].Label != "A" {
		t.Fatalf("stats=%+v label=%s", res.Stats, res.Rows[0].Label)
	}
	if m := res.Rows[0].Cases[0].Books[1].Match; m == nil || m.WorkID != 2 || m.PlacedAt == "" {
		t.Fatalf("match=%+v", m)
	}
}

type fakeAnalyzer struct{ scan *vision.ShelfScan }

func (f fakeAnalyzer) Name() string                { return "fake" }
func (f fakeAnalyzer) Model() string               { return "fake-model" }
func (f fakeAnalyzer) Check(context.Context) error { return nil }
func (f fakeAnalyzer) Analyze(context.Context, []vision.Image, vision.Hints) (*vision.ShelfScan, error) {
	return f.scan, nil
}

// A 1x1 PNG.
var tinyPNG = []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0x0d, 0x49, 0x48, 0x44, 0x52, 0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0, 0x1f, 0x15, 0xc4, 0x89, 0, 0, 0, 0x0a, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0, 1, 0, 0, 5, 0, 1, 0x0d, 0x0a, 0x2d, 0xb4, 0, 0, 0, 0, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82}

func TestLibraryScanAPI(t *testing.T) {
	db, s := openTestDB(t)
	app := &App{Settings: s, DB: db}
	if _, err := db.Exec(`INSERT INTO manga_phys_works (title, tome, status, manga_type, user_id, updated_at) VALUES ('Naruto', 3, 'En cours', 'Manga', 1, CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	visionOverride = fakeAnalyzer{scan: &vision.ShelfScan{Rows: []vision.Row{{Cases: []vision.Case{{Books: []vision.Book{{Title: "Naruto", Volume: 3, Confidence: "high"}}}}}}}}
	t.Cleanup(func() { visionOverride = nil })

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("photos", "shelf.png")
	_, _ = fw.Write(tinyPNG)
	_ = mw.Close()
	session := mustCreateSession(t, app, 1)

	// Missing X-Requested-With is refused.
	req := httptest.NewRequest(http.MethodPost, pathAPILibraryScan, bytes.NewReader(buf.Bytes()))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(&http.Cookie{Name: "session", Value: session})
	rec := httptest.NewRecorder()
	app.HandleAPILibraryScan(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("no header: status=%d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, pathAPILibraryScan, bytes.NewReader(buf.Bytes()))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.AddCookie(&http.Cookie{Name: "session", Value: session})
	rec = httptest.NewRecorder()
	app.HandleAPILibraryScan(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		OK     bool       `json:"ok"`
		Result scanResult `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	b := out.Result.Rows[0].Cases[0].Books[0]
	if !out.OK || out.Result.Provider != "fake" || b.Status != scanStatusMatched || b.Match.WorkID != 1 {
		t.Fatalf("result=%+v", out.Result)
	}
}

func TestLibraryScanApply(t *testing.T) {
	db, s := openTestDB(t)
	app := &App{Settings: s, DB: db}
	for _, q := range []string{
		`INSERT INTO users (id, username, password, validated) VALUES (2, 'other', 'x', 1)`,
		`INSERT INTO manga_phys_works (title, tome, status, manga_type, user_id, updated_at) VALUES ('Naruto', 3, 'En cours', 'Manga', 1, CURRENT_TIMESTAMP)`,
		`INSERT INTO manga_phys_works (title, tome, status, manga_type, user_id, updated_at) VALUES ('Naruto', 4, 'En cours', 'Manga', 1, CURRENT_TIMESTAMP)`,
		`INSERT INTO manga_phys_works (title, tome, status, manga_type, user_id, updated_at) VALUES ('Autre', 1, 'En cours', 'Manga', 2, CURRENT_TIMESTAMP)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	session := mustCreateSession(t, app, 1)
	apply := func(body map[string]any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, pathAPILibraryScanApply, bytes.NewReader(b))
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		req.AddCookie(&http.Cookie{Name: "session", Value: session})
		rec := httptest.NewRecorder()
		app.HandleAPILibraryScanApply(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	item := func(id int, move bool) map[string]any {
		return map[string]any{"kind": "manga", "work_id": id, "move": move}
	}

	// Work 3 belongs to another user, the second "1" is a duplicate.
	out := apply(map[string]any{"name": "Kallax", "rows": []any{
		map[string]any{"cases": []any{map[string]any{"items": []any{item(1, false), item(3, false)}}, map[string]any{"items": []any{item(1, false)}}}},
		map[string]any{"cases": []any{map[string]any{"items": []any{item(2, false)}}}},
	}})
	if out["placed"].(float64) != 2 || out["skipped"].(float64) != 2 {
		t.Fatalf("first apply=%v", out)
	}
	var shelves int
	_ = db.QueryRow(`SELECT COUNT(*) FROM library_shelves WHERE furniture_id = ?`, out["furniture_id"]).Scan(&shelves)
	if shelves != 2 {
		t.Fatalf("shelves=%d", shelves)
	}

	// Already placed: skipped without move, moved with move.
	out = apply(map[string]any{"name": "Billy", "rows": []any{map[string]any{"cases": []any{map[string]any{"items": []any{item(1, false), item(2, true)}}}}}})
	if out["placed"].(float64) != 1 || out["skipped"].(float64) != 1 {
		t.Fatalf("second apply=%v", out)
	}
	var fname string
	_ = db.QueryRow(`SELECT f.name FROM library_placements p JOIN library_shelves s ON s.id = p.shelf_id JOIN library_furniture f ON f.id = s.furniture_id WHERE p.work_id = 2`).Scan(&fname)
	if fname != "Billy" {
		t.Fatalf("work 2 should have moved to Billy, got %q", fname)
	}
}
