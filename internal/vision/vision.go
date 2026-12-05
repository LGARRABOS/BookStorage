// Package vision analyses photos of a physical bookcase with a vision-capable model
// and returns its structure (rows of cubbies) and the spines read in each cubby.
//
// Two providers are available, selected with BOOKSTORAGE_VISION_PROVIDER:
//   - "anthropic": Claude through the Messages API (best spine reading, needs an API key);
//   - "ollama": a local vision model served by Ollama (private, less accurate on small text).
package vision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Confidence levels returned for each spine.
const (
	ConfidenceHigh   = "high"
	ConfidenceMedium = "medium"
	ConfidenceLow    = "low"
)

// Kinds of volume, used to pick the collection a new volume goes to.
const (
	KindManga = "manga" // manga, webtoon, light novel and their artbooks
	KindBD    = "bd"    // bande dessinée, comics and their artbooks
	KindOther = "other" // novels, essays, anything else
)

// Formats of a volume.
const (
	FormatVolume  = "volume"
	FormatOneShot = "one_shot"
	FormatOmnibus = "omnibus"
	FormatArtbook = "artbook"
)

// Book is one spine read on the photo.
type Book struct {
	// Title is the series (or book) the spine belongs to, identified from everything visible:
	// series name, volume title, authors, publisher, collection design, neighbouring spines.
	Title string `json:"title"`
	// SpineText is the main text actually printed on the spine (may be a volume title or authors only).
	SpineText string `json:"spine_text"`
	// Volume is the tome number read on the spine, 0 when unreadable / absent.
	Volume int `json:"volume"`
	// Kind is "manga", "bd" or "other".
	Kind string `json:"kind"`
	// Format is "volume", "one_shot", "omnibus" or "artbook".
	Format string `json:"format"`
	// Confidence is "high", "medium" or "low".
	Confidence string `json:"confidence"`
}

// Case is one cubby, books listed left to right.
type Case struct {
	Books []Book `json:"books"`
}

// Row is one shelf level, cubbies listed left to right.
type Row struct {
	Cases []Case `json:"cases"`
}

// ShelfScan is the analysis of one bookcase. Rows are listed top to bottom.
type ShelfScan struct {
	Rows  []Row  `json:"rows"`
	Notes string `json:"notes"`
}

// Image is one uploaded photo.
type Image struct {
	MediaType string // image/jpeg, image/png, image/webp
	Data      []byte
}

// Hints help the model: series the user already owns are the most likely spines.
type Hints struct {
	KnownTitles []string
}

// Analyzer analyses bookcase photos.
type Analyzer interface {
	// Name is a short label for logs and the UI ("anthropic", "ollama").
	Name() string
	Analyze(ctx context.Context, images []Image, hints Hints) (*ShelfScan, error)
	// Identify names, from the model's own knowledge, spines no catalogue API recognised (text only).
	Identify(ctx context.Context, items []Unresolved) ([]Identification, error)
	// Check verifies the provider is reachable and the model available, without analysing anything.
	Check(ctx context.Context) error
	// Model is the model name actually used.
	Model() string
}

// Config selects and configures a provider.
type Config struct {
	Provider        string
	Model           string
	AnthropicAPIKey string
	OllamaURL       string
}

// ErrDisabled is returned by New when no provider is configured.
var ErrDisabled = errors.New("vision: no provider configured")

// ErrInvalidKey is returned by Check when Anthropic refuses the API key.
var ErrInvalidKey = errors.New("vision: invalid Anthropic API key")

// New builds the analyzer for cfg. It returns ErrDisabled when cfg.Provider is empty.
func New(cfg Config) (Analyzer, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Provider)) {
	case "":
		return nil, ErrDisabled
	case "anthropic", "claude":
		if strings.TrimSpace(cfg.AnthropicAPIKey) == "" {
			return nil, errors.New("vision: BOOKSTORAGE_ANTHROPIC_API_KEY is required for the anthropic provider")
		}
		return newAnthropic(cfg), nil
	case "ollama":
		return newOllama(cfg), nil
	default:
		return nil, fmt.Errorf("vision: unknown provider %q (expected anthropic or ollama)", cfg.Provider)
	}
}

