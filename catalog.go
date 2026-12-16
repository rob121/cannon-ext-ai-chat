package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rob121/cannon/extension"
	"gorm.io/gorm"
)

type catalogModel struct {
	ModelRowID uint      `gorm:"primaryKey;column:model_row_id"`
	Provider   string    `gorm:"size:32;not null;uniqueIndex:idx_ai_provider_model"`
	Name       string    `gorm:"size:128;not null;uniqueIndex:idx_ai_provider_model"`
	Active     bool      `gorm:"not null;index"`
	Sort       int       `gorm:"not null"`
	UpdatedAt  time.Time `gorm:"not null"`
}

type modelOption struct {
	Name     string
	Active   bool
	Selected bool
}

var seedModels = map[string][]string{
	providerOpenAI:    {"gpt-4o", "gpt-4o-mini", "gpt-4.1", "gpt-4.1-mini", "gpt-4.1-nano", "gpt-5", "gpt-5-mini"},
	providerAnthropic: {"claude-sonnet-4-5", "claude-haiku-4-5", "claude-opus-4-5"},
	providerGemini:    {"gemini-2.0-flash", "gemini-2.5-flash", "gemini-2.5-pro"},
}

func (app *chatApp) useCatalogModel(ctx context.Context, backend aiBackend) (aiBackend, error) {
	ids, err := listProviderModels(ctx, backend)
	if err != nil {
		var denied modelAccessError
		if errors.As(err, &denied) {
			return backend, err
		}
		if chosen, ok := app.chooseActive(backend.ID, backend.Model); ok {
			backend.Model = chosen
			return backend, nil
		}
		return backend, fmt.Errorf("%s %w", backend.Label, err)
	}
	live := catalogIDs(backend.ID, ids)
	if syncErr := app.syncCatalog(backend.ID, live); syncErr != nil && len(live) > 0 {
		if chosen, ok := app.chooseActive(backend.ID, backend.Model); ok {
			backend.Model = chosen
			return backend, nil
		}
		if backend.ID == providerOpenAI {
			model, pickErr := selectChatModel(backend.Model, backend.ModelExplicit, live)
			if pickErr != nil {
				return backend, pickErr
			}
			backend.Model = model
		}
		return backend, nil
	}
	if chosen, ok := app.chooseActive(backend.ID, backend.Model); ok {
		if chosen != strings.TrimSpace(backend.Model) {
			_ = app.saveProviderModel(backend.ID, chosen)
		}
		backend.Model = chosen
		return backend, nil
	}
	if backend.ID == providerOpenAI {
		model, pickErr := selectChatModel(backend.Model, backend.ModelExplicit, live)
		if pickErr != nil {
			return backend, pickErr
		}
		backend.Model = model
	}
	return backend, nil
}

func listProviderModels(ctx context.Context, backend aiBackend) ([]string, error) {
	switch backend.ID {
	case providerAnthropic:
		return namedModelIDs(ctx, strings.TrimRight(backend.Host, "/")+"/v1/models", map[string]string{
			"x-api-key":         backend.APIKey,
			"anthropic-version": "2023-06-01",
		}, "data", "id")
	case providerGemini:
		return geminiModelIDs(ctx, backend)
	default:
		return openAIModelIDs(ctx, backend)
	}
}

