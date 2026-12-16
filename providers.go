package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/rob121/cannon-ext-ai-chat/api"
)

const (
	providerOpenAI     = "openai"
	providerAnthropic  = "anthropic"
	providerGemini     = "gemini"
	providerCompatible = "compatible"
)

type aiBackend struct {
	ID            string
	Label         string
	Host          string
	Pattern       string
	APIKey        string
	Model         string
	MaxTokens     int
	buildBody     func(messages []api.Message, model string, maxTokens int) ([]byte, error)
	readText      func(data map[string]any) (string, error)
	headerFn      func() map[string]string
	paramFn       func() map[string]string
	queryFn       func() url.Values
	ModelExplicit bool
}

func openAIBackend(label, baseURL, apiKey, model string, maxTokens int) (aiBackend, error) {
	host, pattern, err := openAITarget(baseURL)
	if err != nil {
		return aiBackend{}, err
	}
	return aiBackend{
		ID:        providerOpenAI,
		Label:     label,
		Host:      host,
		Pattern:   pattern,
		APIKey:    apiKey,
		Model:     model,
		MaxTokens: maxTokens,
		buildBody: openAIBody,
		readText:  openAIText,
		headerFn: func() map[string]string {
			return map[string]string{"Authorization": "Bearer " + apiKey}
		},
	}, nil
}

func anthropicBackend(baseURL, apiKey, model string, maxTokens int) aiBackend {
	return aiBackend{
		ID:        providerAnthropic,
		Label:     "Anthropic",
		Host:      originOnly(baseURL, "https://api.anthropic.com"),
		Pattern:   "/v1/messages",
		APIKey:    apiKey,
		Model:     model,
		MaxTokens: maxTokens,
		buildBody: anthropicBody,
		readText:  anthropicText,
		headerFn: func() map[string]string {
			return map[string]string{
				"x-api-key":         apiKey,
				"anthropic-version": "2023-06-01",
			}
		},
	}
}

func geminiBackend(baseURL, apiKey, model string, maxTokens int) aiBackend {
	return aiBackend{
		ID:        providerGemini,
		Label:     "Gemini",
		Host:      originOnly(baseURL, "https://generativelanguage.googleapis.com"),
		Pattern:   "/v1beta/models/{{.Model}}:generateContent",
		APIKey:    apiKey,
		Model:     model,
		MaxTokens: maxTokens,
		buildBody: geminiBody,
		readText:  geminiText,
		paramFn: func() map[string]string {
			return map[string]string{"Model": model}
		},
		queryFn: func() url.Values {
			return url.Values{"key": {apiKey}}
		},
	}
}

func originOnly(baseURL, fallback string) string {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return fallback
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return strings.TrimRight(baseURL, "/")
	}
	return parsed.Scheme + "://" + parsed.Host
}

func openAITarget(baseURL string) (host, pattern string, err error) {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		baseURL = "https://api.openai.com"
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", "", fmt.Errorf("AI base URL must include a scheme and host")
	}
	prefix := strings.TrimRight(parsed.Path, "/")
	return parsed.Scheme + "://" + parsed.Host, prefix + "/v1/chat/completions", nil
}

func openAIBody(messages []api.Message, model string, maxTokens int) ([]byte, error) {
	payload := map[string]any{
		"model":      model,
		"messages":   messages,
		"max_tokens": maxTokens,
	}
	return json.Marshal(payload)
}

func anthropicBody(messages []api.Message, model string, maxTokens int) ([]byte, error) {
	system := []string{}
	chat := make([]api.Message, 0, len(messages))
	for _, message := range messages {
		if message.Role == "system" {
			system = append(system, message.Content)
			continue
		}
		role := message.Role
		if role != "user" && role != "assistant" {
			role = "user"
		}
		chat = append(chat, api.Message{Role: role, Content: message.Content})
	}
	if len(chat) == 0 {
		chat = append(chat, api.Message{Role: "user", Content: "Hello"})
	}
	payload := map[string]any{
		"model":      model,
		"max_tokens": maxTokens,
		"messages":   chat,
	}
	if len(system) > 0 {
		payload["system"] = strings.Join(system, "\n\n")
	}
	return json.Marshal(payload)
}

func geminiBody(messages []api.Message, _ string, maxTokens int) ([]byte, error) {
	system := []string{}
	contents := make([]map[string]any, 0, len(messages))
	for _, message := range messages {
		if message.Role == "system" {
			system = append(system, message.Content)
			continue
		}
		role := "user"
		if message.Role == "assistant" {
			role = "model"
		}
		contents = append(contents, map[string]any{
			"role":  role,
			"parts": []map[string]string{{"text": message.Content}},
		})
	}
	if len(contents) == 0 {
		contents = append(contents, map[string]any{
			"role":  "user",
			"parts": []map[string]string{{"text": "Hello"}},
		})
	}
	payload := map[string]any{
		"contents":         contents,
		"generationConfig": map[string]any{"maxOutputTokens": maxTokens},
	}
	if len(system) > 0 {
		payload["systemInstruction"] = map[string]any{
			"parts": []map[string]string{{"text": strings.Join(system, "\n\n")}},
		}
	}
	return json.Marshal(payload)
}

func openAIText(data map[string]any) (string, error) {
	choices, _ := data["choices"].([]any)
	if len(choices) == 0 {
		return "", fmt.Errorf("no choices")
	}
	choice, _ := choices[0].(map[string]any)
	message, _ := choice["message"].(map[string]any)
	text, _ := message["content"].(string)
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("empty message")
	}
	return text, nil
}

func anthropicText(data map[string]any) (string, error) {
	blocks, _ := data["content"].([]any)
	var buf bytes.Buffer
	for _, block := range blocks {
		item, _ := block.(map[string]any)
		if text, ok := item["text"].(string); ok {
			buf.WriteString(text)
		}
	}
	if buf.Len() == 0 {
		return "", fmt.Errorf("no text content")
	}
	return buf.String(), nil
}

func geminiText(data map[string]any) (string, error) {
	candidates, _ := data["candidates"].([]any)
	if len(candidates) == 0 {
		return "", fmt.Errorf("no candidates")
	}
	candidate, _ := candidates[0].(map[string]any)
	content, _ := candidate["content"].(map[string]any)
	parts, _ := content["parts"].([]any)
	var buf bytes.Buffer
	for _, part := range parts {
		item, _ := part.(map[string]any)
		if text, ok := item["text"].(string); ok {
			buf.WriteString(text)
		}
	}
	if buf.Len() == 0 {
		return "", fmt.Errorf("no text parts")
	}
	return buf.String(), nil
}
