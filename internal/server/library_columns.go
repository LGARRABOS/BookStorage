package server

import (
	"fmt"
	"log"
)

// Since December 2026 a "shelf" (library_shelves row) is a vertical COLUMN of cubbies, its
// cubbies numbered from the top; shelves are ordered from left to right. Before, a shelf was
// a horizontal row of cubbies numbered from the left. Code A2-3 now reads: column A, 2nd cubby
// from the top, 3rd volume.
//
// ConvertLibraryToColumns pivots the furniture saved with the old meaning, once per instance:
// row r / cubby c becomes column c / cubby r, so every volume stays at the same physical spot.
// The free layouts (library_shelves.layout, rows in cm) no longer apply and are cleared.
const libraryColumnsSettingKey = "library.shelves_are_columns"

func (a *App) ConvertLibraryToColumns() {
	if a == nil || a.DB == nil {
		return
	}
	var done string
	if a.DB.QueryRow(`SELECT value FROM app_settings WHERE key = ?`, libraryColumnsSettingKey).Scan(&done) == nil && done == "1" {
		return
	}
	rows, err := a.DB.Query(`SELECT id FROM library_furniture ORDER BY id`)
	if err != nil {
		log.Printf("[library] columns conversion: %v", err)
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()
	failed := 0
	for _, id := range ids {
		if err := a.convertFurnitureToColumns(id); err != nil {
			failed++
			log.Printf("[library] columns conversion furniture=%d: %v", id, err)
		}
	}
	if failed == 0 {
		_ = a.setAppSetting(libraryColumnsSettingKey, "1")
		if len(ids) > 0 {
			log.Printf("[library] %d piece(s) of furniture converted: shelves are now columns", len(ids))
		}
	}
}

func (a *App) convertFurnitureToColumns(furnID int64) error {
	doneKey := fmt.Sprintf("%s.%d", libraryColumnsSettingKey, furnID)
	var done string
	if a.DB.QueryRow(`SELECT value FROM app_settings WHERE key = ?`, doneKey).Scan(&done) == nil && done == "1" {
		return nil
	}
	shelves, err := a.loadScanShelves(furnID)
	if err != nil {
		return err
	}
	type pl = columnPlacement
	rowOf := map[int64]int{}
	cols, bpc := 1, 8
	for i, s := range shelves {
		rowOf[s.id] = i
		cols = max(cols, s.caseCount)
		bpc = max(bpc, s.booksPerCase)
	}
	var pls []pl
	prow, err := a.DB.Query(`SELECT p.id, p.shelf_id, p.case_num, p.position FROM library_placements p
		JOIN library_shelves s ON s.id = p.shelf_id WHERE s.furniture_id = ?`, furnID)
	if err != nil {
		return err
	}
	for prow.Next() {
		var p pl
		if err := prow.Scan(&p.id, &p.shelf, &p.caseNum, &p.pos); err != nil {
			_ = prow.Close()
			return err
		}
		p.caseNum = max(p.caseNum, 1)
		cols = max(cols, p.caseNum)
		pls = append(pls, p)
	}
	_ = prow.Close()

	if len(shelves) > 0 {
		// One shelf row per column: reuse the existing rows, add the missing ones.
		colIDs := []int64{}
		for _, s := range shelves {
			colIDs = append(colIDs, s.id)
		}
		var added []int64
		for len(colIDs) < cols {
			id, err := a.insertLibraryRowID(`INSERT INTO library_shelves (furniture_id, label, case_count, books_per_case, sort_order) VALUES (?, ?, 1, 8, ?)`,
				furnID, fmt.Sprintf("~col%d", len(colIDs)), 1000+len(colIDs))
			if err != nil {
				for _, id := range added {
					_, _ = a.DB.Exec(`DELETE FROM library_shelves WHERE id = ?`, id)
				}
				return err
			}
			colIDs = append(colIDs, id)
			added = append(added, id)
		}
		if err := a.pivotFurnitureTx(doneKey, cols, len(shelves), bpc, colIDs, rowOf, pls); err != nil {
			for _, id := range added {
				_, _ = a.DB.Exec(`DELETE FROM library_shelves WHERE id = ?`, id)
			}
			return err
		}
		return nil
	}
	return a.setAppSetting(doneKey, "1")
}

type columnPlacement struct {
	id, shelf, caseNum, pos int
}

func (a *App) pivotFurnitureTx(doneKey string, cols, rowCount, bpc int, colIDs []int64, rowOf map[int64]int, pls []columnPlacement) error {
	{
		tx, err := a.DB.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		// Negative positions first so (shelf, case, position) stays unique while moving.
		for _, p := range pls {
			if _, err := tx.Exec(`UPDATE library_placements SET position = ? WHERE id = ?`, -p.id, p.id); err != nil {
				return err
			}
		}
		for _, p := range pls {
			r, ok := rowOf[int64(p.shelf)]
			if !ok {
				continue
			}
			if _, err := tx.Exec(`UPDATE library_placements SET shelf_id = ?, case_num = ? WHERE id = ?`, colIDs[p.caseNum-1], r+1, p.id); err != nil {
				return err
			}
		}
		for _, p := range pls {
			if _, err := tx.Exec(`UPDATE library_placements SET position = ? WHERE id = ?`, p.pos, p.id); err != nil {
				return err
			}
		}
		// Free the labels, then name the columns A, B, C… from the left.
		for _, id := range colIDs {
			if _, err := tx.Exec(`UPDATE library_shelves SET label = ? WHERE id = ?`, fmt.Sprintf("~tmp%d", id), id); err != nil {
				return err
			}
		}
		for i, id := range colIDs {
			if i >= cols {
				if _, err := tx.Exec(`DELETE FROM library_shelves WHERE id = ?`, id); err != nil {
					return err
				}
				continue
			}
			if _, err := tx.Exec(`UPDATE library_shelves SET label = ?, case_count = ?, books_per_case = ?, sort_order = ?, layout = NULL WHERE id = ?`,
				rowLabel(i), rowCount, clampLibraryBooksPerCase(bpc), i, id); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`INSERT INTO app_settings (key, value, updated_at) VALUES (?, '1', CURRENT_TIMESTAMP)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP`, doneKey); err != nil {
			return err
		}
		return tx.Commit()
	}
}
