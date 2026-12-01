package vision

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// DefaultAnthropicModel is used when BOOKSTORAGE_VISION_MODEL is empty.
const DefaultAnthropicModel = "claude-opus-5-5"

type anthropicAnalyzer struct {
	client anthropic.Client
	model  string
}

func newAnthropic(cfg Config, opts ...option.RequestOption) *anthropicAnalyzer {
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = DefaultAnthropicModel
	}
	all := append([]option.RequestOption{
		option.WithAPIKey(cfg.AnthropicAPIKey),
		option.WithRequestTimeout(4 * time.Minute),
	}, opts...)
	return &anthropicAnalyzer{client: anthropic.NewClient(all...), model: model}
}

func (a *anthropicAnalyzer) Name() string { return "anthropic" }

func (a *anthropicAnalyzer) Model() string { return a.model }

// Check validates the API key and the model with a models lookup (no tokens billed).
func (a *anthropicAnalyzer) Check(ctx context.Context) error {
	if _, err := a.client.Models.Get(ctx, a.model, anthropic.ModelGetParams{}); err != nil {
		var apiErr *anthropic.Error
		if errors.As(err, &apiErr) {
			switch apiErr.StatusCode {
			case 401, 403:
				return errors.New("vision: invalid Anthropic API key")
			case 404:
				return fmt.Errorf("vision: unknown model %q", a.model)
			}
			return fmt.Errorf("vision: anthropic API error %d", apiErr.StatusCode)
		}
		return fmt.Errorf("vision: anthropic unreachable: %w", err)
	}
	return nil
}

func (a *anthropicAnalyzer) Analyze(ctx context.Context, images []Image, hints Hints) (*ShelfScan, error) {
	return analyze(ctx, a, images, hints)
}

func (a *anthropicAnalyzer) Identify(ctx context.Context, items []Unresolved) ([]Identification, error) {
	return identify(ctx, a, items)
}

func (a *anthropicAnalyzer) generate(ctx context.Context, images []Image, prompt string, schema map[string]any) (string, error) {
	blocks := make([]anthropic.BetaContentBlockParamUnion, 0, len(images)+1)
	for _, img := range images {
		blocks = append(blocks, anthropic.NewBetaImageBlock(anthropic.BetaBase64ImageSourceParam{
			Data:      base64.StdEncoding.EncodeToString(img.Data),
			MediaType: anthropic.BetaBase64ImageSourceMediaType(img.MediaType),
		}))
	}
	blocks = append(blocks, anthropic.NewBetaTextBlock(prompt))

	msg, err := a.client.Beta.Messages.New(ctx, anthropic.BetaMessageNewParams{
		Model:     a.model,
		MaxTokens: 16000,
		Messages:  []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(blocks...)},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Format: anthropic.BetaJSONOutputFormatParam{Schema: schema},
		},
		// A declined request is served again by a fallback model chosen by the API.
		Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
	})
	if err != nil {
		return "", anthropicError(err)
	}
	switch msg.StopReason {
	case anthropic.BetaStopReasonRefusal:
		return "", errors.New("vision: the model declined to analyse this photo")
	case anthropic.BetaStopReasonMaxTokens:
		return "", errors.New("vision: answer truncated (too many books in one request, try one photo per shelf)")
	}
	var text strings.Builder
	for _, block := range msg.Content {
		if t, ok := block.AsAny().(anthropic.BetaTextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	return text.String(), nil
}

// decodeScan parses the model's JSON answer.
func decodeScan(raw string) (*ShelfScan, error) {
	raw = strings.TrimSpace(raw)
	// Tolerate a fenced block from models without strict structured output.
	raw = strings.TrimPrefix(raw, "```json")
	raw = strings.TrimPrefix(raw, "```")
	raw = strings.TrimSuffix(raw, "```")
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("vision: empty answer")
	}
	var scan ShelfScan
	if err := json.Unmarshal([]byte(raw), &scan); err != nil {
		return nil, fmt.Errorf("vision: invalid JSON answer: %w", err)
	}
	return normalize(&scan), nil
}

// anthropicError keeps the status and the API's own explanation (shown to the user to debug:
// invalid key, no credit left, overloaded…), never the request itself.
func anthropicError(err error) error {
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		msg := strings.TrimSpace(apiErr.Message)
		if len(msg) > 300 {
			msg = msg[:300] + "…"
		}
		if msg != "" {
			return fmt.Errorf("vision: anthropic API error %d: %s", apiErr.StatusCode, msg)
		}
		return fmt.Errorf("vision: anthropic API error %d", apiErr.StatusCode)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("vision: anthropic request timed out")
	}
	return fmt.Errorf("vision: anthropic request: %w", err)
}

// webSearchesPerItem caps the paid web searches of one identification request.
const webSearchesPerItem = 2

// generateWithSearch asks Claude with the web search tool enabled. Citations that come with
// search results do not mix with structured outputs, so the JSON is requested in the prompt
// and extracted from the final text. A long search loop may pause: it is resumed as is.
func (a *anthropicAnalyzer) generateWithSearch(ctx context.Context, prompt string, items int) (string, error) {
	maxUses := int64(items * webSearchesPerItem)
	if maxUses > 20 {
		maxUses = 20
	}
	if maxUses < 2 {
		maxUses = 2
	}
	messages := []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(prompt))}
	for turn := 0; turn < 4; turn++ {
		msg, err := a.client.Beta.Messages.New(ctx, anthropic.BetaMessageNewParams{
			Model:     a.model,
			MaxTokens: 16000,
			Messages:  messages,
			Tools: []anthropic.BetaToolUnionParam{
				{OfWebSearchTool20260209: &anthropic.BetaWebSearchTool20260209Param{MaxUses: anthropic.Int(maxUses)}},
			},
			Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
			Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
		})
		if err != nil {
			return "", anthropicError(err)
		}
		switch msg.StopReason {
		case anthropic.BetaStopReasonPauseTurn:
			messages = append(messages, msg.ToParam())
			continue
		case anthropic.BetaStopReasonRefusal:
			return "", errors.New("vision: the model declined to identify these titles")
		case anthropic.BetaStopReasonMaxTokens:
			return "", errors.New("vision: answer truncated")
		}
		var text strings.Builder
		for _, block := range msg.Content {
			if t, ok := block.AsAny().(anthropic.BetaTextBlock); ok {
				text.WriteString(t.Text)
			}
		}
		return text.String(), nil
	}
	return "", errors.New("vision: web search did not finish")
}
