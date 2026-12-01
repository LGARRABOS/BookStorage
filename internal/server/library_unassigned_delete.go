package server

// Library › Not placed: delete volumes from the collection (e.g. added by mistake by a scan).
// Only volumes that are not placed in a bookcase can be deleted from here.

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
)

const pathAPILibraryUnassignedDelete = "/api/library/unassigned/delete"

func (a *App) HandleAPILibraryUnassignedDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !strings.EqualFold(r.Header.Get("X-Requested-With"), "XMLHttpRequest") {
		writeScanJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
		return
	}
	userID, _ := a.currentUserID(r)
	var body struct {
		Items []struct {
			Kind string `json:"kind"`
			ID   int    `json:"id"`
		} `json:"items"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil || len(body.Items) == 0 || len(body.Items) > 500 {
		writeScanJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid"})
		return
	}
	deleted := 0
	for _, it := range body.Items {
		var table string
		switch it.Kind {
		case libraryMediaManga:
			table = "manga_phys_works"
		case libraryMediaBD:
			table = "bd_works"
		default:
			continue
		}
		res, err := a.DB.Exec(
			`DELETE FROM `+table+` WHERE id = ? AND user_id = ?
			 AND NOT EXISTS (SELECT 1 FROM library_placements p WHERE p.user_id = ? AND p.media_kind = ? AND p.work_id = ?)`,
			it.ID, userID, userID, it.Kind, it.ID,
		)
		if err != nil {
			log.Printf("[library] delete unassigned %s %d: %v", it.Kind, it.ID, err)
			continue
		}
		if n, _ := res.RowsAffected(); n > 0 {
			deleted++
		}
	}
	writeScanJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": deleted})
}
