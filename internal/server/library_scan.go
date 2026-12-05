package server

// Physical library — create a piece of furniture from photos.
//
// Flow (library_scan_jobs.go): photos uploaded to POST /api/library/scan become a queued
// job. A background worker asks the vision model for rows / cubbies / spines, matches each
// spine against the user's physical manga and BD tomes (this file), looks the missing series
// up in the catalogue APIs and, as a last resort, asks the model to identify what is left
// (library_scan_resolve.go). The user reviews the proposal from any device and sends it to
// POST /api/library/scan/apply, which adds the missing volumes and places everything.

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"bookstorage/internal/i18n"
	"bookstorage/internal/vision"
)

const (
	pathLibraryScan         = "/library/scan"
	pathAPILibraryScan      = "/api/library/scan"
	pathAPILibraryScanApply = "/api/library/scan/apply"

	scanMaxPhotoBytes = 15 << 20
	scanMaxFormBytes  = 100 << 20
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

// scanEditionWords are extra words that do not make another series ("One Piece Edition
// originale" is still One Piece), unlike "Sword Art Online Progressive" next to "Sword Art Online".
var scanEditionWords = map[string]bool{
	"edition": true, "editions": true, "perfect": true, "deluxe": true, "integrale": true, "collector": true,
	"kanzenban": true, "ultimate": true, "double": true, "omnibus": true, "nouvelle": true, "new": true,
	"original": true, "originale": true, "couleur": true, "couleurs": true, "color": true, "colour": true,
	"coffret": true, "tome": true, "tomes": true, "vol": true, "volume": true, "volumes": true, "t": true,
	"le": true, "la": true, "les": true, "l": true, "the": true, "of": true, "de": true, "du": true,
	"des": true, "et": true, "and": true, "a": true, "manga": true, "roman": true, "novel": true,
}

// seriesSimilarity compares a series read on a photo with a stored / catalogue series.
// Unlike titleSimilarity, a title that only shares its beginning with a longer one is not the
// same series when the extra words are distinctive (spin-off, sequel: "Progressive", "Shippuden").
// readMayHaveExtras: the read text can legitimately be longer (raw spine text with a volume
// title), so only extra words on the stored side count then.
func seriesSimilarity(read, stored string, readMayHaveExtras bool) float64 {
	sim := titleSimilarity(read, stored)
	if read == "" || stored == "" || read == stored {
		return sim
	}
	extras := func(long, short string) bool {
		have := map[string]bool{}
		for _, w := range strings.Fields(short) {
			have[w] = true
		}
		for _, w := range strings.Fields(long) {
			if have[w] || scanEditionWords[w] {
				continue
			}
			if _, err := strconv.Atoi(w); err == nil {
				continue
			}
			return true
		}
		return false
	}
	contained := func(long, short string) bool {
		return len(short) >= 4 && (strings.HasPrefix(long, short+" ") || strings.Contains(long, " "+short+" ") || strings.HasSuffix(long, " "+short))
	}
	switch {
	case contained(stored, read) && extras(stored, read):
		return min(sim, 0.6)
	case !readMayHaveExtras && contained(read, stored) && extras(read, stored):
		return min(sim, 0.6)
	}
	return sim
}

type scanCandidate struct {
	Kind       string
	WorkID     int
	Title      string // full stored title
	Series     string
	SeriesNorm string
	AlbumNorm  string // volume title part ("Série - Album"), empty when none
	Tome       int
	ImagePath  string
	PlacedAt   string
	Source     string
	ExternalID string
	Type       string
	IsAdult    bool
}

type scanMatch struct {
	Kind      string `json:"kind"`
	WorkID    int    `json:"work_id"`
	Title     string `json:"title"`
	Volume    int    `json:"volume"`
	ImagePath string `json:"image_path,omitempty"`
	PlacedAt  string `json:"placed_at,omitempty"`
}

// scanNewWork is a volume to add to the collection when the user validates the scan.
type scanNewWork struct {
	Kind       string `json:"kind"` // libraryMediaManga or libraryMediaBD
	Title      string `json:"title"`
	Volume     int    `json:"volume"`
	Type       string `json:"type"` // manga_type / bd_type
	Source     string `json:"source,omitempty"`
	ExternalID string `json:"external_id,omitempty"`
	ImageURL   string `json:"image_url,omitempty"`
	IsAdult    bool   `json:"is_adult,omitempty"`
	Authors    string `json:"authors,omitempty"`
	// Origin tells how the series was identified: collection, anilist, mangadex, openlibrary, ai.
	Origin string `json:"origin"`
}

// Status values of a read spine.
const (
	scanStatusMatched       = "matched"        // tome found in the collection
	scanStatusAdd           = "add"            // identified, not in the collection: will be added
	scanStatusVolumeUnknown = "volume_unknown" // series identified, number unreadable
	scanStatusUnknown       = "unknown"        // nothing identified
	scanStatusDuplicate     = "duplicate"      // same tome already found elsewhere on the photo
)

// Origins of a scanNewWork.
const (
	scanOriginCollection  = "collection"
	scanOriginAnilist     = "anilist"
	scanOriginMangaDex    = "mangadex"
	scanOriginOpenLibrary = "openlibrary"
	scanOriginAI          = "ai"
	scanOriginRead        = "read" // nothing found anywhere: title as read on the spine
)

type scanBookOut struct {
	ReadTitle  string       `json:"read_title"`
	SpineText  string       `json:"spine_text,omitempty"`
	ReadVolume int          `json:"read_volume"`
	Kind       string       `json:"kind"`
	Format     string       `json:"format"`
	Confidence string       `json:"confidence"`
	Status     string       `json:"status"`
	Series     string       `json:"series,omitempty"`
	Match      *scanMatch   `json:"match,omitempty"`
	Add        *scanNewWork `json:"add,omitempty"`
}

type scanCaseOut struct {
	Books []scanBookOut `json:"books"`
}

type scanRowOut struct {
	Label string        `json:"label"`
	Cases []scanCaseOut `json:"cases"`
}

type scanStats struct {
	Read     int `json:"read"`
	Matched  int `json:"matched"`
	ToAdd    int `json:"to_add"`
	Unknown  int `json:"unknown"`
	APIFound int `json:"api_found"`
	AIFound  int `json:"ai_found"`
	// AIError is the reason the last-resort identification failed (API error, quota…).
	AIError string `json:"ai_error,omitempty"`
}

type scanResult struct {
	Provider string       `json:"provider"`
	Rows     []scanRowOut `json:"rows"`
	Notes    string       `json:"notes"`
	Stats    scanStats    `json:"stats"`
	// Warnings lists what went wrong during the lookups ("anilist", "mangadex", "openlibrary",
	// "ai"): those services did not answer, so some spines may stay unidentified.
	Warnings []string `json:"warnings,omitempty"`
	// Columns: Rows hold the COLUMNS of the furniture (left to right), each with its cubbies
	// from the top, like library_shelves. The vision model reads levels; see scanToColumns.
	Columns bool `json:"columns,omitempty"`
}

// scanToColumns turns the levels read on the photo (rows of cubbies, top to bottom) into
// the shelves of the app, which are columns: cubby c of level r becomes cubby r of column c.
func scanToColumns(res *scanResult) {
	if res == nil || res.Columns {
		return
	}
	cols := 0
	for _, r := range res.Rows {
		cols = max(cols, len(r.Cases))
	}
	out := make([]scanRowOut, 0, cols)
	for c := 0; c < cols; c++ {
		col := scanRowOut{Label: rowLabel(c), Cases: make([]scanCaseOut, 0, len(res.Rows))}
		for _, r := range res.Rows {
			cs := scanCaseOut{Books: []scanBookOut{}}
			if c < len(r.Cases) {
				cs = r.Cases[c]
			}
			col.Cases = append(col.Cases, cs)
		}
		out = append(out, col)
	}
	res.Rows = out
	res.Columns = true
}

func rowLabel(i int) string {
	if i < 26 {
		return string(rune('A' + i))
	}
	return string(rune('A'+i/26-1)) + string(rune('A'+i%26))
}

// scanKindToMedia maps the vision kind to a collection ("" = no physical collection for it).
func scanKindToMedia(kind string) string {
	switch kind {
	case vision.KindManga:
		return libraryMediaManga
	case vision.KindBD:
		return libraryMediaBD
	}
	return ""
}

// scanTypeFor picks manga_type / bd_type from the vision format.
func scanTypeFor(media, format string) string {
	switch format {
	case vision.FormatArtbook:
		return "Artbook"
	case vision.FormatOneShot:
		return "One-shot"
	case vision.FormatOmnibus:
		if media == libraryMediaBD {
			return "Intégrale"
		}
		return "Omnibus"
	}
	if media == libraryMediaBD {
		return "Album"
	}
	return "Manga"
}

// scanSingleVolume reports formats that have no volume number (stored as tome 1).
func scanSingleVolume(format string) bool {
	return format == vision.FormatArtbook || format == vision.FormatOneShot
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
	for _, src := range []struct{ kind, table, typeCol string }{
		{libraryMediaManga, "manga_phys_works", "manga_type"},
		{libraryMediaBD, "bd_works", "bd_type"},
	} {
		rows, err := a.DB.Query(`SELECT id, title, COALESCE(tome, 0), COALESCE(image_path, ''), COALESCE(source, ''),
			COALESCE(external_id, ''), COALESCE(`+src.typeCol+`, ''), COALESCE(is_adult, 0)
			FROM `+src.table+` WHERE user_id = ?`, userID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var c scanCandidate
			var adult int
			if err := rows.Scan(&c.WorkID, &c.Title, &c.Tome, &c.ImagePath, &c.Source, &c.ExternalID, &c.Type, &adult); err != nil {
				_ = rows.Close()
				return nil, err
			}
			c.Kind = src.kind
			c.IsAdult = adult != 0
			var album string
			if src.kind == libraryMediaManga {
				c.Series, album = mangaPhysSplitSeriesTitle(c.Title)
			} else {
				c.Series, album = bdSplitSeriesTitle(c.Title)
			}
			c.SeriesNorm = normalizeScanTitle(c.Series)
			if album != "" && album != c.Series {
				c.AlbumNorm = normalizeScanTitle(album)
			}
			c.PlacedAt = placed[c.Kind+":"+strconv.Itoa(c.WorkID)]
			out = append(out, c)
		}
		_ = rows.Close()
	}
	return out, nil
}

// scanNewKey identifies a volume to add, to avoid proposing it twice.
func scanNewKey(n *scanNewWork) string {
	return n.Kind + "|" + normalizeScanTitle(n.Title) + "|" + strconv.Itoa(n.Volume)
}

// matchScan turns the raw vision answer into a proposal: tomes found in the collection,
// volumes of known series to add, and spines left for the catalogue lookup (status unknown).
func matchScan(scan *vision.ShelfScan, cands []scanCandidate) scanResult {
	type seriesInfo struct {
		name string
		norm string
		kind string
		ref  int // a candidate of this series (metadata for new volumes)
	}
	seriesSeen := map[string]bool{}
	var series []seriesInfo
	byKey := map[string][]int{} // kind|seriesNorm|tome -> candidate indexes
	for i, c := range cands {
		if c.SeriesNorm == "" {
			continue
		}
		if !seriesSeen[c.Kind+"|"+c.SeriesNorm] {
			seriesSeen[c.Kind+"|"+c.SeriesNorm] = true
			series = append(series, seriesInfo{name: c.Series, norm: c.SeriesNorm, kind: c.Kind, ref: i})
		}
		k := c.Kind + "|" + c.SeriesNorm + "|" + strconv.Itoa(c.Tome)
		byKey[k] = append(byKey[k], i)
	}
	used := map[int]bool{}
	newSeen := map[string]bool{}

	res := scanResult{Rows: []scanRowOut{}, Notes: scan.Notes}
	for ri, row := range scan.Rows {
		ro := scanRowOut{Label: rowLabel(ri), Cases: []scanCaseOut{}}
		for _, cs := range row.Cases {
			co := scanCaseOut{Books: []scanBookOut{}}
			for _, bk := range cs.Books {
				out := scanBookOut{
					ReadTitle: bk.Title, SpineText: bk.SpineText, ReadVolume: bk.Volume,
					Kind: bk.Kind, Format: bk.Format, Confidence: bk.Confidence, Status: scanStatusUnknown,
				}
				res.Stats.Read++
				norm := normalizeScanTitle(bk.Title)
				spine := normalizeScanTitle(bk.SpineText)
				volume := bk.Volume
				if volume <= 0 && scanSingleVolume(bk.Format) {
					volume = 1
				}

				// 1. A volume title printed on the spine that matches a stored "Série - Album" title.
				if spine != "" {
					best, bestSim := -1, 0.0
					for i, c := range cands {
						if c.AlbumNorm == "" || used[i] {
							continue
						}
						if sim := titleSimilarity(spine, c.AlbumNorm); sim > bestSim {
							best, bestSim = i, sim
						}
					}
					if best >= 0 && bestSim >= 0.85 {
						c := cands[best]
						used[best] = true
						out.Status, out.Series = scanStatusMatched, c.Series
						out.Match = &scanMatch{Kind: c.Kind, WorkID: c.WorkID, Title: c.Series, Volume: c.Tome, ImagePath: c.ImagePath, PlacedAt: c.PlacedAt}
						res.Stats.Matched++
						co.Books = append(co.Books, out)
						continue
					}
				}

				// 2. The series (identified title, or raw spine text) against the collection.
				best, bestSim := seriesInfo{}, 0.0
				for _, s := range series {
					sim := seriesSimilarity(norm, s.norm, false)
					if spine != "" && spine != norm {
						// The raw spine text only overrides the identified series when it names
						// the stored one almost exactly (it may carry a volume title).
						if sp := seriesSimilarity(spine, s.norm, true); norm == "" || sp >= 0.95 {
							sim = max(sim, sp)
						}
					}
					if sim > bestSim {
						best, bestSim = s, sim
					}
				}
				if bestSim >= scanSeriesMinSim {
					out.Series = best.name
					if volume <= 0 {
						out.Status = scanStatusVolumeUnknown
						co.Books = append(co.Books, out)
						continue
					}
					found := false
					dup := false
					for _, ci := range byKey[best.kind+"|"+best.norm+"|"+strconv.Itoa(volume)] {
						if used[ci] {
							dup = true
							continue
						}
						c := cands[ci]
						used[ci] = true
						found = true
						out.Status = scanStatusMatched
						out.Match = &scanMatch{Kind: c.Kind, WorkID: c.WorkID, Title: c.Series, Volume: c.Tome, ImagePath: c.ImagePath, PlacedAt: c.PlacedAt}
						res.Stats.Matched++
						break
					}
					if !found {
						ref := cands[best.ref]
						nw := &scanNewWork{
							Kind: ref.Kind, Title: ref.Series, Volume: volume, Type: ref.Type,
							Source: ref.Source, ExternalID: ref.ExternalID, IsAdult: ref.IsAdult, Origin: scanOriginCollection,
						}
						if ref.Kind == libraryMediaManga && strings.HasPrefix(ref.ImagePath, "http") {
							nw.ImageURL = ref.ImagePath // series cover
						}
						if nw.Type == "" || scanSingleVolume(bk.Format) {
							nw.Type = scanTypeFor(ref.Kind, bk.Format)
						}
						switch {
						case dup || newSeen[scanNewKey(nw)]:
							out.Status = scanStatusDuplicate
						default:
							newSeen[scanNewKey(nw)] = true
							out.Status, out.Add = scanStatusAdd, nw
							res.Stats.ToAdd++
						}
					}
				}
				co.Books = append(co.Books, out)
			}
			ro.Cases = append(ro.Cases, co)
		}
		res.Rows = append(res.Rows, ro)
	}
	res.Stats.Unknown = res.Stats.Read - res.Stats.Matched - res.Stats.ToAdd
	return res
}

// recountScan refreshes the stats after the catalogue / AI steps.
func recountScan(res *scanResult) {
	read := res.Stats.Read
	res.Stats.Matched, res.Stats.ToAdd, res.Stats.Unknown = 0, 0, 0
	for _, row := range res.Rows {
		for _, cs := range row.Cases {
			for _, b := range cs.Books {
				switch b.Status {
				case scanStatusMatched:
					res.Stats.Matched++
				case scanStatusAdd:
					res.Stats.ToAdd++
				}
			}
		}
	}
	res.Stats.Unknown = read - res.Stats.Matched - res.Stats.ToAdd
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

// ---------- page ----------

type scanFurnitureOption struct {
	ID      int64               `json:"id"`
	Name    string              `json:"name"`
	Shelves []scanShelfOptionJS `json:"shelves"`
}

type scanShelfOptionJS struct {
	Label     string `json:"label"`
	CaseCount int    `json:"case_count"`
	// UsedCases is the last cubby holding at least one volume (0 = empty shelf): the scan page
	// uses it to propose the spot right after what is already shelved ("continue this bookcase").
	UsedCases int `json:"used_cases"`
}

func (a *App) scanFurnitureOptions(userID int) []scanFurnitureOption {
	out := []scanFurnitureOption{}
	rows, err := a.DB.Query(`SELECT id, name FROM library_furniture WHERE user_id = ? ORDER BY sort_order, name`, userID)
	if err != nil {
		return out
	}
	for rows.Next() {
		var f scanFurnitureOption
		if rows.Scan(&f.ID, &f.Name) == nil {
			f.Shelves = []scanShelfOptionJS{}
			out = append(out, f)
		}
	}
	_ = rows.Close()
	for i := range out {
		srows, err := a.DB.Query(`SELECT s.label, s.case_count,
			COALESCE((SELECT MAX(p.case_num) FROM library_placements p WHERE p.shelf_id = s.id), 0)
			FROM library_shelves s WHERE s.furniture_id = ? ORDER BY s.sort_order, s.id`, out[i].ID)
		if err != nil {
			continue
		}
		for srows.Next() {
			var sh scanShelfOptionJS
			if srows.Scan(&sh.Label, &sh.CaseCount, &sh.UsedCases) == nil {
				out[i].Shelves = append(out[i].Shelves, sh)
			}
		}
		_ = srows.Close()
	}
	return out
}

// HandleLibraryScan renders the "from photos" page.
func (a *App) HandleLibraryScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	userID, _ := a.currentUserID(r)
	an, scanSource, _ := a.visionAnalyzerFor(userID)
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
	q := r.URL.Query()
	preset := map[string]any{
		"furniture_id": atoiDefault(q.Get("furniture"), 0),
		"row":          strings.ToUpper(strings.TrimSpace(q.Get("row"))),
		"case":         atoiDefault(q.Get("case"), 0),
		"job":          strings.TrimSpace(q.Get("job")),
		// No shelf / cubby given: the photos continue the bookcase after what is already shelved.
		"auto": !q.Has("row") && !q.Has("case"),
	}
	a.renderTemplate(w, r, "library_scan", a.mergeData(r, map[string]any{
		"ScanI18n":          scanI18n,
		"ScanEnabled":       an != nil,
		"ScanProvider":      provider,
		"ScanSource":        scanSource,
		"ScanMaxPhotos":     vision.MaxImages,
		"ScanFurniture":     a.scanFurnitureOptions(userID),
		"ScanPreset":        preset,
		"MobileTopbarTitle": i18n.T(lang)["library.scan.title"],
	}))
}

func writeScanJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ---------- apply ----------

type scanApplyItem struct {
	Kind   string `json:"kind"`
	WorkID int    `json:"work_id"`
	// Move takes the tome out of the furniture where it is currently placed.
	Move bool `json:"move"`
	// Add creates the volume in the collection first (WorkID is then ignored).
	Add *scanNewWork `json:"add,omitempty"`
}

type scanApplyTarget struct {
	FurnitureID int64  `json:"furniture_id"`
	Row         string `json:"row"`  // shelf label where the first scanned row goes
	Case        int    `json:"case"` // cubby where the first scanned cubby goes (1-based)
	// Auto: chosen before the photos as "continue this bookcase"; the review page then proposes
	// the spot right after what is shelved at that time (several scans of one bookcase in a row).
	Auto bool `json:"auto,omitempty"`
}

type scanApplyRequest struct {
	JobID  string           `json:"job_id"`
	Name   string           `json:"name"`
	Room   string           `json:"room"`
	Target *scanApplyTarget `json:"target,omitempty"`
	Rows   []struct {
		Cases []struct {
			Items []scanApplyItem `json:"items"`
		} `json:"cases"`
	} `json:"rows"`
}

type scanShelfRef struct {
	id           int64
	label        string
	caseCount    int
	booksPerCase int
}

// scanResolveTarget returns the shelves of the target furniture, creating it when needed.
func (a *App) loadScanShelves(furnID int64) ([]scanShelfRef, error) {
	rows, err := a.DB.Query(`SELECT id, label, case_count, books_per_case FROM library_shelves WHERE furniture_id = ? ORDER BY sort_order, id`, furnID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []scanShelfRef
	for rows.Next() {
		var s scanShelfRef
		if err := rows.Scan(&s.id, &s.label, &s.caseCount, &s.booksPerCase); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func scanLabelUsed(shelves []scanShelfRef, label string) bool {
	for _, s := range shelves {
		if strings.EqualFold(s.label, label) {
			return true
		}
	}
	return false
}

// insertScanWork adds a new volume to the user's collection (or returns the existing one).
func (a *App) insertScanWork(userID int, n *scanNewWork) (string, int, error) {
	kind := normalizeLibraryMediaKind(n.Kind)
	title := sanitizeTitle(n.Title)
	if title == "" || (kind != libraryMediaManga && kind != libraryMediaBD) {
		return "", 0, errors.New("invalid new work")
	}
	volume := n.Volume
	if volume < 1 {
		volume = 1
	}
	source := strings.TrimSpace(n.Source)
	if source == "" {
		source = "manual"
	}
	var ext any
	if e := strings.TrimSpace(n.ExternalID); e != "" {
		ext = e
	}
	var img any
	if u := strings.TrimSpace(n.ImageURL); strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
		img = u
	}
	adult := 0
	if n.IsAdult {
		adult = 1
	}
	notes := ""
	if n.Authors != "" {
		notes = n.Authors
	}
	if kind == libraryMediaManga {
		var id int
		err := a.DB.QueryRow(`SELECT id FROM manga_phys_works WHERE user_id = ? AND LOWER(TRIM(title)) = LOWER(TRIM(?)) AND COALESCE(tome, 0) = ? LIMIT 1`, userID, title, volume).Scan(&id)
		if err == nil && id > 0 {
			return kind, id, nil
		}
		nid, err := a.insertLibraryRowID(
			`INSERT INTO manga_phys_works (title, tome, status, manga_type, image_path, notes, is_adult, source, external_id, user_id, updated_at)
			 VALUES (?, ?, 'À lire', ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)`,
			title, volume, normalizeScanType(libraryMediaManga, n.Type), img, notes, adult, source, ext, userID,
		)
		return kind, int(nid), err
	}
	var id int
	err := a.DB.QueryRow(`SELECT id FROM bd_works WHERE user_id = ? AND LOWER(TRIM(title)) = LOWER(TRIM(?)) AND COALESCE(tome, 0) = ? LIMIT 1`, userID, title, volume).Scan(&id)
	if err == nil && id > 0 {
		return kind, id, nil
	}
	nid, err := a.insertLibraryRowID(
		`INSERT INTO bd_works (title, tome, status, bd_type, image_path, notes, is_adult, source, external_id, user_id, updated_at)
		 VALUES (?, ?, 'À lire', ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)`,
		title, volume, normalizeScanType(libraryMediaBD, n.Type), img, notes, adult, source, ext, userID,
	)
	return kind, int(nid), err
}

func normalizeScanType(kind, t string) string {
	if t == "Artbook" {
		return t
	}
	if kind == libraryMediaBD {
		return normalizeBdTypeForWrite(t)
	}
	return normalizeMangaPhysTypeForWrite(t)
}

// HandleAPILibraryScanApply adds the missing volumes, then places everything in a new
// piece of furniture or in an existing one (box-by-box scans of a big bookcase).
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
	if len(body.Rows) == 0 || len(body.Rows) > 20 {
		writeScanJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "rows"})
		return
	}

	// Destination: a new piece of furniture, or an existing one at a given shelf / cubby.
	var furnID int64
	created := false
	startRow, startCase := 0, 0
	var shelves []scanShelfRef
	if body.Target != nil && body.Target.FurnitureID > 0 {
		var owner int
		if err := a.DB.QueryRow(`SELECT user_id FROM library_furniture WHERE id = ?`, body.Target.FurnitureID).Scan(&owner); err != nil || owner != userID {
			writeScanJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "furniture"})
			return
		}
		furnID = body.Target.FurnitureID
		var err error
		if shelves, err = a.loadScanShelves(furnID); err != nil {
			writeScanJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "database"})
			return
		}
		startRow = len(shelves) // unknown label: new shelves below the existing ones
		for i, s := range shelves {
			if strings.EqualFold(s.label, strings.TrimSpace(body.Target.Row)) {
				startRow = i
				break
			}
		}
		if body.Target.Case > 1 {
			startCase = min(body.Target.Case, 30) - 1
		}
	} else {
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
		id, err := a.insertLibraryRowID(
			`INSERT INTO library_furniture (user_id, name, room_label, sort_order, updated_at)
			 VALUES (?, ?, ?, 0, CURRENT_TIMESTAMP)`,
			userID, name, nullIfEmpty(room),
		)
		if err != nil || id <= 0 {
			writeScanJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "database"})
			return
		}
		furnID, created = id, true
	}
	fail := func() {
		if created {
			_, _ = a.DB.Exec(`DELETE FROM library_placements WHERE shelf_id IN (SELECT id FROM library_shelves WHERE furniture_id = ?)`, furnID)
			_, _ = a.DB.Exec(`DELETE FROM library_shelves WHERE furniture_id = ?`, furnID)
			_, _ = a.DB.Exec(`DELETE FROM library_furniture WHERE id = ? AND user_id = ?`, furnID, userID)
		}
		writeScanJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "database"})
	}

	placed, skipped, added := 0, 0, 0
	newBD := false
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
		needCases := startCase + len(cases)
		maxItems := 0
		for _, c := range cases {
			maxItems = max(maxItems, len(c.Items))
		}

		// Find or create the target shelf.
		si := startRow + ri
		var shelf scanShelfRef
		if si < len(shelves) {
			shelf = shelves[si]
		} else {
			label := rowLabel(len(shelves))
			for n := len(shelves); scanLabelUsed(shelves, label); n++ {
				label = rowLabel(n + 1)
			}
			id, err := a.insertLibraryRowID(
				`INSERT INTO library_shelves (furniture_id, label, case_count, books_per_case, sort_order) VALUES (?, ?, ?, ?, ?)`,
				furnID, label, needCases, clampLibraryBooksPerCase(max(8, maxItems)), len(shelves),
			)
			if err != nil || id <= 0 {
				fail()
				return
			}
			shelf = scanShelfRef{id: id, label: label, caseCount: needCases, booksPerCase: clampLibraryBooksPerCase(max(8, maxItems))}
			shelves = append(shelves, shelf)
			si = len(shelves) - 1
		}
		if needCases > shelf.caseCount {
			if _, err := a.DB.Exec(`UPDATE library_shelves SET case_count = ? WHERE id = ?`, needCases, shelf.id); err != nil {
				fail()
				return
			}
			shelves[si].caseCount = needCases
		}

		for ci, c := range cases {
			caseNum := startCase + ci + 1
			var pos int
			_ = a.DB.QueryRow(`SELECT COALESCE(MAX(position), 0) FROM library_placements WHERE shelf_id = ? AND case_num = ?`, shelf.id, caseNum).Scan(&pos)
			for _, it := range c.Items {
				kind := normalizeLibraryMediaKind(it.Kind)
				workID := it.WorkID
				if it.Add != nil {
					k, id, err := a.insertScanWork(userID, it.Add)
					if err != nil || id <= 0 {
						skipped++
						continue
					}
					kind, workID = k, id
					added++
					if kind == libraryMediaBD && it.Add.ImageURL == "" {
						newBD = true
					}
				}
				key := kind + ":" + strconv.Itoa(workID)
				if (kind != libraryMediaManga && kind != libraryMediaBD) || seen[key] || !a.ownershipOKForLibraryWork(userID, kind, workID) {
					skipped++
					continue
				}
				seen[key] = true
				table := "manga_phys_works"
				if kind == libraryMediaBD {
					table = "bd_works"
				}
				var tome int
				_ = a.DB.QueryRow(`SELECT COALESCE(tome, 0) FROM `+table+` WHERE id = ? AND user_id = ?`, workID, userID).Scan(&tome)
				if tome < 1 {
					tome = 1
				}
				if it.Move {
					_, _ = a.DB.Exec(`DELETE FROM library_placements WHERE user_id = ? AND media_kind = ? AND work_id = ?`, userID, kind, workID)
				}
				pos++
				if _, err := a.DB.Exec(
					`INSERT INTO library_placements (user_id, shelf_id, case_num, position, media_kind, work_id, volume, updated_at)
					 VALUES (?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)`,
					userID, shelf.id, caseNum, pos, kind, workID, tome,
				); err != nil {
					// Already placed in another piece of furniture (unique per tome).
					pos--
					skipped++
					continue
				}
				placed++
			}
			if pos > shelves[si].booksPerCase {
				bpc := clampLibraryBooksPerCase(pos)
				_, _ = a.DB.Exec(`UPDATE library_shelves SET books_per_case = ? WHERE id = ?`, bpc, shelf.id)
				shelves[si].booksPerCase = bpc
			}
		}
	}
	_, _ = a.DB.Exec(`UPDATE library_furniture SET updated_at = CURRENT_TIMESTAMP WHERE id = ?`, furnID)
	if body.JobID != "" {
		a.markScanJobApplied(userID, body.JobID, furnID)
	}
	if newBD {
		a.scheduleBdCoverEnrichment(userID)
	}
	writeScanJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"furniture_id": furnID,
		"url":          pathLibraryFurniturePrefix + strconv.FormatInt(furnID, 10),
		"placed":       placed,
		"added":        added,
		"skipped":      skipped,
	})
}

