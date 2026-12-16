package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rob121/cannon-ext-ai-chat/api"
)

func TestOpenAITargetKeepsPathPrefix(t *testing.T) {
	host, pattern, err := openAITarget("https://api.groq.com/openai/")
	if err != nil {
		t.Fatal(err)
	}
	if host != "https://api.groq.com" || pattern != "/openai/v1/chat/completions" {
		t.Fatalf("host %s pattern %s", host, pattern)
	}
}

func TestProviderBodies(t *testing.T) {
	messages := []api.Message{
		{Role: "system", Content: "Be brief."},
		{Role: "user", Content: "Hello"},
	}
	openAI, err := openAIBody(messages, "gpt-4o-mini", 100)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(openAI), `"model":"gpt-4o-mini"`) || !strings.Contains(string(openAI), `"role":"system"`) {
		t.Fatalf("openai body %s", openAI)
	}

	anthropic, err := anthropicBody(messages, "claude-sonnet-4-5", 100)
	if err != nil {
		t.Fatal(err)
	}
	var anthropicPayload map[string]any
	if err := json.Unmarshal(anthropic, &anthropicPayload); err != nil {
		t.Fatal(err)
	}
	if anthropicPayload["system"] != "Be brief." {
		t.Fatalf("system not lifted: %#v", anthropicPayload)
	}
	chat, _ := anthropicPayload["messages"].([]any)
	if len(chat) != 1 {
		t.Fatalf("anthropic messages %#v", anthropicPayload["messages"])
	}

	gemini, err := geminiBody(messages, "gemini-2.0-flash", 100)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gemini), `"systemInstruction"`) || !strings.Contains(string(gemini), `"role":"user"`) {
		t.Fatalf("gemini body %s", gemini)
	}
}

func TestProviderText(t *testing.T) {
	text, err := openAIText(map[string]any{
		"choices": []any{map[string]any{"message": map[string]any{"content": " hi "}}},
	})
	if err != nil || text != " hi " {
		t.Fatalf("openai text %q err %v", text, err)
	}
	text, err = anthropicText(map[string]any{
		"content": []any{map[string]any{"type": "text", "text": "one"}, map[string]any{"text": "two"}},
	})
	if err != nil || text != "onetwo" {
		t.Fatalf("anthropic text %q err %v", text, err)
	}
	text, err = geminiText(map[string]any{
		"candidates": []any{map[string]any{"content": map[string]any{"parts": []any{map[string]any{"text": "gem"}}}}},
	})
	if err != nil || text != "gem" {
		t.Fatalf("gemini text %q err %v", text, err)
	}
}

func TestActiveBackendSelection(t *testing.T) {
	settings := aiSettings{Active: providerAnthropic, AnthropicKey: "key", AnthropicModel: "claude", MaxTokens: 10}
	backend, err := settings.activeBackend()
	if err != nil {
		t.Fatal(err)
	}
	if backend.ID != providerAnthropic || backend.Host != "https://api.anthropic.com" || backend.Pattern != "/v1/messages" {
		t.Fatalf("%+v", backend)
	}
	headers := backend.headerFn()
	if headers["x-api-key"] != "key" || headers["anthropic-version"] == "" {
		t.Fatalf("headers %#v", headers)
	}
}
