package server

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func postFurnitureEdit(t *testing.T, app *App, furnitureID int64, form url.Values) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/library/furniture/"+strconv.FormatInt(furnitureID, 10)+"/edit", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.AddCookie(&http.Cookie{Name: "session", Value: mustCreateSession(t, app, 1)})
	req.SetPathValue("id", strconv.FormatInt(furnitureID, 10))
	rec := httptest.NewRecorder()
	app.HandleLibraryFurnitureEdit(rec, req)
	return rec.Code
}

func TestLibraryFurnitureLayout_SaveClampAndReset(t *testing.T) {
	db, s := openTestDB(t)
	tpl := template.Must(template.New("").Parse(`{{ define "library_furniture_edit" }}ok{{ end }}`))
	app := &App{Settings: s, DB: db, TemplatesWeb: tpl, TemplatesMobile: tpl}

	res, err := db.Exec(`INSERT INTO library_furniture (user_id, name, sort_order) VALUES (1, 'Salon', 0)`)
	if err != nil {
		t.Fatal(err)
	}
	fid, _ := res.LastInsertId()
	res, _ = db.Exec(`INSERT INTO library_shelves (furniture_id, label, case_count, books_per_case, sort_order) VALUES (?, 'A', 2, 8, 0)`, fid)
	sid, _ := res.LastInsertId()
	res, _ = db.Exec(`INSERT INTO library_furniture (user_id, name, sort_order) VALUES (1, 'Autre', 1)`)
	otherF, _ := res.LastInsertId()
	res, _ = db.Exec(`INSERT INTO library_shelves (furniture_id, label, case_count, books_per_case, sort_order) VALUES (?, 'A', 1, 8, 0)`, otherF)
	otherS, _ := res.LastInsertId()

	layout := `{"` + strconv.FormatInt(sid, 10) + `":{"x":42.04,"w":5000,"cases":[{"y":30,"h":25.55},{"y":-5,"h":1}]},` +
		`"` + strconv.FormatInt(otherS, 10) + `":{"x":1,"w":30,"cases":[{"y":10,"h":20}]}}`
	if code := postFurnitureEdit(t, app, fid, url.Values{"action": {"save_layout"}, "layout": {layout}}); code != http.StatusNoContent {
		t.Fatalf("save_layout status=%d", code)
	}
	shelves, err := app.listLibraryShelves(int(fid))
	if err != nil || len(shelves) != 1 || shelves[0].Layout == nil {
		t.Fatalf("shelves=%+v err=%v", shelves, err)
	}
	l := shelves[0].Layout
	if l.X != 42 || l.W != libraryLayoutMaxColW || len(l.Cases) != 2 || l.Cases[0].H != 25.6 || l.Cases[1].Y != 0 || l.Cases[1].H != libraryLayoutMinCaseH {
		t.Fatalf("layout not clamped: %+v", l)
	}
	others, _ := app.listLibraryShelves(int(otherF))
	if others[0].Layout != nil {
		t.Fatal("layout leaked to another piece of furniture")
	}

	// Wrong cubby count: the layout is refused and cleared.
	bad := `{"` + strconv.FormatInt(sid, 10) + `":{"x":10,"w":30,"cases":[{"y":10,"h":20}]}}`
	_ = postFurnitureEdit(t, app, fid, url.Values{"action": {"save_layout"}, "layout": {bad}})
	shelves, _ = app.listLibraryShelves(int(fid))
	if shelves[0].Layout != nil {
		t.Fatalf("mismatched layout kept: %+v", shelves[0].Layout)
	}

	if code := postFurnitureEdit(t, app, fid, url.Values{"action": {"save_layout"}, "layout": {"not json"}}); code != http.StatusBadRequest {
		t.Fatalf("bad json status=%d", code)
	}

	_ = postFurnitureEdit(t, app, fid, url.Values{"action": {"save_layout"}, "layout": {layout}})
	if code := postFurnitureEdit(t, app, fid, url.Values{"action": {"reset_layout"}}); code != http.StatusNoContent {
		t.Fatalf("reset status=%d", code)
	}
	shelves, _ = app.listLibraryShelves(int(fid))
	if shelves[0].Layout != nil {
		t.Fatal("reset_layout did not clear the layout")
	}
}
