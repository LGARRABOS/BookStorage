package server

// Photo scan jobs: stored in the database so a scan started on the phone can be followed
// and validated from the computer, and processed one at a time by a background worker
// (catalogue APIs are rate limited; the queue keeps every user under the limits).

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"bookstorage/internal/i18n"
	"bookstorage/internal/vision"
)

const (
	scanJobRetention  = 30 * 24 * time.Hour
	scanMaxActiveJobs = 5 // per user, queued or running
)

// Job states.
const (
	scanStateQueued      = "queued"
	scanStateReading     = "reading"     // vision model reads the photos
	scanStateResolving   = "resolving"   // catalogue APIs look up missing series
	scanStateIdentifying = "identifying" // last resort: the model identifies what is left
	scanStateReady       = "ready"       // waiting for the user's review
	scanStateApplied     = "applied"
	scanStateFailed      = "failed"
	scanStateDismissed   = "dismissed"
)

func scanStateActive(s string) bool {
	switch s {
	case scanStateQueued, scanStateReading, scanStateResolving, scanStateIdentifying:
		return true
	}
	return false
}

// scanJobView is what the pages receive.
type scanJobView struct {
	ID            string           `json:"id"`
	UserID        int              `json:"user_id,omitempty"`
	Username      string           `json:"username,omitempty"`
	State         string           `json:"state"`
	Provider      string           `json:"provider,omitempty"`
	PhotoCount    int              `json:"photo_count"`
	ProgressDone  int              `json:"progress_done"`
	ProgressTotal int              `json:"progress_total"`
	Waiting       bool             `json:"waiting"`
	Message       string           `json:"message,omitempty"`
	Error         string           `json:"error,omitempty"`
	QueuePosition int              `json:"queue_position,omitempty"`
	FurnitureID   int64            `json:"furniture_id,omitempty"`
	FurnitureURL  string           `json:"furniture_url,omitempty"`
	Target        *scanApplyTarget `json:"target,omitempty"`
	Stats         *scanStats       `json:"stats,omitempty"`
	Result        *scanResult      `json:"result,omitempty"`
	CreatedAt     string           `json:"created_at"`
	UpdatedAt     string           `json:"updated_at"`
}

func newScanJobID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

const scanJobColumns = `j.id, j.user_id, COALESCE(u.username, ''), j.state, COALESCE(j.provider, ''), j.photo_count,
	j.progress_done, j.progress_total, j.waiting, COALESCE(j.message, ''), COALESCE(j.error, ''),
	COALESCE(j.result_json, ''), COALESCE(j.target_json, ''), COALESCE(j.furniture_id, 0),
	CAST(j.created_at AS TEXT), CAST(j.updated_at AS TEXT)`

func scanScanJob(sc interface{ Scan(...any) error }, withResult bool) (scanJobView, error) {
	var v scanJobView
	var waiting int
	var resultJSON, targetJSON string
	err := sc.Scan(&v.ID, &v.UserID, &v.Username, &v.State, &v.Provider, &v.PhotoCount,
		&v.ProgressDone, &v.ProgressTotal, &waiting, &v.Message, &v.Error,
		&resultJSON, &targetJSON, &v.FurnitureID, &v.CreatedAt, &v.UpdatedAt)
	if err != nil {
		return v, err
	}
	v.Waiting = waiting != 0
	if v.FurnitureID > 0 {
		v.FurnitureURL = pathLibraryFurniturePrefix + strconv.FormatInt(v.FurnitureID, 10)
	}
	if targetJSON != "" {
		var t scanApplyTarget
		if json.Unmarshal([]byte(targetJSON), &t) == nil && t.FurnitureID > 0 {
			v.Target = &t
		}
	}
	if resultJSON != "" {
		var res scanResult
		if json.Unmarshal([]byte(resultJSON), &res) == nil {
			scanToColumns(&res) // result saved before shelves became columns
			st := res.Stats
			v.Stats = &st
			if withResult {
				v.Result = &res
			}
		}
	}
	return v, nil
}

func (a *App) scanQueuePosition(id string) int {
	var n int
	_ = a.DB.QueryRow(
		`SELECT COUNT(*) FROM library_scan_jobs WHERE state = ? AND created_at <= (SELECT created_at FROM library_scan_jobs WHERE id = ?)`,
		scanStateQueued, id,
	).Scan(&n)
	return n
}

