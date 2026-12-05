package server

import (
	"testing"
)

func TestConvertLibraryToColumns(t *testing.T) {
	db, s := openTestDB(t)
	app := &App{Settings: s, DB: db}
	// Old meaning: 2 horizontal shelves (A: 3 cubbies, B: 2 cubbies), stacked.
	for _, q := range []string{
		`INSERT INTO library_furniture (id, user_id, name, sort_order) VALUES (1, 1, 'Kallax', 0)`,
		`INSERT INTO library_shelves (id, furniture_id, label, case_count, books_per_case, sort_order, layout) VALUES (10, 1, 'A', 3, 8, 0, '{"y":0}'), (11, 1, 'B', 2, 12, 1, NULL)`,
		`INSERT INTO manga_phys_works (id, title, tome, status, manga_type, user_id, updated_at) VALUES (1, 'X', 1, 'En cours', 'Manga', 1, CURRENT_TIMESTAMP), (2, 'X', 2, 'En cours', 'Manga', 1, CURRENT_TIMESTAMP), (3, 'X', 3, 'En cours', 'Manga', 1, CURRENT_TIMESTAMP), (4, 'X', 4, 'En cours', 'Manga', 1, CURRENT_TIMESTAMP)`,
		// A1-1, A3-1, A3-2, B2-1
		`INSERT INTO library_placements (user_id, shelf_id, case_num, position, media_kind, work_id, volume) VALUES
			(1, 10, 1, 1, 'manga', 1, 1), (1, 10, 3, 1, 'manga', 2, 2), (1, 10, 3, 2, 'manga', 3, 3), (1, 11, 2, 1, 'manga', 4, 4)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	app.ConvertLibraryToColumns()
	app.ConvertLibraryToColumns() // once only

	rows, err := db.Query(`SELECT label, case_count, books_per_case, sort_order, COALESCE(layout, '') FROM library_shelves WHERE furniture_id = 1 ORDER BY sort_order`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var label, layout string
		var cc, bpc, so int
		_ = rows.Scan(&label, &cc, &bpc, &so, &layout)
		if cc != 2 || bpc != 12 || layout != "" {
			t.Errorf("column %s: cases=%d bpc=%d layout=%q", label, cc, bpc, layout)
		}
		got = append(got, label)
	}
	_ = rows.Close()
	if len(got) != 3 || got[0] != "A" || got[1] != "B" || got[2] != "C" {
		t.Fatalf("columns=%v", got)
	}
	where := func(work int) string {
		var label string
		var cn, pos int
		_ = db.QueryRow(`SELECT s.label, p.case_num, p.position FROM library_placements p JOIN library_shelves s ON s.id = p.shelf_id WHERE p.work_id = ?`, work).Scan(&label, &cn, &pos)
		return formatPlacementCode(label, cn, pos)
	}
	// Row r / cubby c -> column c / cubby r (same physical spot).
	for work, want := range map[int]string{1: "A1-1", 2: "C1-1", 3: "C1-2", 4: "B2-1"} {
		if got := where(work); got != want {
			t.Errorf("work %d at %s, want %s", work, got, want)
		}
	}

	// Furniture created afterwards (already in columns) is left alone.
	if _, err := db.Exec(`INSERT INTO library_furniture (id, user_id, name, sort_order) VALUES (2, 1, 'Billy', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO library_shelves (furniture_id, label, case_count, books_per_case, sort_order) VALUES (2, 'A', 6, 8, 0)`); err != nil {
		t.Fatal(err)
	}
	app.ConvertLibraryToColumns()
	var n, cc int
	_ = db.QueryRow(`SELECT COUNT(*), MAX(case_count) FROM library_shelves WHERE furniture_id = 2`).Scan(&n, &cc)
	if n != 1 || cc != 6 {
		t.Fatalf("new furniture changed: shelves=%d cases=%d", n, cc)
	}
}

func TestScanToColumns(t *testing.T) {
	book := func(title string) scanBookOut { return scanBookOut{ReadTitle: title, Status: scanStatusUnknown} }
	// Photo levels: top level has 2 cubbies, bottom level 1.
	res := scanResult{Rows: []scanRowOut{
		{Label: "A", Cases: []scanCaseOut{{Books: []scanBookOut{book("a1")}}, {Books: []scanBookOut{book("a2")}}}},
		{Label: "B", Cases: []scanCaseOut{{Books: []scanBookOut{book("b1")}}}},
	}}
	scanToColumns(&res)
	scanToColumns(&res) // no-op the second time
	if !res.Columns || len(res.Rows) != 2 || res.Rows[1].Label != "B" {
		t.Fatalf("columns=%+v", res.Rows)
	}
	c0, c1 := res.Rows[0].Cases, res.Rows[1].Cases
	if len(c0) != 2 || c0[0].Books[0].ReadTitle != "a1" || c0[1].Books[0].ReadTitle != "b1" {
		t.Fatalf("column A=%+v", c0)
	}
	if len(c1) != 2 || c1[0].Books[0].ReadTitle != "a2" || len(c1[1].Books) != 0 {
		t.Fatalf("column B=%+v", c1)
	}
}
