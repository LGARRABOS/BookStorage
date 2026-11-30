package server

// Physical library — create a piece of furniture from photos.
//
// Flow: the page uploads 1..6 photos to POST /api/library/scan, the vision provider
// returns rows / cubbies / spines, and each spine is matched against the user's own
// physical manga and BD tomes. Nothing is written until the user reviews the proposal
// and sends it to POST /api/library/scan/apply.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"bookstorage/internal/i18n"
	"bookstorage/internal/vision"
)

const (
	pathLibraryScan         = "/library/scan"
	pathAPILibraryScan      = "/api/library/scan"
	pathAPILibraryScanApply = "/api/library/scan/apply"

	scanMaxPhotoBytes = 15 << 20
	scanMaxFormBytes  = 60 << 20
	scanSeriesMinSim  = 0.72
)

var (
	visionMu       sync.Mutex
	visionFor      *App // the cache belongs to one App (tests build several)
	visionLoaded   bool
	visionShared   vision.Analyzer
	visionInitErr  error
	visionOverride vision.Analyzer // tests
)

// resetVisionAnalyzer drops the cached analyzer so the next call reloads the settings.
func resetVisionAnalyzer() {
	visionMu.Lock()
	visionLoaded = false
	visionMu.Unlock()
}

// visionAnalyzer returns the configured photo analyzer, or vision.ErrDisabled.
// Settings saved from the admin UI win over the environment variables.
func (a *App) visionAnalyzer() (vision.Analyzer, error) {
	if visionOverride != nil {
		return visionOverride, nil
	}
	visionMu.Lock()
	defer visionMu.Unlock()
	if visionLoaded && visionFor == a {
		return visionShared, visionInitErr
	}
	cfg := a.loadVisionSettings().config()
	visionShared, visionInitErr = vision.New(cfg)
	visionFor, visionLoaded = a, true
	if visionInitErr != nil && !errors.Is(visionInitErr, vision.ErrDisabled) {
		log.Printf("[library-scan] %v", visionInitErr)
	}
	return visionShared, visionInitErr
}

// libraryScanEnabled is exposed to templates (button on the library home).
func (a *App) libraryScanEnabled() bool {
	an, err := a.visionAnalyzer()
	return err == nil && an != nil
}

// ---------- title matching ----------

var accentReplacer = strings.NewReplacer(
	"à", "a", "â", "a", "ä", "a", "á", "a", "ã", "a", "å", "a",
	"ç", "c", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"î", "i", "ï", "i", "í", "i", "ì", "i",
	"ô", "o", "ö", "o", "ó", "o", "ò", "o", "õ", "o", "ø", "o",
	"ù", "u", "û", "u", "ü", "u", "ú", "u",
	"ÿ", "y", "ñ", "n", "œ", "oe", "æ", "ae", "ß", "ss",
	"&", " and ",
)

