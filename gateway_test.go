package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rob121/cannon-ext-ai-chat/api"
)

func TestGatewayOpenAIAndAnthropic(t *testing.T) {
	var seen []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, r.URL.Path+" "+r.Header.Get("Authorization")+" "+r.Header.Get("x-api-key")+" "+string(body))
		switch {
		case strings.Contains(r.URL.Path, "chat/completions"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{"message": map[string]any{"content": "openai says hi"}}},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"content": []any{map[string]any{"text": "claude says hi"}},
			})
		}
	}))
	defer upstream.Close()

	gate := newGateway(upstream.Client())
	openAI, err := openAIBackend("OpenAI", upstream.URL, "sk-test", "gpt-4o-mini", 50)
	if err != nil {
		t.Fatal(err)
	}
	text, err := gate.complete(context.Background(), openAI, []api.Message{{Role: "user", Content: "Hi"}})
	if err != nil || text != "openai says hi" {
		t.Fatalf("openai text %q err %v seen %#v", text, err, seen)
	}

	anthropic := anthropicBackend(upstream.URL, "ant-key", "claude-sonnet-4-5", 50)
	text, err = gate.complete(context.Background(), anthropic, []api.Message{{Role: "user", Content: "Hi"}})
	if err != nil || text != "claude says hi" {
		t.Fatalf("anthropic text %q err %v seen %#v", text, err, seen)
	}
	if !strings.Contains(seen[0], "/v1/chat/completions") || !strings.Contains(seen[0], "Bearer sk-test") {
		t.Fatalf("openai request %s", seen[0])
	}
	if !strings.Contains(seen[1], "/v1/messages") || !strings.Contains(seen[1], "ant-key") {
		t.Fatalf("anthropic request %s", seen[1])
	}
}

func TestGatewayReportsProviderError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"message":"Project does not have access to model gpt-4o-mini","type":"invalid_request_error","code":"model_not_found"}}`))
	}))
	defer upstream.Close()

	gate := newGateway(upstream.Client())
	backend, err := openAIBackend("OpenAI", upstream.URL, "sk-test", "gpt-4o-mini", 20)
	if err != nil {
		t.Fatal(err)
	}
	_, err = gate.complete(context.Background(), backend, []api.Message{{Role: "user", Content: "Hi"}})
	if err == nil || !strings.Contains(err.Error(), "does not have access to model gpt-4o-mini") {
		t.Fatalf("err %v", err)
	}
}

func TestGatewayGeminiQueryAndModel(t *testing.T) {
	var path, key string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		key = r.URL.Query().Get("key")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []any{map[string]any{"content": map[string]any{"parts": []any{map[string]any{"text": "gemini says hi"}}}}},
		})
	}))
	defer upstream.Close()

	gate := newGateway(upstream.Client())
	backend := geminiBackend(upstream.URL, "gem-key", "gemini-2.0-flash", 40)
	text, err := gate.complete(context.Background(), backend, []api.Message{{Role: "user", Content: "Hi"}})
	if err != nil || text != "gemini says hi" {
		t.Fatalf("text %q err %v path %s", text, err, path)
	}
	if path != "/v1beta/models/gemini-2.0-flash:generateContent" || key != "gem-key" {
		t.Fatalf("path %s key %s", path, key)
	}
}