func (a *App) getScanJob(userID int, id string, withResult bool) (scanJobView, error) {
	row := a.DB.QueryRow(`SELECT `+scanJobColumns+` FROM library_scan_jobs j LEFT JOIN users u ON u.id = j.user_id
		WHERE j.id = ? AND j.user_id = ?`, id, userID)
	v, err := scanScanJob(row, withResult)
	if err == nil && v.State == scanStateQueued {
		v.QueuePosition = a.scanQueuePosition(id)
	}
	return v, err
}

// listScanJobs returns recent jobs (userID 0 = every user, for the admin queue).
func (a *App) listScanJobs(userID int, limit int) ([]scanJobView, error) {
	q := `SELECT ` + scanJobColumns + ` FROM library_scan_jobs j LEFT JOIN users u ON u.id = j.user_id WHERE j.state <> ?`
	args := []any{scanStateDismissed}
	if userID > 0 {
		q += ` AND j.user_id = ?`
		args = append(args, userID)
	}
	q += ` ORDER BY j.created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := a.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []scanJobView{}
	for rows.Next() {
		v, err := scanScanJob(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].State == scanStateQueued {
			out[i].QueuePosition = a.scanQueuePosition(out[i].ID)
		}
	}
	return out, nil
}

func (a *App) setScanJobState(id, state string) {
	_, _ = a.DB.Exec(`UPDATE library_scan_jobs SET state = ?, waiting = 0, message = NULL, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, state, id)
}

func (a *App) setScanJobProgress(id string, done, total int) {
	_, _ = a.DB.Exec(`UPDATE library_scan_jobs SET progress_done = ?, progress_total = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, done, total, id)
}

// setScanJobWaiting flags a pause on an API rate limit. message is a code the page translates.
func (a *App) setScanJobWaiting(id string, waiting bool, message string) {
	w := 0
	if waiting {
		w = 1
	}
	_, _ = a.DB.Exec(`UPDATE library_scan_jobs SET waiting = ?, message = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, w, nullIfEmpty(message), id)
}

