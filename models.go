package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rob121/cannon-ext-ai-chat/api"
)

// modelAccessError means the key authenticated but cannot call the requested model.
type modelAccessError struct {
	Detail string
}

func (e modelAccessError) Error() string { return e.Detail }

var preferredChatModels = []string{
	"gpt-4.1-mini",
	"gpt-4.1",
	"gpt-4o-mini",
	"gpt-4o",
	"gpt-5-mini",
	"gpt-5",
	"gpt-4.1-nano",
	"chatgpt-4o-latest",
}

func (app *chatApp) complete(ctx context.Context, backend aiBackend, messages []api.Message) (string, error) {
	resolved, err := app.useCatalogModel(ctx, backend)
	if err != nil {
		var denied modelAccessError
		if errors.As(err, &denied) {
			return "", err
		}
	} else {
		backend = resolved
	}
	return app.gate.complete(ctx, backend, messages)
}

func openAIModelIDs(ctx context.Context, backend aiBackend) ([]string, error) {
	endpoint := strings.TrimRight(backend.Host, "/") + "/v1/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("%s could not be reached", backend.Label)
	}
	req.Header.Set("Authorization", "Bearer "+backend.APIKey)
	req.Header.Set("Accept", "application/json")
	client := &http.Client{
		Timeout: 8 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s could not be reached", backend.Label)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		detail := providerErrorText(map[string]any{"body": string(body)})
		if detail == "" {
			detail = fmt.Sprintf("%s rejected the saved credentials (%d)", backend.Label, resp.StatusCode)
		}
		return nil, modelAccessError{Detail: detail}
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return nil, fmt.Errorf("%s model list returned status %d", backend.Label, resp.StatusCode)
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil, nil
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("%s model list was not valid JSON", backend.Label)
	}
	ids := make([]string, 0, len(payload.Data))
	for _, item := range payload.Data {
		id := strings.TrimSpace(item.ID)
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func selectChatModel(requested string, explicit bool, ids []string) (string, error) {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		requested = "gpt-4o-mini"
	}
	if len(ids) == 0 {
		return requested, nil
	}
	available := map[string]struct{}{}
	for _, id := range ids {
		available[id] = struct{}{}
	}
	if _, ok := available[requested]; ok {
		return requested, nil
	}
	if explicit {
		choices := chatModelIDs(ids)
		shown := choices
		if len(shown) > 6 {
			shown = shown[:6]
		}
		return "", modelAccessError{Detail: fmt.Sprintf("OpenAI project does not have access to model %q. This key can use %s.", requested, strings.Join(shown, ", "))}
	}
	if picked := preferredAvailable(ids); picked != "" {
		return picked, nil
	}
	return "", modelAccessError{Detail: "OpenAI project has no chat model available to this key."}
}

func preferredAvailable(ids []string) string {
	available := map[string]struct{}{}
	for _, id := range ids {
		available[id] = struct{}{}
	}
	for _, id := range preferredChatModels {
		if _, ok := available[id]; ok {
			return id
		}
	}
	for _, id := range chatModelIDs(ids) {
		return id
	}
	if len(ids) > 0 {
		return ids[0]
	}
	return ""
}

func chatModelIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if isChatModel(id) {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return ids
	}
	return out
}

func isChatModel(id string) bool {
	lower := strings.ToLower(id)
	for _, skip := range []string{"embedding", "whisper", "tts", "dall-e", "transcribe", "realtime", "audio", "image", "moderation"} {
		if strings.Contains(lower, skip) {
			return false
		}
	}
	return strings.HasPrefix(id, "gpt-") || strings.HasPrefix(id, "o1") || strings.HasPrefix(id, "o3") || strings.HasPrefix(id, "o4") || strings.HasPrefix(id, "chatgpt")
}
