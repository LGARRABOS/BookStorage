package vision

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

func TestNewProviders(t *testing.T) {
	if _, err := New(Config{}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("empty provider: err=%v, want ErrDisabled", err)
	}
	if _, err := New(Config{Provider: "anthropic"}); err == nil {
		t.Fatal("anthropic without key should fail")
	}
	if _, err := New(Config{Provider: "nope"}); err == nil {
		t.Fatal("unknown provider should fail")
	}
	an, err := New(Config{Provider: "Claude", AnthropicAPIKey: "k"})
	if err != nil || an.Name() != "anthropic" {
		t.Fatalf("claude alias: %v %v", an, err)
	}
	an, err = New(Config{Provider: "ollama"})
	if err != nil || an.Name() != "ollama" {
		t.Fatalf("ollama: %v %v", an, err)
	}
}

func TestDecodeScanNormalizes(t *testing.T) {
	raw := "```json\n" + `{"rows":[{"cases":[]},{"cases":[{"books":[{"title":"  One Piece ","volume":-3,"confidence":"sure"}]}]}],"notes":" ok "}` + "\n```"
	s, err := decodeScan(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Rows) != 2 || len(s.Rows[0].Cases) != 1 || s.Rows[0].Cases[0].Books == nil {
		t.Fatalf("empty row should get one empty case: %+v", s.Rows[0])
	}
	b := s.Rows[1].Cases[0].Books[0]
	if b.Title != "One Piece" || b.Volume != 0 || b.Confidence != ConfidenceLow || s.Notes != "ok" {
		t.Fatalf("not normalized: %+v notes=%q", b, s.Notes)
	}
	if _, err := decodeScan("  "); err == nil {
		t.Fatal("empty answer should fail")
	}
	if _, err := decodeScan("not json"); err == nil {
		t.Fatal("invalid JSON should fail")
	}
}

func TestBuildPromptHints(t *testing.T) {
	p := buildPrompt(2, Hints{KnownTitles: []string{"Naruto", "naruto", "Blacksad"}})
	if !strings.Contains(p, "Naruto") || !strings.Contains(p, "Blacksad") {
		t.Fatalf("known titles missing from prompt")
	}
}

const sampleScan = `{"rows":[{"cases":[{"books":[{"title":"Naruto","volume":3,"confidence":"high"}]}]}],"notes":""}`

func TestOllamaAnalyze(t *testing.T) {
	var got ollamaChatRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(map[string]any{"message": map[string]any{"role": "assistant", "content": sampleScan}})
	}))
	defer srv.Close()

	an := newOllama(Config{OllamaURL: srv.URL + "/", Model: "test-vl"})
	s, err := an.Analyze(context.Background(), []Image{{MediaType: "image/jpeg", Data: []byte("img")}}, Hints{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "test-vl" || got.Stream || got.Format == nil || len(got.Messages) != 1 || len(got.Messages[0].Images) != 1 {
		t.Fatalf("unexpected request: %+v", got)
	}
	if s.Rows[0].Cases[0].Books[0].Title != "Naruto" {
		t.Fatalf("scan=%+v", s)
	}
}

func TestOllamaError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":"model not found"}`)
	}))
	defer srv.Close()
	_, err := newOllama(Config{OllamaURL: srv.URL}).Analyze(context.Background(), []Image{{Data: []byte("x")}}, Hints{})
	if err == nil || !strings.Contains(err.Error(), "model not found") {
		t.Fatalf("err=%v", err)
	}
}

func anthropicServer(t *testing.T, stopReason string, captured *map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/v1/messages") {
			http.NotFound(w, r)
			return
		}
		if captured != nil {
			_ = json.NewDecoder(r.Body).Decode(captured)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-opus-5-5",
			"content":     []any{map[string]any{"type": "text", "text": sampleScan}},
			"stop_reason": stopReason,
			"usage":       map[string]any{"input_tokens": 1, "output_tokens": 1},
		})
	}))
}