func (a *App) failScanJob(id, msg string) {
	_, _ = a.DB.Exec(`UPDATE library_scan_jobs SET state = ?, waiting = 0, error = ?, finished_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		scanStateFailed, msg, id)
}

func (a *App) markScanJobApplied(userID int, id string, furnID int64) {
	_, _ = a.DB.Exec(`UPDATE library_scan_jobs SET state = ?, furniture_id = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ? AND state = ?`,
		scanStateApplied, furnID, id, userID, scanStateReady)
	_, _ = a.DB.Exec(`DELETE FROM library_scan_photos WHERE job_id = ? AND job_id IN (SELECT id FROM library_scan_jobs WHERE user_id = ?)`, id, userID)
}

// ---------- worker ----------

var scanWorker struct {
	mu      sync.Mutex
	running map[*App]bool
	pending map[*App]bool
}

// kickScanWorker starts the worker if it is idle; it drains the queue then stops.
func (a *App) kickScanWorker() {
	scanWorker.mu.Lock()
	defer scanWorker.mu.Unlock()
	if scanWorker.running == nil {
		scanWorker.running, scanWorker.pending = map[*App]bool{}, map[*App]bool{}
	}
	if scanWorker.running[a] {
		scanWorker.pending[a] = true
		return
	}
	scanWorker.running[a] = true
	go a.runScanQueue()
}

func (a *App) runScanQueue() {
	for {
		var id string
		err := a.DB.QueryRow(`SELECT id FROM library_scan_jobs WHERE state = ? ORDER BY created_at, id LIMIT 1`, scanStateQueued).Scan(&id)
		if err != nil {
			scanWorker.mu.Lock()
			if scanWorker.pending[a] {
				scanWorker.pending[a] = false
				scanWorker.mu.Unlock()
				continue
			}
			scanWorker.running[a] = false
			scanWorker.mu.Unlock()
			return
		}
		a.processScanJob(id)
	}
}

// ResumeLibraryScans puts jobs interrupted by a restart back in the queue and starts the worker.
func (a *App) ResumeLibraryScans() {
	_, _ = a.DB.Exec(`UPDATE library_scan_jobs SET state = ?, waiting = 0, message = NULL WHERE state IN (?, ?, ?)`,
		scanStateQueued, scanStateReading, scanStateResolving, scanStateIdentifying)
	cutoff := time.Now().Add(-scanJobRetention).UTC().Format("2006-01-02 15:04:05")
	_, _ = a.DB.Exec(`DELETE FROM library_scan_photos WHERE job_id IN (SELECT id FROM library_scan_jobs WHERE updated_at < ?)`, cutoff)
	_, _ = a.DB.Exec(`DELETE FROM library_scan_jobs WHERE updated_at < ?`, cutoff)
	a.kickScanWorker()
}

func (a *App) processScanJob(id string) {
	var userID int
	var scanJSON string
	if err := a.DB.QueryRow(`SELECT user_id, COALESCE(scan_json, '') FROM library_scan_jobs WHERE id = ?`, id).Scan(&userID, &scanJSON); err != nil {
		return
	}
	an, _, err := a.visionAnalyzerFor(userID)
	if err != nil || an == nil {
		a.failScanJob(id, "disabled")
		return
	}
	_, _ = a.DB.Exec(`UPDATE library_scan_jobs SET provider = ? WHERE id = ?`, an.Name(), id)
	started := time.Now()

	cands, err := a.loadScanCandidates(userID)
	if err != nil {
		log.Printf("[library-scan] job=%s candidates: %v", id, err)
		a.failScanJob(id, "database")
		return
	}

	// 1. Read the photos (skipped when resuming after a restart).
	var scan *vision.ShelfScan
	if scanJSON != "" {
		scan = &vision.ShelfScan{}
		if json.Unmarshal([]byte(scanJSON), scan) != nil {
			scan = nil
		}
	}
	if scan == nil {
		a.setScanJobState(id, scanStateReading)
		images, err := a.loadScanPhotos(id)
		if err != nil || len(images) == 0 {
			a.failScanJob(id, "no_photo")
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
		scan, err = an.Analyze(ctx, images, vision.Hints{KnownTitles: a.scanKnownTitles(cands)})
		cancel()
		if err != nil {
			log.Printf("[library-scan] job=%s analyze provider=%s: %v", id, an.Name(), err)
			a.failScanJob(id, err.Error())
			return
		}
		b, _ := json.Marshal(scan)
		_, _ = a.DB.Exec(`UPDATE library_scan_jobs SET scan_json = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, string(b), id)
		// The photos are kept until the scan is saved or dismissed: the review shows them next
		// to what was recognised (old scans are purged after scanJobRetention).
	}

	// 2. Match against the collection, 3. look up the rest, 4. last-resort identification.
	res := matchScan(scan, cands)
	res.Provider = an.Name()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	a.resolveScanUnknowns(ctx, id, &res, an)
	cancel()
	rematchScanAdds(&res, cands)
	recountScan(&res)
	scanToColumns(&res)

	b, _ := json.Marshal(res)
	_, _ = a.DB.Exec(`UPDATE library_scan_jobs SET state = ?, waiting = 0, message = NULL, result_json = ?,
		finished_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, scanStateReady, string(b), id)
	log.Printf("[library-scan] job=%s user=%d provider=%s read=%d matched=%d to_add=%d (api=%d ai=%d) unknown=%d in %s",
		id, userID, an.Name(), res.Stats.Read, res.Stats.Matched, res.Stats.ToAdd, res.Stats.APIFound, res.Stats.AIFound,
		res.Stats.Unknown, time.Since(started).Round(time.Second))
}

func (a *App) loadScanPhotos(id string) ([]vision.Image, error) {
	rows, err := a.DB.Query(`SELECT media_type, data FROM library_scan_photos WHERE job_id = ? ORDER BY idx`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []vision.Image
	for rows.Next() {
		var img vision.Image
		if err := rows.Scan(&img.MediaType, &img.Data); err != nil {
			return nil, err
		}
		out = append(out, img)
	}
	return out, rows.Err()
}

// ---------- handlers ----------

// HandleAPILibraryScan stores the uploaded photos as a queued job and returns it.
func (a *App) HandleAPILibraryScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !strings.EqualFold(r.Header.Get("X-Requested-With"), "XMLHttpRequest") {
		writeScanJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
		return
	}
	userID, _ := a.currentUserID(r)
	if an, _, err := a.visionAnalyzerFor(userID); err != nil || an == nil {
		writeScanJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "disabled"})
		return
	}
	var active int
	_ = a.DB.QueryRow(`SELECT COUNT(*) FROM library_scan_jobs WHERE user_id = ? AND state IN (?, ?, ?, ?)`,
		userID, scanStateQueued, scanStateReading, scanStateResolving, scanStateIdentifying).Scan(&active)
	if active >= scanMaxActiveJobs {
		writeScanJSON(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "too_many"})
		return
	}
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

	// Optional destination chosen before taking the photo ("scan this cubby").
	var targetArg any
	if fid := atoiDefault(r.FormValue("furniture_id"), 0); fid > 0 {
		var owner int
		if a.DB.QueryRow(`SELECT user_id FROM library_furniture WHERE id = ?`, fid).Scan(&owner) == nil && owner == userID {
			t := scanApplyTarget{FurnitureID: int64(fid), Row: strings.ToUpper(strings.TrimSpace(r.FormValue("row"))), Case: atoiDefault(r.FormValue("case"), 0),
				Auto: r.FormValue("auto") == "1"}
			b, _ := json.Marshal(t)
			targetArg = string(b)
		}
	}

	id := newScanJobID()
	if _, err := a.DB.Exec(`INSERT INTO library_scan_jobs (id, user_id, state, photo_count, target_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, id, userID, scanStateQueued, len(images), targetArg); err != nil {
		log.Printf("[library-scan] create job: %v", err)
		writeScanJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "database"})
		return
	}
	for i, img := range images {
		if _, err := a.DB.Exec(`INSERT INTO library_scan_photos (job_id, idx, media_type, data) VALUES (?, ?, ?, ?)`, id, i, img.MediaType, img.Data); err != nil {
			log.Printf("[library-scan] store photo: %v", err)
			_, _ = a.DB.Exec(`DELETE FROM library_scan_photos WHERE job_id = ?`, id)
			_, _ = a.DB.Exec(`DELETE FROM library_scan_jobs WHERE id = ?`, id)
			writeScanJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "database"})
			return
		}
	}
	a.kickScanWorker()
	job, _ := a.getScanJob(userID, id, false)
	writeScanJSON(w, http.StatusAccepted, map[string]any{"ok": true, "job": job})
}

