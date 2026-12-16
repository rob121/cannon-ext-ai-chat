package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rob121/cannon/extension"
)

const configSection = "general"

var configSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "active": {
      "type": "string",
      "title": "Active backend",
      "enum": ["openai", "anthropic", "gemini", "compatible"],
      "default": "openai"
    },
    "max_tokens": {
      "type": "integer",
      "title": "Max tokens",
      "default": 1200,
      "minimum": 1
    },
    "site_guidance": {
      "type": "string",
      "title": "Site guidance",
      "description": "Optional notes for this site, such as HTML wrappers or naming rules. Appended to the admin chat prompt."
    },
    "openai_api_key": {"type": "string", "title": "OpenAI API key"},
    "openai_base_url": {"type": "string", "title": "OpenAI base URL", "default": "https://api.openai.com"},
    "openai_model": {"type": "string", "title": "OpenAI model", "default": "gpt-4o-mini"},
    "anthropic_api_key": {"type": "string", "title": "Anthropic API key"},
    "anthropic_base_url": {"type": "string", "title": "Anthropic base URL", "default": "https://api.anthropic.com"},
    "anthropic_model": {"type": "string", "title": "Anthropic model", "default": "claude-sonnet-4-5"},
    "gemini_api_key": {"type": "string", "title": "Gemini API key"},
    "gemini_base_url": {"type": "string", "title": "Gemini base URL", "default": "https://generativelanguage.googleapis.com"},
    "gemini_model": {"type": "string", "title": "Gemini model", "default": "gemini-2.0-flash"},
    "compatible_api_key": {"type": "string", "title": "Compatible API key"},
    "compatible_base_url": {"type": "string", "title": "Compatible base URL", "description": "Origin for an OpenAI-compatible API, such as https://api.groq.com/openai."},
    "compatible_model": {"type": "string", "title": "Compatible model"}
  }
}`)

var configUI = json.RawMessage(`{
  "type": "VerticalLayout",
  "elements": [
    {"type": "Control", "scope": "#/properties/active"},
    {"type": "Control", "scope": "#/properties/max_tokens"},
    {"type": "Control", "scope": "#/properties/site_guidance", "options": {"multi": true}},
    {"type": "Group", "label": "OpenAI", "elements": [
      {"type": "Control", "scope": "#/properties/openai_api_key", "options": {"format": "password"}},
      {"type": "Control", "scope": "#/properties/openai_base_url"},
      {"type": "Control", "scope": "#/properties/openai_model"}
    ]},
    {"type": "Group", "label": "Anthropic", "elements": [
      {"type": "Control", "scope": "#/properties/anthropic_api_key", "options": {"format": "password"}},
      {"type": "Control", "scope": "#/properties/anthropic_base_url"},
      {"type": "Control", "scope": "#/properties/anthropic_model"}
    ]},
    {"type": "Group", "label": "Gemini", "elements": [
      {"type": "Control", "scope": "#/properties/gemini_api_key", "options": {"format": "password"}},
      {"type": "Control", "scope": "#/properties/gemini_base_url"},
      {"type": "Control", "scope": "#/properties/gemini_model"}
    ]},
    {"type": "Group", "label": "OpenAI-compatible", "elements": [
      {"type": "Control", "scope": "#/properties/compatible_api_key", "options": {"format": "password"}},
      {"type": "Control", "scope": "#/properties/compatible_base_url"},
      {"type": "Control", "scope": "#/properties/compatible_model"}
    ]}
  ]
}`)

type aiSettings struct {
	Active            string
	MaxTokens         int
	SiteGuidance      string
	OpenAIKey         string
	OpenAIBaseURL     string
	OpenAIModel       string
	AnthropicKey      string
	AnthropicBaseURL  string
	AnthropicModel    string
	GeminiKey         string
	GeminiBaseURL     string
	GeminiModel       string
	CompatibleKey     string
	CompatibleBaseURL string
	CompatibleModel   string
}

func (s aiSettings) activeBackend() (aiBackend, error) {
	switch s.Active {
	case "", providerOpenAI:
		model := strings.TrimSpace(s.OpenAIModel)
		explicit := model != ""
		if model == "" {
			model = "gpt-4o-mini"
		}
		backend, err := openAIBackend("OpenAI", s.OpenAIBaseURL, s.OpenAIKey, model, s.MaxTokens)
		if err != nil {
			return aiBackend{}, err
		}
		backend.ModelExplicit = explicit
		return backend, nil
	case providerAnthropic:
		return anthropicBackend(s.AnthropicBaseURL, s.AnthropicKey, s.AnthropicModel, s.MaxTokens), nil
	case providerGemini:
		return geminiBackend(s.GeminiBaseURL, s.GeminiKey, s.GeminiModel, s.MaxTokens), nil
	case providerCompatible:
		backend, err := openAIBackend("OpenAI-compatible", s.CompatibleBaseURL, s.CompatibleKey, s.CompatibleModel, s.MaxTokens)
		if err != nil {
			return aiBackend{}, err
		}
		backend.ID = providerCompatible
		return backend, nil
	default:
		return aiBackend{}, fmt.Errorf("unknown AI backend %q", s.Active)
	}
}

func (s aiSettings) ready() bool {
	backend, err := s.activeBackend()
	return err == nil && strings.TrimSpace(backend.APIKey) != "" && strings.TrimSpace(backend.Model) != ""
}

func (s aiSettings) activeLabel() string {
	switch s.Active {
	case providerAnthropic:
		return "Anthropic"
	case providerGemini:
		return "Gemini"
	case providerCompatible:
		return "OpenAI-compatible"
	default:
		return "OpenAI"
	}
}

type settingsStore struct {
	table string
	app   *chatApp
}

func (s settingsStore) Load(section string) (map[string]any, error) {
	db, _, err := extension.OpenDB()
	if err != nil {
		return nil, err
	}
	return extension.DBConfigurationStore(db, s.table).Load(section)
}

func (s settingsStore) Save(section string, data map[string]any) error {
	db, _, err := extension.OpenDB()
	if err != nil {
		return err
	}
	if err := extension.DBConfigurationStore(db, s.table).Save(section, data); err != nil {
		return err
	}
	if s.app != nil {
		s.app.invalidateSettings()
	}
	return nil
}

func (app *chatApp) loadSettings() (aiSettings, error) {
	app.settingsMu.RLock()
	if app.settingsCached {
		cached := app.settingsCache
		app.settingsMu.RUnlock()
		return cached, nil
	}
	app.settingsMu.RUnlock()

	data, err := (settingsStore{table: app.settingsTable, app: app}).Load(configSection)
	if err != nil {
		return aiSettings{}, err
	}
	settings := settingsFromMap(data)
	app.settingsMu.Lock()
	app.settingsCache = settings
	app.settingsCached = true
	app.settingsMu.Unlock()
	return settings, nil
}

func (app *chatApp) invalidateSettings() {
	app.settingsMu.Lock()
	app.settingsCached = false
	app.settingsCache = aiSettings{}
	app.settingsMu.Unlock()
	app.gate.reset()
}

func settingsFromMap(data map[string]any) aiSettings {
	return aiSettings{
		Active:            stringSetting(data, "active", providerOpenAI),
		MaxTokens:         intSetting(data, "max_tokens", defaultMaxTokens),
		SiteGuidance:      stringSetting(data, "site_guidance", ""),
		OpenAIKey:         stringSetting(data, "openai_api_key", ""),
		OpenAIBaseURL:     stringSetting(data, "openai_base_url", "https://api.openai.com"),
		OpenAIModel:       stringSetting(data, "openai_model", ""),
		AnthropicKey:      stringSetting(data, "anthropic_api_key", ""),
		AnthropicBaseURL:  stringSetting(data, "anthropic_base_url", "https://api.anthropic.com"),
		AnthropicModel:    stringSetting(data, "anthropic_model", "claude-sonnet-4-5"),
		GeminiKey:         stringSetting(data, "gemini_api_key", ""),
		GeminiBaseURL:     stringSetting(data, "gemini_base_url", "https://generativelanguage.googleapis.com"),
		GeminiModel:       stringSetting(data, "gemini_model", "gemini-2.0-flash"),
		CompatibleKey:     stringSetting(data, "compatible_api_key", ""),
		CompatibleBaseURL: stringSetting(data, "compatible_base_url", ""),
		CompatibleModel:   stringSetting(data, "compatible_model", ""),
	}
}

func stringSetting(data map[string]any, key, fallback string) string {
	value, _ := data[key].(string)
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return value
}

func intSetting(data map[string]any, key string, fallback int) int {
	switch value := data[key].(type) {
	case float64:
		if value > 0 {
			return int(value)
		}
	case int:
		if value > 0 {
			return value
		}
	}
	return fallback
}