func TestAnthropicAnalyze(t *testing.T) {
	var body map[string]any
	srv := anthropicServer(t, "end_turn", &body)
	defer srv.Close()
	an := newAnthropic(Config{AnthropicAPIKey: "test"}, option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
	s, err := an.Analyze(context.Background(), []Image{{MediaType: "image/png", Data: []byte("img")}}, Hints{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Rows[0].Cases[0].Books[0].Volume != 3 {
		t.Fatalf("scan=%+v", s)
	}
	if body["model"] != DefaultAnthropicModel {
		t.Fatalf("model=%v", body["model"])
	}
	if _, ok := body["output_config"]; !ok {
		t.Fatal("output_config (structured output) missing")
	}
}

func TestAnthropicRefusal(t *testing.T) {
	srv := anthropicServer(t, "refusal", nil)
	defer srv.Close()
	an := newAnthropic(Config{AnthropicAPIKey: "test"}, option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
	if _, err := an.Analyze(context.Background(), []Image{{MediaType: "image/png", Data: []byte("img")}}, Hints{}); err == nil {
		t.Fatal("refusal should be an error")
	}
}

func TestOllamaCheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"models":[{"name":"qwen2.5vl:7b","model":"qwen2.5vl:7b"},{"name":"llava:latest","model":"llava:latest"}]}`)
	}))
	defer srv.Close()
	if err := newOllama(Config{OllamaURL: srv.URL}).Check(context.Background()); err != nil {
		t.Fatalf("default model should be found: %v", err)
	}
	if err := newOllama(Config{OllamaURL: srv.URL, Model: "llava"}).Check(context.Background()); err != nil {
		t.Fatalf("implicit :latest should match: %v", err)
	}
	err := newOllama(Config{OllamaURL: srv.URL, Model: "missing"}).Check(context.Background())
	if err == nil || !strings.Contains(err.Error(), "ollama pull missing") {
		t.Fatalf("err=%v", err)
	}
}

func TestAnthropicCheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("X-Api-Key") != "good" && r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/v1/models/"+DefaultAnthropicModel) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"not_found_error","message":"model"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"type":"model","id":"`+DefaultAnthropicModel+`","display_name":"Claude","created_at":"2026-01-01T00:00:00Z"}`)
	}))
	defer srv.Close()
	ok := newAnthropic(Config{AnthropicAPIKey: "good"}, option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
	if err := ok.Check(context.Background()); err != nil {
		t.Fatalf("check: %v", err)
	}
	bad := newAnthropic(Config{AnthropicAPIKey: "bad"}, option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
	if err := bad.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("bad key err=%v", err)
	}
	unknown := newAnthropic(Config{AnthropicAPIKey: "good", Model: "nope"}, option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
	if err := unknown.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "unknown model") {
		t.Fatalf("unknown model err=%v", err)
	}
}

func TestOllamaIdentify(t *testing.T) {
	var got ollamaChatRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		content := `{"items":[{"index":0,"found":true,"title":"Ken Sugimori Works","authors":"Ken Sugimori","kind":"manga","format":"artbook"},{"index":1,"found":false,"title":"","authors":"","kind":"other","format":"volume"}]}`
		_ = json.NewEncoder(w).Encode(map[string]any{"message": map[string]any{"role": "assistant", "content": content}})
	}))
	defer srv.Close()
	ids, err := newOllama(Config{OllamaURL: srv.URL, Model: "m"}).Identify(context.Background(), []Unresolved{
		{SpineText: "KEN SUGIMORI WORKS", Kind: KindManga, Format: FormatArtbook},
		{SpineText: "???", Kind: KindOther},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Messages) != 1 || len(got.Messages[0].Images) != 0 || !strings.Contains(got.Messages[0].Content, "KEN SUGIMORI WORKS") {
		t.Fatalf("request=%+v", got)
	}
	if len(ids) != 2 || !ids[0].Found || ids[0].Title != "Ken Sugimori Works" || ids[0].Format != FormatArtbook || ids[1].Found {
		t.Fatalf("ids=%+v", ids)
	}
}

func TestAnthropicIdentifyWebSearch(t *testing.T) {
	var bodies []map[string]any
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		calls++
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-opus-5-5",
			"usage": map[string]any{"input_tokens": 1, "output_tokens": 1},
		}
		if calls == 1 { // long search loop: paused, resumed by the client
			resp["stop_reason"] = "pause_turn"
			resp["content"] = []any{map[string]any{"type": "text", "text": "Je cherche…"}}
		} else {
			resp["stop_reason"] = "end_turn"
			resp["content"] = []any{
				map[string]any{"type": "text", "text": "D'après le site de l'éditeur :"},
				map[string]any{"type": "text", "text": "```json\n{\"items\":[{\"index\":0,\"found\":true,\"title\":\"Partners 2.0\",\"authors\":\"X\",\"kind\":\"manga\",\"format\":\"volume\"}]}\n```"},
			}
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()
	an := newAnthropic(Config{AnthropicAPIKey: "test"}, option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
	ids, err := an.Identify(context.Background(), []Unresolved{{SpineText: "PARTNERS 2.0 1", Title: "Partners 2.0", Volume: 1, Kind: KindManga}})
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || !ids[0].Found || ids[0].Title != "Partners 2.0" {
		t.Fatalf("ids=%+v", ids)
	}
	if calls != 2 {
		t.Fatalf("pause_turn should be resumed, calls=%d", calls)
	}
	tools, _ := bodies[0]["tools"].([]any)
	if len(tools) != 1 || !strings.HasPrefix(tools[0].(map[string]any)["type"].(string), "web_search") {
		t.Fatalf("tools=%v", bodies[0]["tools"])
	}
	if _, ok := bodies[0]["output_config"]; ok {
		t.Fatal("structured output must not be combined with web search")
	}
	if msgs, _ := bodies[1]["messages"].([]any); len(msgs) != 2 {
		t.Fatalf("resume should send the paused turn back, got %d messages", len(msgs))
	}
}

func TestAnthropicErrorMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low"}}`)
	}))
	defer srv.Close()
	an := newAnthropic(Config{AnthropicAPIKey: "test"}, option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
	_, err := an.Identify(context.Background(), []Unresolved{{Title: "x"}})
	if err == nil || !strings.Contains(err.Error(), "400") || !strings.Contains(err.Error(), "credit balance") {
		t.Fatalf("err=%v", err)
	}
}