// HandleAPILibraryScanJobs lists the user's recent scans.
func (a *App) HandleAPILibraryScanJobs(w http.ResponseWriter, r *http.Request) {
	userID, _ := a.currentUserID(r)
	jobs, err := a.listScanJobs(userID, 20)
	if err != nil {
		writeScanJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "database"})
		return
	}
	writeScanJSON(w, http.StatusOK, map[string]any{"ok": true, "jobs": jobs})
}

// HandleAPILibraryScanJob returns one scan, with its proposal once ready.
func (a *App) HandleAPILibraryScanJob(w http.ResponseWriter, r *http.Request) {
	userID, _ := a.currentUserID(r)
	job, err := a.getScanJob(userID, r.PathValue("id"), true)
	if errors.Is(err, sql.ErrNoRows) {
		writeScanJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not_found"})
		return
	}
	if err != nil {
		writeScanJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "database"})
		return
	}
	var photos int
	_ = a.DB.QueryRow(`SELECT COUNT(*) FROM library_scan_photos WHERE job_id = ?`, job.ID).Scan(&photos)
	// Current bookcases: the review proposes "continue after what is shelved" from fresh
	// occupancy, not from the page loaded before the analysis (another tab may have placed books).
	writeScanJSON(w, http.StatusOK, map[string]any{"ok": true, "job": job, "furniture": a.scanFurnitureOptions(userID), "photos": photos})
}