// MaxImages is the maximum number of photos analysed in one request.
const MaxImages = 10

// maxKnownTitles caps the collection hint sent with the prompt.
const maxKnownTitles = 400

func buildPrompt(n int, hints Hints) string {
	var b strings.Builder
	b.WriteString("You are looking at ")
	if n > 1 {
		fmt.Fprintf(&b, "%d photos of the same piece of furniture: either the whole bookcase, or close-ups of parts of it. Close-ups are usually given column by column, from LEFT to RIGHT (each photo showing one vertical column of cubbies, top to bottom). Put each part at its place in the grid of the whole furniture: a column photographed alone becomes the next cubby to the right in every row it spans.", n)
	} else {
		b.WriteString("a photo of a bookcase (manga, comics, books).")
	}
	b.WriteString(`

Describe the furniture and what is on it:
- "rows": the shelf levels, from TOP to BOTTOM. Count every level, including empty ones.
- For each row, "cases": the cubbies (compartments separated by vertical dividers), from LEFT to RIGHT. A shelf without vertical dividers is one single case. Include empty cubbies with an empty "books" list.
- For each case, "books": every spine you can see, from LEFT to RIGHT, one entry per physical volume.
  - "spine_text": the main text printed on the spine, as you read it (without the volume number). Some spines only show the volume's own title, or the authors / illustrator, and not the series name: copy what is written.
  - "title": the SERIES the volume belongs to (or the book title for a standalone book), without the volume number. Identify it from everything you can see: series name, volume title, authors, publisher logo, collection design and colours, neighbouring spines of the same series. Use the title of the French edition when you know it. If you cannot identify the series, repeat "spine_text". If a spine is unreadable, use empty strings but still list it.
  - "volume": the volume number printed on the spine, or 0 if there is none or you cannot read it.
  - "kind": "manga" for manga, manhwa, webtoons, light novels and their artbooks; "bd" for bandes dessinées, comics, graphic novels and their artbooks; "other" for novels and any other book.
  - "format": "artbook" for art books / illustration books / guide books, "one_shot" for a standalone single volume, "omnibus" for a multi-volume edition (intégrale, perfect, deluxe), otherwise "volume".
  - "confidence": "high" when you clearly identified the series and read the number, "medium" when partly read or inferred from neighbours or design, "low" when guessed.
- If several close-ups show the same cubby, do not list its books twice.
- "notes": one short sentence about anything uncertain (glare, cropped shelf...), or an empty string.

Do not invent volumes you cannot see. Volumes of a series usually stand next to each other in increasing order: use that to read partly hidden numbers, with "medium" confidence.`)
	titles := dedupeTitles(hints.KnownTitles)
	if len(titles) > 0 {
		b.WriteString("\n\nThe owner's collection contains these series; spines most likely belong to them (write the title exactly as listed when it matches):\n")
		for _, t := range titles {
			b.WriteString("- ")
			b.WriteString(t)
			b.WriteString("\n")
		}
	}
	return b.String()
}

func dedupeTitles(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, t := range in {
		t = strings.TrimSpace(t)
		k := strings.ToLower(t)
		if t == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, t)
		if len(out) >= maxKnownTitles {
			break
		}
	}
	return out
}

// scanSchema is the JSON schema both providers must follow.
func scanSchema() map[string]any {
	book := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"spine_text": map[string]any{"type": "string"},
			"title":      map[string]any{"type": "string"},
			"volume":     map[string]any{"type": "integer"},
			"kind":       map[string]any{"type": "string", "enum": []string{KindManga, KindBD, KindOther}},
			"format":     map[string]any{"type": "string", "enum": []string{FormatVolume, FormatOneShot, FormatOmnibus, FormatArtbook}},
			"confidence": map[string]any{"type": "string", "enum": []string{ConfidenceHigh, ConfidenceMedium, ConfidenceLow}},
		},
		"required":             []string{"spine_text", "title", "volume", "kind", "format", "confidence"},
		"additionalProperties": false,
	}
	cs := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"books": map[string]any{"type": "array", "items": book},
		},
		"required":             []string{"books"},
		"additionalProperties": false,
	}
	row := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"cases": map[string]any{"type": "array", "items": cs},
		},
		"required":             []string{"cases"},
		"additionalProperties": false,
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"rows":  map[string]any{"type": "array", "items": row},
			"notes": map[string]any{"type": "string"},
		},
		"required":             []string{"rows", "notes"},
		"additionalProperties": false,
	}
}