// normalizeScanTitle lowercases, strips accents and punctuation, collapses spaces.
func normalizeScanTitle(s string) string {
	s = accentReplacer.Replace(strings.ToLower(strings.TrimSpace(s)))
	var b strings.Builder
	space := true
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

func levenshtein(a, b []rune) int {
	if len(a) == 0 {
		return len(b)
	}
	if len(b) == 0 {
		return len(a)
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// titleSimilarity returns 0..1 between two normalized titles.
func titleSimilarity(a, b string) float64 {
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 1
	}
	short, long := a, b
	if len(short) > len(long) {
		short, long = long, short
	}
	if len(short) >= 4 && (strings.HasPrefix(long, short+" ") || strings.Contains(long, " "+short+" ") || strings.HasSuffix(long, " "+short)) {
		return 0.9
	}
	ra, rb := []rune(a), []rune(b)
	lev := 1 - float64(levenshtein(ra, rb))/float64(max(len(ra), len(rb)))
	ta, tb := strings.Fields(a), strings.Fields(b)
	set := map[string]bool{}
	for _, t := range ta {
		set[t] = true
	}
	inter := 0
	union := len(set)
	for _, t := range tb {
		if set[t] {
			inter++
			delete(set, t)
		} else {
			union++
		}
	}
	jac := 0.0
	if union > 0 {
		jac = float64(inter) / float64(union)
	}
	return max(lev, jac)
}

type scanCandidate struct {
	Kind       string
	WorkID     int
	Series     string
	SeriesNorm string
	Tome       int
	ImagePath  string
	PlacedAt   string
}

type scanMatch struct {
	Kind      string `json:"kind"`
	WorkID    int    `json:"work_id"`
	Title     string `json:"title"`
	Volume    int    `json:"volume"`
	ImagePath string `json:"image_path,omitempty"`
	PlacedAt  string `json:"placed_at,omitempty"`
}

// Status values of a read spine.
const (
	scanStatusMatched       = "matched"        // tome found in the collection
	scanStatusVolumeUnknown = "volume_unknown" // series found, number unreadable
	scanStatusNotOwned      = "not_owned"      // series found, but not this tome
	scanStatusUnknown       = "unknown"        // nothing matching in the collection
	scanStatusDuplicate     = "duplicate"      // same tome already matched elsewhere on the photo
)

type scanBookOut struct {
	ReadTitle  string     `json:"read_title"`
	ReadVolume int        `json:"read_volume"`
	Confidence string     `json:"confidence"`
	Status     string     `json:"status"`
	Series     string     `json:"series,omitempty"`
	Match      *scanMatch `json:"match,omitempty"`
}

type scanCaseOut struct {
	Books []scanBookOut `json:"books"`
}

type scanRowOut struct {
	Label string        `json:"label"`
	Cases []scanCaseOut `json:"cases"`
}

type scanStats struct {
	Read    int `json:"read"`
	Matched int `json:"matched"`
}

type scanResult struct {
	Provider string       `json:"provider"`
	Rows     []scanRowOut `json:"rows"`
	Notes    string       `json:"notes"`
	Stats    scanStats    `json:"stats"`
}

func rowLabel(i int) string {
	if i < 26 {
		return string(rune('A' + i))
	}
	return string(rune('A'+i/26-1)) + string(rune('A'+i%26))
}

// loadScanCandidates lists the user's physical tomes with their current placement.
func (a *App) loadScanCandidates(userID int) ([]scanCandidate, error) {
	placed := map[string]string{}
	rows, err := a.DB.Query(
		`SELECT p.media_kind, p.work_id, s.label, p.case_num, p.position, f.name
		 FROM library_placements p
		 JOIN library_shelves s ON s.id = p.shelf_id
		 JOIN library_furniture f ON f.id = s.furniture_id
		 WHERE p.user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var kind, label, fname string
		var wid, cn, pos int
		if err := rows.Scan(&kind, &wid, &label, &cn, &pos, &fname); err != nil {
			_ = rows.Close()
			return nil, err
		}
		placed[kind+":"+strconv.Itoa(wid)] = fname + " · " + formatPlacementCode(label, cn, pos)
	}
	_ = rows.Close()

	var out []scanCandidate
	for _, src := range []struct{ kind, table string }{
		{libraryMediaManga, "manga_phys_works"},
		{libraryMediaBD, "bd_works"},
	} {
		rows, err := a.DB.Query(`SELECT id, title, COALESCE(tome, 0), COALESCE(image_path, '') FROM `+src.table+` WHERE user_id = ?`, userID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var c scanCandidate
			var title string
			if err := rows.Scan(&c.WorkID, &title, &c.Tome, &c.ImagePath); err != nil {
				_ = rows.Close()
				return nil, err
			}
			c.Kind = src.kind
			if src.kind == libraryMediaManga {
				c.Series, _ = mangaPhysSplitSeriesTitle(title)
			} else {
				c.Series, _ = bdSplitSeriesTitle(title)
			}
			c.SeriesNorm = normalizeScanTitle(c.Series)
			c.PlacedAt = placed[c.Kind+":"+strconv.Itoa(c.WorkID)]
			out = append(out, c)
		}
		_ = rows.Close()
	}
	return out, nil
}

// matchScan turns the raw vision answer into a reviewed proposal.
func matchScan(scan *vision.ShelfScan, cands []scanCandidate) scanResult {
	type seriesInfo struct {
		name string
		norm string
	}
	seriesSeen := map[string]bool{}
	var series []seriesInfo
	byKey := map[string][]int{} // seriesNorm|tome -> candidate indexes
	for i, c := range cands {
		if c.SeriesNorm == "" {
			continue
		}
		if !seriesSeen[c.SeriesNorm] {
			seriesSeen[c.SeriesNorm] = true
			series = append(series, seriesInfo{name: c.Series, norm: c.SeriesNorm})
		}
		k := c.SeriesNorm + "|" + strconv.Itoa(c.Tome)
		byKey[k] = append(byKey[k], i)
	}
	used := map[int]bool{}

	res := scanResult{Rows: []scanRowOut{}, Notes: scan.Notes}
	for ri, row := range scan.Rows {
		ro := scanRowOut{Label: rowLabel(ri), Cases: []scanCaseOut{}}
		for _, cs := range row.Cases {
			co := scanCaseOut{Books: []scanBookOut{}}
			for _, bk := range cs.Books {
				out := scanBookOut{ReadTitle: bk.Title, ReadVolume: bk.Volume, Confidence: bk.Confidence, Status: scanStatusUnknown}
				res.Stats.Read++
				norm := normalizeScanTitle(bk.Title)
				best, bestSim := seriesInfo{}, 0.0
				for _, s := range series {
					if sim := titleSimilarity(norm, s.norm); sim > bestSim {
						best, bestSim = s, sim
					}
				}
				if bestSim >= scanSeriesMinSim {
					out.Series = best.name
					switch {
					case bk.Volume <= 0:
						out.Status = scanStatusVolumeUnknown
					default:
						out.Status = scanStatusNotOwned
						for _, ci := range byKey[best.norm+"|"+strconv.Itoa(bk.Volume)] {
							if used[ci] {
								out.Status = scanStatusDuplicate
								continue
							}
							c := cands[ci]
							used[ci] = true
							out.Status = scanStatusMatched
							out.Match = &scanMatch{Kind: c.Kind, WorkID: c.WorkID, Title: c.Series, Volume: c.Tome, ImagePath: c.ImagePath, PlacedAt: c.PlacedAt}
							res.Stats.Matched++
							break
						}
					}
				}
				co.Books = append(co.Books, out)
			}
			ro.Cases = append(ro.Cases, co)
		}
		res.Rows = append(res.Rows, ro)
	}
	return res
}

func (a *App) scanKnownTitles(cands []scanCandidate) []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range cands {
		if c.Series == "" || seen[c.SeriesNorm] {
			continue
		}
		seen[c.SeriesNorm] = true
		out = append(out, c.Series)
	}
	sort.Strings(out)
	return out
}

// ---------- handlers ----------

// HandleLibraryScan renders the "from photos" page.
func (a *App) HandleLibraryScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	an, _ := a.visionAnalyzer()
	provider := ""
	if an != nil {
		provider = an.Name()
	}
	lang := a.currentLang(r)
	tr := i18n.T(lang)
	scanI18n := map[string]string{}
	for k, v := range tr {
		if strings.HasPrefix(k, "library.scan.") {
			scanI18n[strings.TrimPrefix(k, "library.scan.")] = v
		}
	}
	a.renderTemplate(w, r, "library_scan", a.mergeData(r, map[string]any{
		"ScanI18n":          scanI18n,
		"ScanEnabled":       an != nil,
		"ScanProvider":      provider,
		"ScanMaxPhotos":     vision.MaxImages,
		"MobileTopbarTitle": i18n.T(lang)["library.scan.title"],
	}))
}

func writeScanJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// HandleAPILibraryScan analyses uploaded photos and returns a proposal (no write).
func (a *App) HandleAPILibraryScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !strings.EqualFold(r.Header.Get("X-Requested-With"), "XMLHttpRequest") {
		writeScanJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
		return
	}
	an, err := a.visionAnalyzer()
	if err != nil || an == nil {
		writeScanJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "disabled"})
		return
	}
	userID, _ := a.currentUserID(r)
	r.Body = http.MaxBytesReader(w, r.Body, scanMaxFormBytes)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		writeScanJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "too_large"})
		return
	}
	files := r.MultipartForm.File["photos"]
	if len(files) == 0 {
		writeScanJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "no_photo"})
		return
	}
	if len(files) > vision.MaxImages {
		files = files[:vision.MaxImages]
	}
	images := make([]vision.Image, 0, len(files))
	for _, fh := range files {
		if fh.Size > scanMaxPhotoBytes {
			writeScanJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "too_large"})
			return
		}
		f, err := fh.Open()
		if err != nil {
			writeScanJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad_photo"})
			return
		}
		data, err := io.ReadAll(io.LimitReader(f, scanMaxPhotoBytes+1))
		_ = f.Close()
		if err != nil || len(data) == 0 || len(data) > scanMaxPhotoBytes {
			writeScanJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad_photo"})
			return
		}
		mt := http.DetectContentType(data)
		switch mt {
		case "image/jpeg", "image/png", "image/webp":
		default:
			writeScanJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad_format"})
			return
		}
		images = append(images, vision.Image{MediaType: mt, Data: data})
	}

	cands, err := a.loadScanCandidates(userID)
	if err != nil {
		log.Printf("[library-scan] candidates user=%d: %v", userID, err)
		writeScanJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "database"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Minute)
	defer cancel()
	started := time.Now()
	scan, err := an.Analyze(ctx, images, vision.Hints{KnownTitles: a.scanKnownTitles(cands)})
	if err != nil {
		log.Printf("[library-scan] analyze user=%d provider=%s: %v", userID, an.Name(), err)
		writeScanJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "analysis", "detail": err.Error()})
		return
	}
	res := matchScan(scan, cands)
	res.Provider = an.Name()
	log.Printf("[library-scan] user=%d provider=%s photos=%d rows=%d read=%d matched=%d in %s",
		userID, an.Name(), len(images), len(res.Rows), res.Stats.Read, res.Stats.Matched, time.Since(started).Round(time.Second))
	writeScanJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

type scanApplyItem struct {
	Kind   string `json:"kind"`
	WorkID int    `json:"work_id"`
	// Move takes the tome out of the furniture where it is currently placed.
	Move bool `json:"move"`
}

type scanApplyRequest struct {
	Name string `json:"name"`
	Room string `json:"room"`
	Rows []struct {
		Cases []struct {
			Items []scanApplyItem `json:"items"`
		} `json:"cases"`
	} `json:"rows"`
}

// HandleAPILibraryScanApply creates the furniture, its shelves and the reviewed placements.
func (a *App) HandleAPILibraryScanApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !strings.EqualFold(r.Header.Get("X-Requested-With"), "XMLHttpRequest") {
		writeScanJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
		return
	}
	userID, _ := a.currentUserID(r)
	var body scanApplyRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&body); err != nil {
		writeScanJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_json"})
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeScanJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "name"})
		return
	}
	if len([]rune(name)) > 120 {
		name = string([]rune(name)[:120])
	}
	room := strings.TrimSpace(body.Room)
	if len([]rune(room)) > 120 {
		room = string([]rune(room)[:120])
	}
	if len(body.Rows) == 0 || len(body.Rows) > 20 {
		writeScanJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "rows"})
		return
	}

	furnID, err := a.insertLibraryRowID(
		`INSERT INTO library_furniture (user_id, name, room_label, sort_order, updated_at)
		 VALUES (?, ?, ?, 0, CURRENT_TIMESTAMP)`,
		userID, name, nullIfEmpty(room),
	)
	if err != nil || furnID <= 0 {
		writeScanJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "database"})
		return
	}
	fail := func() {
		_, _ = a.DB.Exec(`DELETE FROM library_placements WHERE shelf_id IN (SELECT id FROM library_shelves WHERE furniture_id = ?)`, furnID)
		_, _ = a.DB.Exec(`DELETE FROM library_shelves WHERE furniture_id = ?`, furnID)
		_, _ = a.DB.Exec(`DELETE FROM library_furniture WHERE id = ? AND user_id = ?`, furnID, userID)
		writeScanJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "database"})
	}

	placed, skipped := 0, 0
	seen := map[string]bool{}
	for ri, row := range body.Rows {
		cases := row.Cases
		if len(cases) == 0 {
			cases = make([]struct {
				Items []scanApplyItem `json:"items"`
			}, 1)
		}
		if len(cases) > 30 {
			cases = cases[:30]
		}
		perCase := 8
		for _, c := range cases {
			perCase = max(perCase, len(c.Items))
		}
		shelfID, err := a.insertLibraryRowID(
			`INSERT INTO library_shelves (furniture_id, label, case_count, books_per_case, sort_order) VALUES (?, ?, ?, ?, ?)`,
			furnID, rowLabel(ri), len(cases), clampLibraryBooksPerCase(perCase), ri,
		)
		if err != nil || shelfID <= 0 {
			fail()
			return
		}
		for ci, c := range cases {
			pos := 0
			for _, it := range c.Items {
				kind := normalizeLibraryMediaKind(it.Kind)
				key := kind + ":" + strconv.Itoa(it.WorkID)
				if (kind != libraryMediaManga && kind != libraryMediaBD) || seen[key] || !a.ownershipOKForLibraryWork(userID, kind, it.WorkID) {
					skipped++
					continue
				}
				seen[key] = true
				table := "manga_phys_works"
				if kind == libraryMediaBD {
					table = "bd_works"
				}
				var tome int
				_ = a.DB.QueryRow(`SELECT COALESCE(tome, 0) FROM `+table+` WHERE id = ? AND user_id = ?`, it.WorkID, userID).Scan(&tome)
				if tome < 1 {
					tome = 1
				}
				if it.Move {
					_, _ = a.DB.Exec(`DELETE FROM library_placements WHERE user_id = ? AND media_kind = ? AND work_id = ?`, userID, kind, it.WorkID)
				}
				pos++
				if _, err := a.DB.Exec(
					`INSERT INTO library_placements (user_id, shelf_id, case_num, position, media_kind, work_id, volume, updated_at)
					 VALUES (?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)`,
					userID, shelfID, ci+1, pos, kind, it.WorkID, tome,
				); err != nil {
					// Already placed in another piece of furniture (unique per tome).
					pos--
					skipped++
					continue
				}
				placed++
			}
		}
	}
	writeScanJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"furniture_id": furnID,
		"url":          pathLibraryFurniturePrefix + strconv.FormatInt(furnID, 10),
		"placed":       placed,
		"skipped":      skipped,
	})
}