// HandleAPILibraryScanPhoto serves one photo of the user's scan (review: compare with the result).
func (a *App) HandleAPILibraryScanPhoto(w http.ResponseWriter, r *http.Request) {
	userID, _ := a.currentUserID(r)
	job, err := a.getScanJob(userID, r.PathValue("id"), false)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var mediaType string
	var data []byte
	if err := a.DB.QueryRow(`SELECT media_type, data FROM library_scan_photos WHERE job_id = ? AND idx = ?`,
		job.ID, atoiDefault(r.PathValue("idx"), -1)).Scan(&mediaType, &data); err != nil {
		http.NotFound(w, r)
		return
	}
	switch mediaType {
	case "image/jpeg", "image/png", "image/webp":
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(data)
}

// HandleAPILibraryScanJobAction handles POST .../{id}/dismiss and .../{id}/retry.
func (a *App) HandleAPILibraryScanJobAction(w http.ResponseWriter, r *http.Request) {
	if !strings.EqualFold(r.Header.Get("X-Requested-With"), "XMLHttpRequest") {
		writeScanJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
		return
	}
	userID, _ := a.currentUserID(r)
	id := r.PathValue("id")
	job, err := a.getScanJob(userID, id, false)
	if err != nil {
		writeScanJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not_found"})
		return
	}
	switch r.PathValue("action") {
	case "dismiss":
		if scanStateActive(job.State) && job.State != scanStateQueued {
			writeScanJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "running"})
			return
		}
		_, _ = a.DB.Exec(`UPDATE library_scan_jobs SET state = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, scanStateDismissed, id, userID)
		_, _ = a.DB.Exec(`DELETE FROM library_scan_photos WHERE job_id = ?`, id)
	case "retry":
		// A ready scan can be looked up again (catalogue down, app updated): the photos were
		// already read, only the matching and the searches run again.
		if job.State != scanStateFailed && job.State != scanStateReady {
			writeScanJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "state"})
			return
		}
		_, _ = a.DB.Exec(`UPDATE library_scan_jobs SET state = ?, error = NULL, waiting = 0, message = NULL, progress_done = 0, progress_total = 0,
			created_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, scanStateQueued, id, userID)
		a.kickScanWorker()
	default:
		writeScanJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "action"})
		return
	}
	writeScanJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// HandleAdminScans renders the admin view of the scan queue.
func (a *App) HandleAdminScans(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	jobs, _ := a.listScanJobs(0, 100)
	if jobs == nil {
		jobs = []scanJobView{}
	}
	userID, _ := a.currentUserID(r)
	tr := i18n.T(a.currentLang(r))
	scanI18n := map[string]string{}
	for k, v := range tr {
		if strings.HasPrefix(k, "library.scan.") {
			scanI18n[strings.TrimPrefix(k, "library.scan.")] = v
		} else if strings.HasPrefix(k, "admin.scans.") {
			scanI18n["admin."+strings.TrimPrefix(k, "admin.scans.")] = v
		}
	}
	a.renderTemplate(w, r, "admin_scans", a.mergeData(r, map[string]any{
		"AdminTab":   "scans",
		"ScanJobs":   jobs,
		"ScanI18n":   scanI18n,
		"ScanUserID": userID,
	}))
}

// HandleAPIAdminScans returns the queue as JSON (live refresh of the admin page).
func (a *App) HandleAPIAdminScans(w http.ResponseWriter, r *http.Request) {
	jobs, err := a.listScanJobs(0, 100)
	if err != nil {
		writeScanJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "database"})
		return
	}
	writeScanJSON(w, http.StatusOK, map[string]any{"ok": true, "jobs": jobs})
}

// countScanJobs returns how many of the user's scans wait for review and how many are still
// being processed (banner on the library home page).
func (a *App) countScanJobs(userID int) (ready, running int) {
	rows, err := a.DB.Query(
		`SELECT state, COUNT(*) FROM library_scan_jobs WHERE user_id = ? AND state IN (?, ?, ?, ?, ?) GROUP BY state`,
		userID, scanStateReady, scanStateQueued, scanStateReading, scanStateResolving, scanStateIdentifying,
	)
	if err != nil {
		return 0, 0
	}
	defer rows.Close()
	for rows.Next() {
		var st string
		var n int
		if rows.Scan(&st, &n) != nil {
			continue
		}
		if st == scanStateReady {
			ready += n
		} else {
			running += n
		}
	}
	return ready, running
}
