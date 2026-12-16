package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type credentialState struct {
	State  string
	Detail string
	Model  string
}

func (app *chatApp) credentialStatus(ctx context.Context, settings aiSettings) credentialState {
	backend, err := settings.activeBackend()
	if err != nil {
		return credentialState{State: "missing", Detail: err.Error()}
	}
	if strings.TrimSpace(backend.APIKey) == "" || (backend.ID != providerOpenAI && strings.TrimSpace(backend.Model) == "") {
		return credentialState{State: "missing", Detail: backend.Label + " credentials are not configured"}
	}
	resolved, err := app.useCatalogModel(ctx, backend)
	if err != nil {
		var denied modelAccessError
		if errors.As(err, &denied) {
			return credentialState{State: "rejected", Detail: denied.Error()}
		}
		return credentialState{State: "unreachable", Detail: err.Error()}
	}
	if strings.TrimSpace(resolved.Model) != "" {
		return credentialState{
			State:  "ok",
			Detail: fmt.Sprintf("%s accepted the saved credentials for %s", resolved.Label, resolved.Model),
			Model:  resolved.Model,
		}
	}
	endpoint, headers, err := credentialProbe(backend)
	if err != nil {
		return credentialState{State: "unreachable", Detail: err.Error()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return credentialState{State: "unreachable", Detail: "Could not check " + backend.Label}
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	client := &http.Client{
		Timeout: 4 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return credentialState{State: "unreachable", Detail: backend.Label + " could not be reached"}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return credentialState{State: "ok", Detail: backend.Label + " accepted the saved credentials"}
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusBadRequest:
		return credentialState{State: "rejected", Detail: fmt.Sprintf("%s rejected the saved credentials (%d)", backend.Label, resp.StatusCode)}
	default:
		return credentialState{State: "unreachable", Detail: fmt.Sprintf("%s check returned status %d", backend.Label, resp.StatusCode)}
	}
}

func credentialProbe(backend aiBackend) (endpoint string, headers map[string]string, err error) {
	switch backend.ID {
	case providerAnthropic:
		return strings.TrimRight(backend.Host, "/") + "/v1/models", map[string]string{
			"x-api-key":         backend.APIKey,
			"anthropic-version": "2023-06-01",
		}, nil
	case providerGemini:
		return strings.TrimRight(backend.Host, "/") + "/v1beta/models?key=" + url.QueryEscape(backend.APIKey), nil, nil
	default:
		models := strings.TrimSuffix(backend.Pattern, "/chat/completions") + "/models"
		if !strings.HasSuffix(backend.Pattern, "/chat/completions") {
			return "", nil, fmt.Errorf("%s check URL is not configured", backend.Label)
		}
		return strings.TrimRight(backend.Host, "/") + models, map[string]string{
			"Authorization": "Bearer " + backend.APIKey,
		}, nil
	}
}
