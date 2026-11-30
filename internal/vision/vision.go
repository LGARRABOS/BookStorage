// Package vision analyses photos of a physical bookcase with a vision-capable model
// and returns its structure (rows of cubbies) and the spines read in each cubby.
//
// Two providers are available, selected with BOOKSTORAGE_VISION_PROVIDER:
//   - "anthropic": Claude through the Messages API (best spine reading, needs an API key);
//   - "ollama": a local vision model served by Ollama (private, less accurate on small text).
package vision

import (
	"context"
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

// Book is one spine read on the photo.
type Book struct {
	// Title as read on the spine (series name, without the tome number).
	Title string `json:"title"`
	// Volume is the tome number read on the spine, 0 when unreadable / absent.
	Volume int `json:"volume"`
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
const MaxImages = 6

// maxKnownTitles caps the collection hint sent with the prompt.
const maxKnownTitles = 400

func buildPrompt(n int, hints Hints) string {
	var b strings.Builder
	b.WriteString("You are looking at ")
	if n > 1 {
		fmt.Fprintf(&b, "%d photos of the same piece of furniture: either the whole bookcase, or close-ups of its shelves given from top to bottom.", n)
	} else {
		b.WriteString("a photo of a bookcase (manga, comics, books).")
	}
	b.WriteString(`

Describe the furniture and what is on it:
- "rows": the shelf levels, from TOP to BOTTOM. Count every level, including empty ones.
- For each row, "cases": the cubbies (compartments separated by vertical dividers), from LEFT to RIGHT. A shelf without vertical dividers is one single case. Include empty cubbies with an empty "books" list.
- For each case, "books": every spine you can see, from LEFT to RIGHT, one entry per physical volume.
  - "title": the series or book title as printed on the spine, without the volume number. If a spine is unreadable, use an empty string but still list it.
  - "volume": the volume number printed on the spine, or 0 if there is none or you cannot read it.
  - "confidence": "high" when you clearly read both title and number, "medium" when partly read or inferred from neighbours of the same series, "low" when guessed.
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
			"title":      map[string]any{"type": "string"},
			"volume":     map[string]any{"type": "integer"},
			"confidence": map[string]any{"type": "string", "enum": []string{ConfidenceHigh, ConfidenceMedium, ConfidenceLow}},
		},
		"required":             []string{"title", "volume", "confidence"},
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