// normalize cleans a decoded scan: clamps sizes, fixes confidences, drops absurd values.
func normalize(s *ShelfScan) *ShelfScan {
	if s == nil {
		return &ShelfScan{}
	}
	const maxRows, maxCases, maxBooks = 20, 30, 150
	if len(s.Rows) > maxRows {
		s.Rows = s.Rows[:maxRows]
	}
	for ri := range s.Rows {
		r := &s.Rows[ri]
		if len(r.Cases) == 0 {
			r.Cases = []Case{{}}
		}
		if len(r.Cases) > maxCases {
			r.Cases = r.Cases[:maxCases]
		}
		for ci := range r.Cases {
			c := &r.Cases[ci]
			if len(c.Books) > maxBooks {
				c.Books = c.Books[:maxBooks]
			}
			for bi := range c.Books {
				bk := &c.Books[bi]
				bk.Title = strings.TrimSpace(bk.Title)
				bk.SpineText = strings.TrimSpace(bk.SpineText)
				if bk.Title == "" {
					bk.Title = bk.SpineText
				}
				bk.Kind = normalizeKind(bk.Kind)
				bk.Format = normalizeFormat(bk.Format)
				if bk.Volume < 0 || bk.Volume > 9999 {
					bk.Volume = 0
				}
				switch bk.Confidence {
				case ConfidenceHigh, ConfidenceMedium, ConfidenceLow:
				default:
					bk.Confidence = ConfidenceLow
				}
			}
			if c.Books == nil {
				c.Books = []Book{}
			}
		}
	}
	s.Notes = strings.TrimSpace(s.Notes)
	return s
}

func normalizeKind(k string) string {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case KindBD, "comics", "comic":
		return KindBD
	case KindOther, "book", "novel":
		return KindOther
	default:
		return KindManga
	}
}

func normalizeFormat(f string) string {
	switch strings.ToLower(strings.TrimSpace(f)) {
	case FormatOneShot, "one-shot", "oneshot":
		return FormatOneShot
	case FormatOmnibus:
		return FormatOmnibus
	case FormatArtbook, "art_book", "guide":
		return FormatArtbook
	default:
		return FormatVolume
	}
}

// generator is what each provider implements: one structured call, optional images.
type generator interface {
	generate(ctx context.Context, images []Image, prompt string, schema map[string]any) (string, error)
}

func analyze(ctx context.Context, g generator, images []Image, hints Hints) (*ShelfScan, error) {
	if len(images) == 0 {
		return nil, errors.New("vision: no image")
	}
	if len(images) > MaxImages {
		images = images[:MaxImages]
	}
	raw, err := g.generate(ctx, images, buildPrompt(len(images), hints), scanSchema())
	if err != nil {
		return nil, err
	}
	return decodeScan(raw)
}

// ---------- last-resort identification ----------

// MaxUnresolved caps one identification request.
const MaxUnresolved = 80

// Unresolved is a spine no collection entry nor catalogue API matched.
type Unresolved struct {
	SpineText string `json:"spine_text"`
	Title     string `json:"title"`
	Volume    int    `json:"volume"`
	Kind      string `json:"kind"`
	Format    string `json:"format"`
}

// Identification is the model's answer for one Unresolved item (same index).
type Identification struct {
	Index   int    `json:"index"`
	Found   bool   `json:"found"`
	Title   string `json:"title"`
	Authors string `json:"authors"`
	Kind    string `json:"kind"`
	Format  string `json:"format"`
}

func identifySchema() map[string]any {
	item := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"index":   map[string]any{"type": "integer"},
			"found":   map[string]any{"type": "boolean"},
			"title":   map[string]any{"type": "string"},
			"authors": map[string]any{"type": "string"},
			"kind":    map[string]any{"type": "string", "enum": []string{KindManga, KindBD, KindOther}},
			"format":  map[string]any{"type": "string", "enum": []string{FormatVolume, FormatOneShot, FormatOmnibus, FormatArtbook}},
		},
		"required":             []string{"index", "found", "title", "authors", "kind", "format"},
		"additionalProperties": false,
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"items": map[string]any{"type": "array", "items": item},
		},
		"required":             []string{"items"},
		"additionalProperties": false,
	}
}

