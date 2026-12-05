package server

import (
	"database/sql"
	"encoding/json"
	"math"
	"strconv"
)

// libraryShelfLayout is the free placement of one shelf (a column of cubbies) inside its
// piece of furniture, set by dragging columns and cubbies in the editor so the drawing
// matches the real bookcase. Units are centimetres in the 3D scene frame: X is the left
// inner edge of the column (0 = default centre), W its inner width. Each cubby, top first,
// has its own Y (height of the board the books stand on) and inner height H.
type libraryShelfLayout struct {
	X     float64             `json:"x"`
	W     float64             `json:"w"`
	Cases []libraryCaseLayout `json:"cases"`
}

type libraryCaseLayout struct {
	Y float64 `json:"y"`
	H float64 `json:"h"`
}

const (
	libraryLayoutMaxCoord = 2000.0 // 20 m: far larger than any real piece of furniture
	libraryLayoutMinCaseH = 4.0
	libraryLayoutMaxCaseH = 200.0
	libraryLayoutMinColW  = 4.0
	libraryLayoutMaxColW  = 400.0
)

func clampLayoutValue(v, lo, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return lo
	}
	v = math.Round(v*10) / 10
	return math.Max(lo, math.Min(hi, v))
}

// sanitizeShelfLayout clamps every value; it returns nil when the layout is unusable.
func sanitizeShelfLayout(l *libraryShelfLayout, caseCount int) *libraryShelfLayout {
	if l == nil || len(l.Cases) == 0 || len(l.Cases) > 50 {
		return nil
	}
	out := &libraryShelfLayout{
		X: clampLayoutValue(l.X, -libraryLayoutMaxCoord, libraryLayoutMaxCoord),
		W: clampLayoutValue(l.W, libraryLayoutMinColW, libraryLayoutMaxColW),
	}
	if caseCount > 0 && len(l.Cases) != caseCount {
		return nil
	}
	for _, c := range l.Cases {
		out.Cases = append(out.Cases, libraryCaseLayout{
			Y: clampLayoutValue(c.Y, 0, libraryLayoutMaxCoord),
			H: clampLayoutValue(c.H, libraryLayoutMinCaseH, libraryLayoutMaxCaseH),
		})
	}
	return out
}

// parseShelfLayout reads the stored JSON; a broken value falls back to nil (the default
// drawing) instead of failing the whole page. When the cubby count changed since, the
// layout is kept as is and the scene spreads the new cubbies over the same span.
func parseShelfLayout(raw sql.NullString) *libraryShelfLayout {
	if !raw.Valid || raw.String == "" {
		return nil
	}
	var l libraryShelfLayout
	if err := json.Unmarshal([]byte(raw.String), &l); err != nil {
		return nil
	}
	return sanitizeShelfLayout(&l, 0)
}

// saveFurnitureLayout stores the layouts posted by the editor ({"<shelf id>": layout|null}).
// Shelves of other furniture are ignored by the WHERE clause.
func (a *App) saveFurnitureLayout(furnitureID int, payload string) error {
	var in map[string]*libraryShelfLayout
	if err := json.Unmarshal([]byte(payload), &in); err != nil {
		return err
	}
	shelves, err := a.listLibraryShelves(furnitureID)
	if err != nil {
		return err
	}
	byID := map[string]libraryShelfRow{}
	for _, s := range shelves {
		byID[strconv.Itoa(s.ID)] = s
	}
	for id, l := range in {
		s, ok := byID[id]
		if !ok {
			continue
		}
		var val any
		if clean := sanitizeShelfLayout(l, s.CaseCount); clean != nil {
			b, err := json.Marshal(clean)
			if err != nil {
				return err
			}
			val = string(b)
		}
		if _, err := a.DB.Exec(
			`UPDATE library_shelves SET layout = ? WHERE id = ? AND furniture_id = ?`,
			val, s.ID, furnitureID,
		); err != nil {
			return err
		}
	}
	return nil
}
