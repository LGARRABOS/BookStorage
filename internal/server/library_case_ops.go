package server

// Moving volumes between cubbies: move one volume, or merge a whole cubby into another
// (fixes a scan placed in the wrong cubby). Positions stay 1..n in both cubbies.

import (
	"encoding/json"
	"net/http"
	"strings"
)

const pathAPILibraryCaseMerge = "/api/library/cases/merge"

// caseItemIDs returns the user's placements of a cubby, in shelf order.
func (a *App) caseItemIDs(userID, shelfID, caseNum int) ([]int, error) {
	rows, err := a.DB.Query(
		`SELECT id FROM library_placements WHERE user_id = ? AND shelf_id = ? AND case_num = ? ORDER BY position, id`,
		userID, shelfID, caseNum,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// moveCaseItems moves the given placements of a cubby (all of them when ids is nil) to the end
// of another cubby, then renumbers both cubbies. Returns how many volumes moved.
func (a *App) moveCaseItems(userID, fromShelf, fromCase, toShelf, toCase int, ids []int) (int, error) {
	src, err := a.caseItemIDs(userID, fromShelf, fromCase)
	if err != nil {
		return 0, err
	}
	if fromShelf == toShelf && fromCase == toCase {
		return 0, nil
	}
	dst, err := a.caseItemIDs(userID, toShelf, toCase)
	if err != nil {
		return 0, err
	}
	want := map[int]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var moving, staying []int
	for _, id := range src {
		if ids == nil || want[id] {
			moving = append(moving, id)
		} else {
			staying = append(staying, id)
		}
	}
	if len(moving) == 0 {
		return 0, nil
	}
	newDst := append(append([]int{}, dst...), moving...)

	tx, err := a.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	// Negative ids as temporary positions: (shelf, case, position) stays unique at every step.
	for _, id := range append(append([]int{}, staying...), newDst...) {
		if _, err := tx.Exec(`UPDATE library_placements SET position = ? WHERE id = ? AND user_id = ?`, -id, id, userID); err != nil {
			return 0, err
		}
	}
	for _, id := range moving {
		if _, err := tx.Exec(`UPDATE library_placements SET shelf_id = ?, case_num = ? WHERE id = ? AND user_id = ?`, toShelf, toCase, id, userID); err != nil {
			return 0, err
		}
	}
	for _, list := range [][]int{staying, newDst} {
		for i, id := range list {
			if _, err := tx.Exec(`UPDATE library_placements SET position = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, i+1, id, userID); err != nil {
				return 0, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	a.growBooksPerCase(toShelf, len(newDst))
	return len(moving), nil
}

// growBooksPerCase widens the shelf drawing when a cubby now holds more volumes than planned.
func (a *App) growBooksPerCase(shelfID, n int) {
	if n > 120 {
		n = 120
	}
	_, _ = a.DB.Exec(`UPDATE library_shelves SET books_per_case = ? WHERE id = ? AND COALESCE(books_per_case, 8) < ?`, n, shelfID, n)
}

// renumberCase closes the gaps left in a cubby (after a removal).
func (a *App) renumberCase(userID, shelfID, caseNum int) {
	ids, err := a.caseItemIDs(userID, shelfID, caseNum)
	if err != nil || len(ids) == 0 {
		return
	}
	tx, err := a.DB.Begin()
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE library_placements SET position = ? WHERE id = ? AND user_id = ?`, -id, id, userID); err != nil {
			return
		}
	}
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE library_placements SET position = ? WHERE id = ? AND user_id = ?`, i+1, id, userID); err != nil {
			return
		}
	}
	_ = tx.Commit()
}

// HandleAPILibraryCaseMerge moves every volume of a cubby to the end of another cubby.
func (a *App) HandleAPILibraryCaseMerge(w http.ResponseWriter, r *http.Request) {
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
		FromShelfID int `json:"from_shelf_id"`
		FromCase    int `json:"from_case"`
		ToShelfID   int `json:"to_shelf_id"`
		ToCase      int `json:"to_case"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeScanJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_json"})
		return
	}
	from, ok1 := a.shelfOwnedByUser(userID, body.FromShelfID)
	to, ok2 := a.shelfOwnedByUser(userID, body.ToShelfID)
	if !ok1 || !ok2 {
		writeScanJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "shelf"})
		return
	}
	if body.FromCase < 1 || body.FromCase > from.CaseCount || body.ToCase < 1 || body.ToCase > to.CaseCount {
		writeScanJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "case"})
		return
	}
	n, err := a.moveCaseItems(userID, body.FromShelfID, body.FromCase, body.ToShelfID, body.ToCase, nil)
	if err != nil {
		writeScanJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "database"})
		return
	}
	writeScanJSON(w, http.StatusOK, map[string]any{"ok": true, "moved": n})
}
