package vision

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultOllamaModel is used when BOOKSTORAGE_VISION_MODEL is empty.
const DefaultOllamaModel = "qwen2.5vl:7b"

// DefaultOllamaURL is used when BOOKSTORAGE_OLLAMA_URL is empty.
const DefaultOllamaURL = "http://127.0.0.1:11434"

type ollamaAnalyzer struct {
	baseURL string
	model   string
	http    *http.Client
}

func newOllama(cfg Config) *ollamaAnalyzer {
	base := strings.TrimRight(strings.TrimSpace(cfg.OllamaURL), "/")
	if base == "" {
		base = DefaultOllamaURL
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = DefaultOllamaModel
	}
	// Local models can be slow on CPU: allow a generous timeout.
	return &ollamaAnalyzer{baseURL: base, model: model, http: &http.Client{Timeout: 8 * time.Minute}}
}

func (o *ollamaAnalyzer) Name() string { return "ollama" }

func (o *ollamaAnalyzer) Model() string { return o.model }

// Check verifies the Ollama server answers and the model has been pulled.
func (o *ollamaAnalyzer) Check(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.baseURL+"/api/tags", nil)
	if err != nil {
		return err
	}
	resp, err := o.http.Do(req)
	if err != nil {
		return fmt.Errorf("vision: ollama unreachable at %s: %w", o.baseURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("vision: ollama error %d at %s", resp.StatusCode, o.baseURL)
	}
	var tags struct {
		Models []struct {
			Name  string `json:"name"`
			Model string `json:"model"`
		} `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&tags); err != nil {
		return fmt.Errorf("vision: unexpected ollama answer: %w", err)
	}
	want := o.model
	if !strings.Contains(want, ":") {
		want += ":latest"
	}
	for _, m := range tags.Models {
		if m.Name == o.model || m.Name == want || m.Model == o.model || m.Model == want {
			return nil
		}
	}
	return fmt.Errorf("vision: model %q is not installed on the Ollama server (run: ollama pull %s)", o.model, o.model)
}

type ollamaMessage struct {
	Role    string   `json:"role"`
	Content string   `json:"content"`
	Images  []string `json:"images,omitempty"`
}

type ollamaChatRequest struct {
	Model    string          `json:"model"`
	Messages []ollamaMessage `json:"messages"`
	Stream   bool            `json:"stream"`
	Format   map[string]any  `json:"format"`
	Options  map[string]any  `json:"options,omitempty"`
}

type ollamaChatResponse struct {
	Message struct {
		Content string `json:"content"`
	} `json:"message"`
	Error string `json:"error"`
}

func (o *ollamaAnalyzer) Analyze(ctx context.Context, images []Image, hints Hints) (*ShelfScan, error) {
	return analyze(ctx, o, images, hints)
}

func (o *ollamaAnalyzer) Identify(ctx context.Context, items []Unresolved) ([]Identification, error) {
	return identify(ctx, o, items)
}

func (o *ollamaAnalyzer) generate(ctx context.Context, images []Image, prompt string, schema map[string]any) (string, error) {
	enc := make([]string, 0, len(images))
	for _, img := range images {
		enc = append(enc, base64.StdEncoding.EncodeToString(img.Data))
	}
	body, err := json.Marshal(ollamaChatRequest{
		Model: o.model,
		Messages: []ollamaMessage{{
			Role:    "user",
			Content: prompt + "\n\nAnswer with the JSON object only.",
			Images:  enc,
		}},
		Stream:  false,
		Format:  schema,
		Options: map[string]any{"temperature": 0},
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.baseURL+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := o.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("vision: ollama unreachable at %s: %w", o.baseURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", fmt.Errorf("vision: ollama read: %w", err)
	}
	var out ollamaChatResponse
	_ = json.Unmarshal(data, &out)
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(out.Error)
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return "", fmt.Errorf("vision: ollama error %d: %s", resp.StatusCode, msg)
	}
	return out.Message.Content, nil
}
