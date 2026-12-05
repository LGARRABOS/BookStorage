package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"bookstorage/internal/catalog"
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
		{Kind: libraryMediaManga, WorkID: 1, Series: "One Piece", Title: "One Piece", Tome: 1, Type: "Manga"},
		{Kind: libraryMediaManga, WorkID: 2, Series: "One Piece", Title: "One Piece", Tome: 2, Type: "Manga", PlacedAt: "Salon · A1-1"},
	}
	for i := range cands {
		cands[i].SeriesNorm = normalizeScanTitle(cands[i].Series)
	}
	scan := &vision.ShelfScan{Rows: []vision.Row{{Cases: []vision.Case{{Books: []vision.Book{
		{Title: "ONE PIECE", Volume: 1, Kind: vision.KindManga},
		{Title: "One Piece", Volume: 2, Kind: vision.KindManga},
		{Title: "One Piece", Volume: 1, Kind: vision.KindManga}, // same tome twice
		{Title: "One Piece", Volume: 9, Kind: vision.KindManga}, // not owned: added from the series
		{Title: "One Piece", Volume: 0, Kind: vision.KindManga}, // unreadable number
		{Title: "Inconnu total", Volume: 4, Kind: vision.KindManga},
	}}}}}}
	res := matchScan(scan, cands)
	got := []string{}
	for _, b := range res.Rows[0].Cases[0].Books {
		got = append(got, b.Status)
	}
	want := []string{scanStatusMatched, scanStatusMatched, scanStatusDuplicate, scanStatusAdd, scanStatusVolumeUnknown, scanStatusUnknown}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("statuses=%v want %v", got, want)
		}
	}
	if res.Stats.Read != 6 || res.Stats.Matched != 2 || res.Stats.ToAdd != 1 || res.Rows[0].Label != "A" {
		t.Fatalf("stats=%+v label=%s", res.Stats, res.Rows[0].Label)
	}
	if m := res.Rows[0].Cases[0].Books[1].Match; m == nil || m.WorkID != 2 || m.PlacedAt == "" {
		t.Fatalf("match=%+v", m)
	}
	if add := res.Rows[0].Cases[0].Books[3].Add; add == nil || add.Origin != scanOriginCollection || add.Volume != 9 || add.Title != "One Piece" || add.Kind != libraryMediaManga {
		t.Fatalf("add=%+v", add)
	}
}

type fakeAnalyzer struct {
	scan *vision.ShelfScan
	ids  []vision.Identification
	mu   *sync.Mutex
	seen *[]vision.Unresolved
}

func (f fakeAnalyzer) Name() string                { return "fake" }
func (f fakeAnalyzer) Model() string               { return "fake-model" }
func (f fakeAnalyzer) Check(context.Context) error { return nil }
func (f fakeAnalyzer) Analyze(context.Context, []vision.Image, vision.Hints) (*vision.ShelfScan, error) {
	return f.scan, nil
}
func (f fakeAnalyzer) Identify(_ context.Context, items []vision.Unresolved) ([]vision.Identification, error) {
	if f.seen != nil {
		f.mu.Lock()
		*f.seen = append(*f.seen, items...)
		f.mu.Unlock()
	}
	return f.ids, nil
}

// stubCatalogs replaces the online catalogues for the duration of a test.
func stubCatalogs(t *testing.T, anilist func(string, int) ([]catalog.AnilistResult, error), openlib func(string, int) ([]catalog.OpenLibraryBdResult, error)) {
	t.Helper()
	oldA, oldM, oldO, oldW := scanSearchAnilist, scanSearchMangaDex, scanSearchOpenLibrary, scanRateLimitWait
	scanSearchAnilist = anilist
	scanSearchMangaDex = func(string, int) ([]catalog.CatalogMediaHit, error) { return nil, nil }
	scanSearchOpenLibrary = openlib
	scanRateLimitWait = time.Millisecond
	scanLookupCache.Lock()
	scanLookupCache.m = map[string]scanLookupCached{}
	scanLookupCache.Unlock()
	t.Cleanup(func() {
		scanSearchAnilist, scanSearchMangaDex, scanSearchOpenLibrary, scanRateLimitWait = oldA, oldM, oldO, oldW
		scanLookupCache.Lock()
		scanLookupCache.m = map[string]scanLookupCached{}
		scanLookupCache.Unlock()
	})
}