// rematchScanAdds turns a proposed addition into a match when the catalogue / AI title turns
// out to be a volume already in the collection (spine read differently from the stored title).
func rematchScanAdds(res *scanResult, cands []scanCandidate) {
	used := map[string]bool{}
	for ri := range res.Rows {
		for ci := range res.Rows[ri].Cases {
			for _, b := range res.Rows[ri].Cases[ci].Books {
				if b.Match != nil {
					used[b.Match.Kind+"|"+strconv.Itoa(b.Match.WorkID)] = true
				}
			}
		}
	}
	for ri := range res.Rows {
		for ci := range res.Rows[ri].Cases {
			for bi := range res.Rows[ri].Cases[ci].Books {
				b := &res.Rows[ri].Cases[ci].Books[bi]
				if b.Status != scanStatusAdd || b.Add == nil || b.Add.Origin == scanOriginCollection {
					continue
				}
				norm := normalizeScanTitle(b.Add.Title)
				for _, c := range cands {
					if c.Kind != b.Add.Kind || c.Tome != b.Add.Volume {
						continue
					}
					if seriesSimilarity(norm, c.SeriesNorm, false) < scanSeriesMinSim && seriesSimilarity(norm, normalizeScanTitle(c.Title), false) < scanSeriesMinSim {
						continue
					}
					key := c.Kind + "|" + strconv.Itoa(c.WorkID)
					b.Add = nil
					b.Series = c.Series
					if used[key] {
						b.Status = scanStatusDuplicate
					} else {
						used[key] = true
						b.Status = scanStatusMatched
						b.Match = &scanMatch{Kind: c.Kind, WorkID: c.WorkID, Title: c.Series, Volume: c.Tome, ImagePath: c.ImagePath, PlacedAt: c.PlacedAt}
					}
					break
				}
			}
		}
	}
}
