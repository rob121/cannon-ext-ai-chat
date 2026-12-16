package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/luraproject/lura/v3/config"
	"github.com/luraproject/lura/v3/encoding"
	"github.com/luraproject/lura/v3/logging"
	"github.com/luraproject/lura/v3/proxy"
	"github.com/luraproject/lura/v3/transport/http/client"
	"github.com/rob121/cannon-ext-ai-chat/api"
)

const defaultMaxTokens = 1200

// gateway is the Lura proxy in front of the selected AI host.
type gateway struct {
	client *http.Client

	mu    sync.Mutex
	cache map[string]proxy.Proxy
}

func newGateway(client *http.Client) *gateway {
	if client == nil {
		client = &http.Client{Timeout: 90 * time.Second}
	}
	if client.CheckRedirect == nil {
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	return &gateway{client: client, cache: map[string]proxy.Proxy{}}
}

func (g *gateway) complete(ctx context.Context, backend aiBackend, messages []api.Message) (string, error) {
	if strings.TrimSpace(backend.APIKey) == "" {
		return "", fmt.Errorf("%s API key is not configured", backend.Label)
	}
	if strings.TrimSpace(backend.Model) == "" {
		return "", fmt.Errorf("%s model is not configured", backend.Label)
	}
	body, err := backend.buildBody(messages, backend.Model, positive(backend.MaxTokens, defaultMaxTokens))
	if err != nil {
		return "", err
	}
	handler, err := g.proxyFor(backend)
	if err != nil {
		return "", err
	}
	headers := map[string][]string{
		"Content-Type":   {"application/json"},
		"Accept":         {"application/json"},
		"Content-Length": {fmt.Sprintf("%d", len(body))},
	}
	if backend.headerFn != nil {
		for key, value := range backend.headerFn() {
			headers[key] = []string{value}
		}
	}
	var params map[string]string
	if backend.paramFn != nil {
		params = backend.paramFn()
	}
	var query url.Values
	if backend.queryFn != nil {
		query = backend.queryFn()
	}
	resp, err := handler(ctx, &proxy.Request{
		Method:  http.MethodPost,
		Body:    io.NopCloser(bytes.NewReader(body)),
		Headers: headers,
		Params:  params,
		Query:   query,
	})
	if err != nil {
		return "", err
	}
	if resp == nil {
		return "", fmt.Errorf("%s returned an empty response", backend.Label)
	}
	if resp.Metadata.StatusCode >= 400 {
		return "", providerFailure(backend, resp.Metadata.StatusCode, resp.Data)
	}
	text, err := backend.readText(resp.Data)
	if err != nil {
		return "", fmt.Errorf("%s response: %w", backend.Label, err)
	}
	return strings.TrimSpace(text), nil
}

func (g *gateway) proxyFor(backend aiBackend) (proxy.Proxy, error) {
	key := backend.Host + " " + backend.Pattern
	g.mu.Lock()
	defer g.mu.Unlock()
	if existing, ok := g.cache[key]; ok {
		return existing, nil
	}
	remote := &config.Backend{
		Method:     http.MethodPost,
		Host:       []string{strings.TrimRight(backend.Host, "/")},
		URLPattern: backend.Pattern,
		Encoding:   encoding.JSON,
		Decoder:    encoding.JSONDecoder,
		Timeout:    90 * time.Second,
		ExtraConfig: config.ExtraConfig{
			client.Namespace: map[string]interface{}{
				"return_error_details": backend.Label,
			},
		},
	}
	endpoint := &config.EndpointConfig{
		Endpoint: "/ai/chat",
		Method:   http.MethodPost,
		Timeout:  90 * time.Second,
		Backend:  []*config.Backend{remote},
	}
	factory := proxy.NewDefaultFactory(proxy.HTTPProxyFactory(g.client), logging.NoOp)
	handler, err := factory.New(endpoint)
	if err != nil {
		return nil, fmt.Errorf("build AI gateway: %w", err)
	}
	g.cache[key] = handler
	return handler, nil
}

func (g *gateway) reset() {
	g.mu.Lock()
	g.cache = map[string]proxy.Proxy{}
	g.mu.Unlock()
}

func providerFailure(backend aiBackend, status int, data map[string]any) error {
	if detail := providerErrorText(data); detail != "" {
		return fmt.Errorf("%s: %s", backend.Label, detail)
	}
	return fmt.Errorf("%s returned status %d", backend.Label, status)
}

func providerErrorText(data map[string]any) string {
	for _, value := range data {
		raw := ""
		switch item := value.(type) {
		case string:
			raw = item
		case interface{ Error() string }:
			raw = item.Error()
		default:
			continue
		}
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		var payload struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(raw), &payload) == nil && strings.TrimSpace(payload.Error.Message) != "" {
			return strings.TrimSpace(payload.Error.Message)
		}
		if len(raw) > 400 {
			raw = raw[:400]
		}
		return raw
	}
	return ""
}

func positive(value, fallback int) int {
	if value > 0 {
		return value
	}
	return fallback
}