func TestResolveScanUnknowns(t *testing.T) {
	db, s := openTestDB(t)
	app := &App{Settings: s, DB: db}
	anilistCalls := 0
	stubCatalogs(t,
		func(q string, _ int) ([]catalog.AnilistResult, error) {
			anilistCalls++
			if anilistCalls == 1 {
				return nil, catalog.ErrAnilistRateLimit // first call: wait then retry
			}
			if normalizeScanTitle(q) == "partners 2 0" {
				return []catalog.AnilistResult{{ID: 77, Title: "Partners 2.0", ImageURL: "https://img/p.jpg"}}, nil
			}
			return nil, nil
		},
		func(q string, _ int) ([]catalog.OpenLibraryBdResult, error) {
			if normalizeScanTitle(q) == "blacksad" {
				return []catalog.OpenLibraryBdResult{{ID: "OL1W", Title: "Blacksad", ImageURL: "https://img/b.jpg"}}, nil
			}
			return nil, nil
		},
	)
	var seen []vision.Unresolved
	an := fakeAnalyzer{mu: &sync.Mutex{}, seen: &seen, ids: []vision.Identification{
		{Index: 0, Found: true, Title: "Artbook Mystère", Authors: "Someone", Kind: vision.KindManga, Format: vision.FormatArtbook},
		{Index: 5, Found: true, Title: "out of range"},
	}}
	scan := &vision.ShelfScan{Rows: []vision.Row{{Cases: []vision.Case{{Books: []vision.Book{
		{Title: "Partners 2.0", Volume: 1, Kind: vision.KindManga, Format: vision.FormatVolume},
		{Title: "Partners 2.0", Volume: 2, Kind: vision.KindManga, Format: vision.FormatVolume},
		{Title: "Partners 2.0", Volume: 0, Kind: vision.KindManga, Format: vision.FormatVolume},
		{Title: "Blacksad", Volume: 3, Kind: vision.KindBD, Format: vision.FormatVolume},
		{Title: "Mystere Artworks", SpineText: "MYSTERE ARTWORKS", Kind: vision.KindManga, Format: vision.FormatArtbook},
	}}}}}}
	res := matchScan(scan, nil)
	app.resolveScanUnknowns(context.Background(), "", &res, an)
	recountScan(&res)
	books := res.Rows[0].Cases[0].Books
	wantStatus := []string{scanStatusAdd, scanStatusAdd, scanStatusVolumeUnknown, scanStatusAdd, scanStatusAdd}
	for i, w := range wantStatus {
		if books[i].Status != w {
			t.Fatalf("book %d status=%s want %s (%+v)", i, books[i].Status, w, books[i])
		}
	}
	if a := books[0].Add; a.Origin != scanOriginAnilist || a.Source != "anilist" || a.ExternalID != "77" || a.ImageURL == "" || a.Volume != 1 {
		t.Fatalf("anilist add=%+v", a)
	}
	if a := books[3].Add; a.Origin != scanOriginOpenLibrary || a.Kind != libraryMediaBD || a.ExternalID != "" {
		t.Fatalf("openlibrary add=%+v", a)
	}
	if a := books[4].Add; a.Origin != scanOriginAI || a.Title != "Artbook Mystère" || a.Volume != 1 || a.Type != "Artbook" || a.Authors != "Someone" {
		t.Fatalf("ai add=%+v", a)
	}
	if len(seen) != 1 || seen[0].SpineText != "MYSTERE ARTWORKS" {
		t.Fatalf("only the spine no API knows should reach the AI, got %+v", seen)
	}
	if anilistCalls < 2 {
		t.Fatalf("rate limit should be retried, calls=%d", anilistCalls)
	}
	if res.Stats.APIFound != 3 || res.Stats.AIFound != 1 || res.Stats.ToAdd != 4 {
		t.Fatalf("stats=%+v", res.Stats)
	}
}

// A 1x1 PNG.
var tinyPNG = []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0x0d, 0x49, 0x48, 0x44, 0x52, 0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0, 0x1f, 0x15, 0xc4, 0x89, 0, 0, 0, 0x0a, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0, 1, 0, 0, 5, 0, 1, 0x0d, 0x0a, 0x2d, 0xb4, 0, 0, 0, 0, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82}