func namedModelIDs(ctx context.Context, endpoint string, headers map[string]string, listKey, idKey string) ([]string, error) {
	body, status, err := providerGET(ctx, endpoint, headers)
	if err != nil {
		return nil, err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		detail := providerErrorText(map[string]any{"body": string(body)})
		if detail == "" {
			detail = fmt.Sprintf("rejected the saved credentials (%d)", status)
		}
		return nil, modelAccessError{Detail: detail}
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("model list returned status %d", status)
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil, nil
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("model list was not valid JSON")
	}
	items, _ := payload[listKey].([]any)
	ids := make([]string, 0, len(items))
	for _, item := range items {
		row, _ := item.(map[string]any)
		id, _ := row[idKey].(string)
		id = strings.TrimSpace(id)
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func geminiModelIDs(ctx context.Context, backend aiBackend) ([]string, error) {
	endpoint := strings.TrimRight(backend.Host, "/") + "/v1beta/models?key=" + url.QueryEscape(backend.APIKey)
	body, status, err := providerGET(ctx, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusBadRequest {
		detail := providerErrorText(map[string]any{"body": string(body)})
		if detail == "" {
			detail = fmt.Sprintf("%s rejected the saved credentials (%d)", backend.Label, status)
		}
		return nil, modelAccessError{Detail: detail}
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("%s model list returned status %d", backend.Label, status)
	}
	var payload struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("%s model list was not valid JSON", backend.Label)
	}
	ids := make([]string, 0, len(payload.Models))
	for _, item := range payload.Models {
		name := strings.TrimPrefix(strings.TrimSpace(item.Name), "models/")
		if name != "" {
			ids = append(ids, name)
		}
	}
	return ids, nil
}

func providerGET(ctx context.Context, endpoint string, headers map[string]string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("could not check the provider")
	}
	req.Header.Set("Accept", "application/json")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	client := &http.Client{
		Timeout: 8 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("could not be reached")
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return body, resp.StatusCode, nil
}

func catalogIDs(provider string, ids []string) []string {
	switch provider {
	case providerOpenAI:
		return chatModelIDs(ids)
	case providerGemini:
		out := make([]string, 0, len(ids))
		for _, id := range ids {
			if strings.Contains(id, "embedding") || strings.Contains(id, "imagen") || strings.Contains(id, "aqa") {
				continue
			}
			out = append(out, id)
		}
		if len(out) == 0 {
			return ids
		}
		return out
	default:
		return ids
	}
}

func (app *chatApp) syncCatalog(provider string, live []string) error {
	if strings.TrimSpace(provider) == "" || app.modelsTable == "" {
		return nil
	}
	db, err := app.db()
	if err != nil {
		return err
	}
	if err := db.Table(app.modelsTable).AutoMigrate(&catalogModel{}); err != nil {
		return err
	}
	if err := seedCatalog(db, app.modelsTable, provider); err != nil {
		return err
	}
	if len(live) == 0 {
		return nil
	}
	return applyLiveModels(db, app.modelsTable, provider, uniqueNames(live))
}

func seedCatalog(db *gorm.DB, table, provider string) error {
	var count int64
	if err := db.Table(table).Where("provider = ?", provider).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	return insertModels(db, table, provider, seedModels[provider], true)
}

func applyLiveModels(db *gorm.DB, table, provider string, live []string) error {
	now := time.Now().UTC()
	seen := map[string]struct{}{}
	for i, name := range live {
		seen[name] = struct{}{}
		var row catalogModel
		err := db.Table(table).Where("provider = ? AND name = ?", provider, name).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			row = catalogModel{Provider: provider, Name: name, Active: true, Sort: i, UpdatedAt: now}
			if err := db.Table(table).Create(&row).Error; err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if err := db.Table(table).Where("model_row_id = ?", row.ModelRowID).Updates(map[string]any{
			"active": true, "sort": i, "updated_at": now,
		}).Error; err != nil {
			return err
		}
	}
	var rows []catalogModel
	if err := db.Table(table).Where("provider = ?", provider).Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		if _, ok := seen[row.Name]; ok || !row.Active {
			continue
		}
		if err := db.Table(table).Where("model_row_id = ?", row.ModelRowID).Updates(map[string]any{
			"active": false, "updated_at": now,
		}).Error; err != nil {
			return err
		}
	}
	return nil
}

func insertModels(db *gorm.DB, table, provider string, names []string, active bool) error {
	now := time.Now().UTC()
	for i, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		row := catalogModel{Provider: provider, Name: name, Active: active, Sort: i, UpdatedAt: now}
		if err := db.Table(table).Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

func (app *chatApp) chooseActive(provider, requested string) (string, bool) {
	options, err := app.loadCatalog(provider)
	if err != nil || len(options) == 0 {
		return "", false
	}
	requested = strings.TrimSpace(requested)
	for _, option := range options {
		if option.Active && option.Name == requested {
			return option.Name, true
		}
	}
	for _, option := range options {
		if option.Active {
			return option.Name, true
		}
	}
	return "", false
}

func (app *chatApp) catalogOptions(provider, selected string) []modelOption {
	options, err := app.loadCatalog(provider)
	if err != nil {
		return nil
	}
	selected = strings.TrimSpace(selected)
	activeSelected := false
	for _, option := range options {
		if option.Active && option.Name == selected {
			activeSelected = true
			break
		}
	}
	if !activeSelected {
		for _, option := range options {
			if option.Active {
				selected = option.Name
				break
			}
		}
	}
	for i := range options {
		options[i].Selected = options[i].Active && options[i].Name == selected
	}
	return options
}

func (app *chatApp) loadCatalog(provider string) ([]modelOption, error) {
	if app.modelsTable == "" {
		return nil, nil
	}
	db, err := app.db()
	if err != nil {
		return nil, err
	}
	var rows []catalogModel
	if err := db.Table(app.modelsTable).Where("provider = ?", provider).Order("active desc, sort asc, name asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	options := make([]modelOption, 0, len(rows))
	for _, row := range rows {
		options = append(options, modelOption{Name: row.Name, Active: row.Active})
	}
	return options, nil
}

func (app *chatApp) saveProviderModel(provider, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || app.settingsTable == "" {
		return fmt.Errorf("model is required")
	}
	db, err := app.db()
	if err != nil {
		return err
	}
	store := extension.DBConfigurationStore(db, app.settingsTable)
	data, err := store.Load(configSection)
	if err != nil {
		return err
	}
	if data == nil {
		data = map[string]any{}
	}
	data[modelSettingKey(provider)] = name
	if err := (settingsStore{table: app.settingsTable, app: app}).Save(configSection, data); err != nil {
		return err
	}
	return nil
}

func (app *chatApp) setActiveModel(provider, name string) error {
	name = strings.TrimSpace(name)
	options, err := app.loadCatalog(provider)
	if err != nil {
		return err
	}
	allowed := false
	for _, option := range options {
		if option.Active && option.Name == name {
			allowed = true
			break
		}
	}
	if !allowed {
		return fmt.Errorf("%s is inactive", name)
	}
	return app.saveProviderModel(provider, name)
}

func modelSettingKey(provider string) string {
	switch provider {
	case providerAnthropic:
		return "anthropic_model"
	case providerGemini:
		return "gemini_model"
	case providerCompatible:
		return "compatible_model"
	default:
		return "openai_model"
	}
}

func uniqueNames(names []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out
}