// searchGenerator is implemented by providers that can search the web (Claude): the last-resort
// identification then checks unknown titles online instead of answering from memory only.
type searchGenerator interface {
	generateWithSearch(ctx context.Context, prompt string, items int) (string, error)
}

// decodeItemsJSON finds the {"items": [...]} object in a model answer, even when it is
// wrapped in a code fence or preceded by some text.
func decodeItemsJSON(raw string, out any) bool {
	for i := 0; i < len(raw); i++ {
		if raw[i] != '{' {
			continue
		}
		var probe map[string]json.RawMessage
		dec := json.NewDecoder(strings.NewReader(raw[i:]))
		if dec.Decode(&probe) != nil {
			continue
		}
		if _, ok := probe["items"]; !ok {
			continue
		}
		b, _ := json.Marshal(probe)
		return json.Unmarshal(b, out) == nil
	}
	return false
}

func buildIdentifyPrompt(items []Unresolved, web bool) string {
	var b strings.Builder
	b.WriteString(`These book spines were read on a photo of a personal bookcase (mostly manga and bandes dessinées, but also artbooks and other books). Online catalogues (AniList, MangaDex, Open Library) did not recognise them.

`)
	if web {
		b.WriteString(`You can search the web. Search for every title you do not recognise with certainty (French publishers' sites such as Kana, Ki-oon, Pika, Glénat, Dargaud, Delcourt, Kurokawa, or bookshops), then identify the published work:`)
	} else {
		b.WriteString(`For each item, use your own knowledge to identify the published work:`)
	}
	b.WriteString(`
- "found": true only if you recognise (or found online) a real published book or series; false otherwise (do not invent).
- "title": the series or book title, preferably as published in French, without the volume number.
- "authors": the author(s) / illustrator(s) if you know them, otherwise an empty string.
- "kind": "manga", "bd" or "other" (same meaning as below).
- "format": "artbook", "one_shot", "omnibus" or "volume".
Return one entry per item, with the same "index".

Items (kind: manga = manga/webtoon/light novel, bd = bande dessinée/comics, other = anything else):
`)
	for i, it := range items {
		fmt.Fprintf(&b, "%d. spine text: %q; first guess: %q; volume: %d; kind: %s; format: %s\n", i, it.SpineText, it.Title, it.Volume, it.Kind, it.Format)
	}
	if web {
		b.WriteString(`
When you are done, answer with only this JSON object and no other text:
{"items":[{"index":0,"found":true,"title":"...","authors":"...","kind":"manga","format":"volume"}]}`)
	}
	return b.String()
}

func identify(ctx context.Context, g generator, items []Unresolved) ([]Identification, error) {
	if len(items) == 0 {
		return nil, nil
	}
	if len(items) > MaxUnresolved {
		items = items[:MaxUnresolved]
	}
	var raw string
	var err error
	if sg, ok := g.(searchGenerator); ok {
		raw, err = sg.generateWithSearch(ctx, buildIdentifyPrompt(items, true), len(items))
	} else {
		raw, err = g.generate(ctx, nil, buildIdentifyPrompt(items, false), identifySchema())
	}
	if err != nil {
		return nil, err
	}
	var out struct {
		Items []Identification `json:"items"`
	}
	if !decodeItemsJSON(raw, &out) {
		return nil, errors.New("vision: invalid JSON answer")
	}
	res := make([]Identification, 0, len(out.Items))
	for _, id := range out.Items {
		if id.Index < 0 || id.Index >= len(items) {
			continue
		}
		id.Title = strings.TrimSpace(id.Title)
		id.Authors = strings.TrimSpace(id.Authors)
		id.Kind = normalizeKind(id.Kind)
		id.Format = normalizeFormat(id.Format)
		if id.Title == "" {
			id.Found = false
		}
		res = append(res, id)
	}
	return res, nil
}