func TestLibraryScanJobFlow(t *testing.T) {
	db, s := openTestDB(t)
	app := &App{Settings: s, DB: db}
	if _, err := db.Exec(`INSERT INTO manga_phys_works (title, tome, status, manga_type, user_id, updated_at) VALUES ('Naruto', 3, 'En cours', 'Manga', 1, CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	stubCatalogs(t,
		func(string, int) ([]catalog.AnilistResult, error) { return nil, nil },
		func(string, int) ([]catalog.OpenLibraryBdResult, error) { return nil, nil },
	)
	visionOverride = fakeAnalyzer{scan: &vision.ShelfScan{Rows: []vision.Row{{Cases: []vision.Case{{Books: []vision.Book{
		{Title: "Naruto", Volume: 3, Kind: vision.KindManga, Confidence: "high"},
		{Title: "Naruto", Volume: 4, Kind: vision.KindManga, Confidence: "high"},
	}}}}}}}
	t.Cleanup(func() { visionOverride = nil })

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("photos", "shelf.png")
	_, _ = fw.Write(tinyPNG)
	_ = mw.Close()
	session := mustCreateSession(t, app, 1)

	post := func(withHeader bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, pathAPILibraryScan, bytes.NewReader(buf.Bytes()))
		req.Header.Set("Content-Type", mw.FormDataContentType())
		if withHeader {
			req.Header.Set("X-Requested-With", "XMLHttpRequest")
		}
		req.AddCookie(&http.Cookie{Name: "session", Value: session})
		rec := httptest.NewRecorder()
		app.HandleAPILibraryScan(rec, req)
		return rec
	}
	if rec := post(false); rec.Code != http.StatusForbidden {
		t.Fatalf("no header: status=%d", rec.Code)
	}
	rec := post(true)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		OK  bool        `json:"ok"`
		Job scanJobView `json:"job"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || !created.OK || created.Job.ID == "" {
		t.Fatalf("create=%s", rec.Body.String())
	}

	// The worker processes the job in the background: wait for the review state.
	var job scanJobView
	deadline := time.Now().Add(10 * time.Second)
	for {
		var err error
		job, err = app.getScanJob(1, created.Job.ID, true)
		if err != nil {
			t.Fatal(err)
		}
		if job.State == scanStateReady || job.State == scanStateFailed || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if job.State != scanStateReady || job.Result == nil {
		t.Fatalf("job=%+v", job)
	}
	books := job.Result.Rows[0].Cases[0].Books
	if books[0].Status != scanStatusMatched || books[0].Match.WorkID != 1 || books[1].Status != scanStatusAdd {
		t.Fatalf("books=%+v", books)
	}
	var photos int
	_ = db.QueryRow(`SELECT COUNT(*) FROM library_scan_photos WHERE job_id = ?`, job.ID).Scan(&photos)
	if photos != 1 {
		t.Fatalf("photos should be kept for the review, got %d", photos)
	}
	// The review can show the photo to its owner only.
	getPhoto := func(sess string) int {
		req := httptest.NewRequest(http.MethodGet, "/api/library/scan/jobs/"+job.ID+"/photos/0", nil)
		req.SetPathValue("id", job.ID)
		req.SetPathValue("idx", "0")
		req.AddCookie(&http.Cookie{Name: "session", Value: sess})
		rec := httptest.NewRecorder()
		app.HandleAPILibraryScanPhoto(rec, req)
		if rec.Code == http.StatusOK && rec.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("photo content type=%q", rec.Header().Get("Content-Type"))
		}
		return rec.Code
	}
	if code := getPhoto(session); code != http.StatusOK {
		t.Fatalf("owner photo status=%d", code)
	}
	if _, err := db.Exec(`INSERT INTO users (id, username, password, validated) VALUES (2, 'other', 'x', 1)`); err != nil {
		t.Fatal(err)
	}
	if code := getPhoto(mustCreateSession(t, app, 2)); code != http.StatusNotFound {
		t.Fatalf("photo served to another user: status=%d", code)
	}
	// Another user cannot read it.
	if _, err := app.getScanJob(2, job.ID, false); err == nil {
		t.Fatal("job visible to another user")
	}

	// Validate: Naruto 3 is placed, Naruto 4 is added to the collection then placed.
	body, _ := json.Marshal(map[string]any{"job_id": job.ID, "name": "Billy", "rows": []any{map[string]any{"cases": []any{map[string]any{"items": []any{
		map[string]any{"kind": "manga", "work_id": books[0].Match.WorkID},
		map[string]any{"add": books[1].Add},
	}}}}}})
	req := httptest.NewRequest(http.MethodPost, pathAPILibraryScanApply, bytes.NewReader(body))
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.AddCookie(&http.Cookie{Name: "session", Value: session})
	rec = httptest.NewRecorder()
	app.HandleAPILibraryScanApply(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusOK || out["placed"].(float64) != 2 || out["added"].(float64) != 1 {
		t.Fatalf("apply status=%d body=%s", rec.Code, rec.Body.String())
	}
	var n4 int
	_ = db.QueryRow(`SELECT COUNT(*) FROM manga_phys_works WHERE user_id = 1 AND title = 'Naruto' AND tome = 4`).Scan(&n4)
	if n4 != 1 {
		t.Fatalf("Naruto 4 should have been added, count=%d", n4)
	}
	job, _ = app.getScanJob(1, job.ID, false)
	if job.State != scanStateApplied || job.FurnitureID == 0 {
		t.Fatalf("job after apply=%+v", job)
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM library_scan_photos WHERE job_id = ?`, job.ID).Scan(&photos)
	if photos != 0 {
		t.Fatalf("photos should be deleted once the scan is saved, got %d", photos)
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
	kallax := out["furniture_id"]
	var shelves int
	_ = db.QueryRow(`SELECT COUNT(*) FROM library_shelves WHERE furniture_id = ?`, kallax).Scan(&shelves)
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

	// Box by box: a scan of 2 rows lands in Kallax starting at shelf B, cubby 3.
	// Row B grows to 3 cubbies, a new row C is created below.
	add := func(title string, vol int) map[string]any {
		return map[string]any{"add": map[string]any{"kind": "bd", "title": title, "volume": vol, "type": "BD", "origin": "openlibrary"}}
	}
	out = apply(map[string]any{"target": map[string]any{"furniture_id": kallax, "row": "B", "case": 3}, "rows": []any{
		map[string]any{"cases": []any{map[string]any{"items": []any{add("Blacksad", 1), add("Blacksad", 2)}}}},
		map[string]any{"cases": []any{map[string]any{"items": []any{add("Blacksad", 3)}}}},
	}})
	if out["placed"].(float64) != 3 || out["added"].(float64) != 3 || out["furniture_id"] != kallax {
		t.Fatalf("target apply=%v", out)
	}
	type shelf struct {
		label string
		cases int
	}
	rows, err := db.Query(`SELECT label, case_count FROM library_shelves WHERE furniture_id = ? ORDER BY sort_order, id`, kallax)
	if err != nil {
		t.Fatal(err)
	}
	var got []shelf
	for rows.Next() {
		var sh shelf
		_ = rows.Scan(&sh.label, &sh.cases)
		got = append(got, sh)
	}
	_ = rows.Close()
	if len(got) != 3 || got[1].label != "B" || got[1].cases < 3 || got[2].label != "C" || got[2].cases < 3 {
		t.Fatalf("shelves after target apply=%+v", got)
	}
	var where string
	_ = db.QueryRow(`SELECT s.label || p.case_num FROM library_placements p JOIN library_shelves s ON s.id = p.shelf_id
		JOIN bd_works w ON w.id = p.work_id AND p.media_kind = 'bd' WHERE w.title = 'Blacksad' AND w.tome = 3`).Scan(&where)
	if where != "C3" {
		t.Fatalf("Blacksad 3 should be in C3, got %q", where)
	}

	// The scan page knows the last used cubby of each shelf, to propose "continue after".
	var opt *scanFurnitureOption
	opts := app.scanFurnitureOptions(1)
	for i := range opts {
		if float64(opts[i].ID) == kallax.(float64) {
			opt = &opts[i]
		}
	}
	if opt == nil || len(opt.Shelves) != 3 {
		t.Fatalf("furniture options=%+v", opts)
	}
	// A1 holds Naruto 3 (A2 was only a duplicate), B1 was emptied by the move, B3 and C3 hold Blacksad.
	if u := []int{opt.Shelves[0].UsedCases, opt.Shelves[1].UsedCases, opt.Shelves[2].UsedCases}; u[0] != 1 || u[1] != 3 || u[2] != 3 {
		t.Fatalf("used cases=%v", u)
	}

	// A furniture of another user is refused.
	b, _ := json.Marshal(map[string]any{"target": map[string]any{"furniture_id": 9999, "row": "A", "case": 1}, "rows": []any{map[string]any{"cases": []any{map[string]any{"items": []any{item(1, true)}}}}}})
	req := httptest.NewRequest(http.MethodPost, pathAPILibraryScanApply, bytes.NewReader(b))
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.AddCookie(&http.Cookie{Name: "session", Value: session})
	rec := httptest.NewRecorder()
	app.HandleAPILibraryScanApply(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatalf("foreign furniture accepted: %s", rec.Body.String())
	}
}

func TestRematchScanAdds(t *testing.T) {
	cands := []scanCandidate{{Kind: libraryMediaManga, WorkID: 5, Series: "Ken Sugimori Works", Title: "Ken Sugimori Works", Tome: 1}}
	cands[0].SeriesNorm = normalizeScanTitle(cands[0].Series)
	res := scanResult{Rows: []scanRowOut{{Cases: []scanCaseOut{{Books: []scanBookOut{
		{Status: scanStatusAdd, Add: &scanNewWork{Kind: libraryMediaManga, Title: "Ken Sugimori Works", Volume: 1, Origin: scanOriginAI}},
		{Status: scanStatusAdd, Add: &scanNewWork{Kind: libraryMediaManga, Title: "Autre", Volume: 1, Origin: scanOriginAnilist}},
	}}}}}}
	rematchScanAdds(&res, cands)
	books := res.Rows[0].Cases[0].Books
	if books[0].Status != scanStatusMatched || books[0].Match == nil || books[0].Match.WorkID != 5 || books[1].Status != scanStatusAdd {
		t.Fatalf("books=%+v", books)
	}
}

func TestResolveScanFallbacks(t *testing.T) {
	db, s := openTestDB(t)
	app := &App{Settings: s, DB: db}
	scanRateLimitTriesOld := scanRateLimitTries
	scanRateLimitTries = 1
	t.Cleanup(func() { scanRateLimitTries = scanRateLimitTriesOld })
	stubCatalogs(t,
		func(q string, _ int) ([]catalog.AnilistResult, error) {
			switch normalizeScanTitle(q) {
			case "partners 2 0":
				// Listed under another name, the French title is a synonym.
				return []catalog.AnilistResult{{ID: 9, Title: "Partner Ni Ten Zero", TitleRomaji: "Partner 2.0 Romaji", Synonyms: []string{"Partners 2.0"}}}, nil
			case "kaput":
				return nil, catalog.ErrAnilistUpstream
			}
			return nil, nil
		},
		func(q string, _ int) ([]catalog.OpenLibraryBdResult, error) {
			if normalizeScanTitle(q) == "asterix" {
				return []catalog.OpenLibraryBdResult{{Title: "Astérix"}}, nil
			}
			return nil, nil
		},
	)
	an := fakeAnalyzer{} // the AI finds nothing
	scan := &vision.ShelfScan{Rows: []vision.Row{{Cases: []vision.Case{{Books: []vision.Book{
		{Title: "Partners 2.0", Volume: 1, Kind: vision.KindManga, Confidence: "high"},
		{Title: "Kaput", Volume: 2, Kind: vision.KindManga, Confidence: "high"},
		{Title: "Asterix", Volume: 3, Kind: vision.KindOther, Confidence: "high"},
		{Title: "Flou", Volume: 1, Kind: vision.KindManga, Confidence: "low"},
	}}}}}}
	res := matchScan(scan, nil)
	app.resolveScanUnknowns(context.Background(), "", &res, an)
	b := res.Rows[0].Cases[0].Books
	if b[0].Status != scanStatusAdd || b[0].Add.Origin != scanOriginAnilist || b[0].Add.Title != "Partners 2.0" || b[0].Add.ExternalID != "9" {
		t.Fatalf("synonym match: %+v %+v", b[0], b[0].Add)
	}
	if b[1].Status != scanStatusAdd || b[1].Add.Origin != scanOriginRead || b[1].Add.Title != "Kaput" {
		t.Fatalf("read fallback: %+v", b[1])
	}
	if b[2].Status != scanStatusAdd || b[2].Add.Kind != libraryMediaBD || b[2].Add.Origin != scanOriginOpenLibrary {
		t.Fatalf("kind other via BD: %+v %+v", b[2], b[2].Add)
	}
	if b[3].Status != scanStatusUnknown {
		t.Fatalf("low confidence should stay unknown: %+v", b[3])
	}
	if len(res.Warnings) != 1 || res.Warnings[0] != "anilist" {
		t.Fatalf("warnings=%v", res.Warnings)
	}
	// The failed lookup is not cached, the successful one is.
	if _, ok := scanCacheGet(libraryMediaManga + "|kaput"); ok {
		t.Fatal("failed lookup cached")
	}
	if _, ok := scanCacheGet(libraryMediaManga + "|partners 2 0"); !ok {
		t.Fatal("successful lookup not cached")
	}
}

type failingIdentify struct{ fakeAnalyzer }

func (failingIdentify) Identify(context.Context, []vision.Unresolved) ([]vision.Identification, error) {
	return nil, errors.New("vision: anthropic API error 400: Your credit balance is too low")
}

func TestResolveScanAIErrorShown(t *testing.T) {
	db, s := openTestDB(t)
	app := &App{Settings: s, DB: db}
	stubCatalogs(t,
		func(string, int) ([]catalog.AnilistResult, error) { return nil, nil },
		func(string, int) ([]catalog.OpenLibraryBdResult, error) { return nil, nil },
	)
	scan := &vision.ShelfScan{Rows: []vision.Row{{Cases: []vision.Case{{Books: []vision.Book{{Title: "Rare", Volume: 1, Kind: vision.KindManga, Confidence: "high"}}}}}}}
	res := matchScan(scan, nil)
	app.resolveScanUnknowns(context.Background(), "", &res, failingIdentify{})
	if res.Stats.AIError != "anthropic API error 400: Your credit balance is too low" || len(res.Warnings) != 1 || res.Warnings[0] != "ai" {
		t.Fatalf("stats=%+v warnings=%v", res.Stats, res.Warnings)
	}
}

func TestSeriesSimilarityDistinctSeries(t *testing.T) {
	n := normalizeScanTitle
	cases := []struct {
		read, stored string
		extras       bool
		same         bool
	}{
		{"Sword Art Online", "Sword Art Online Progressive", false, false}, // novels vs the manga spin-off
		{"Sword Art Online Progressive", "Sword Art Online", false, false},
		{"Sword Art Online Aincrad 1", "Sword Art Online", true, true}, // raw spine with a volume title
		{"Sword Art Online Aincrad 1", "Sword Art Online Progressive", true, false},
		{"One Piece", "One Piece Édition originale", false, true}, // edition words only
		{"One Piec", "One Piece", false, true},
		{"Naruto", "Naruto", false, true},
	}
	for _, c := range cases {
		got := seriesSimilarity(n(c.read), n(c.stored), c.extras) >= scanSeriesMinSim
		if got != c.same {
			t.Errorf("%q vs %q: same=%v want %v", c.read, c.stored, got, c.same)
		}
	}

	// In a scan: SAO novels are not merged into the SAO Progressive manga already owned.
	cands := []scanCandidate{
		{Kind: libraryMediaManga, WorkID: 1, Series: "Sword Art Online Progressive", Title: "Sword Art Online Progressive", Tome: 1, Type: "Manga", PlacedAt: "Billy · B1-15"},
		{Kind: libraryMediaManga, WorkID: 2, Series: "Sword Art Online Progressive", Title: "Sword Art Online Progressive", Tome: 2, Type: "Manga", PlacedAt: "Billy · B1-16"},
	}
	for i := range cands {
		cands[i].SeriesNorm = normalizeScanTitle(cands[i].Series)
	}
	res := matchScan(&vision.ShelfScan{Rows: []vision.Row{{Cases: []vision.Case{{Books: []vision.Book{
		{Title: "Sword Art Online", SpineText: "Sword Art Online Aincrad 1", Volume: 1, Kind: vision.KindManga},
		{Title: "Sword Art Online", SpineText: "Sword Art Online Fairy Dance 2", Volume: 2, Kind: vision.KindManga},
		{Title: "Sword Art Online Progressive", Volume: 1, Kind: vision.KindManga},
	}}}}}}, cands)
	books := res.Rows[0].Cases[0].Books
	if books[0].Status == scanStatusMatched || books[1].Status == scanStatusMatched {
		t.Fatalf("novels merged into the manga: %+v", books[:2])
	}
	if books[2].Status != scanStatusMatched || books[2].Match.WorkID != 1 {
		t.Fatalf("the manga itself should still match: %+v", books[2])
	}
}
