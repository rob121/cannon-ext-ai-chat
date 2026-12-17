package main

import (
	"bytes"
	"context"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rob121/cannon/extension"
)

var chatTemplate = template.Must(template.ParseFS(templateFiles, "templates/chat.html"))

const configURL = "/admin/configuration/extensions/" + extensionName + "/general"

// htmlInline asks Cannon to place the chat in the admin document when that header is supported.
// Older Cannon builds ignore the header and keep the framed admin page.
func htmlInline(status int, body string) extension.WireResponse {
	resp := extension.HTML(status, body)
	resp.Header["X-Cannon-Admin-Display"] = []string{"inline"}
	return resp
}

func (app *chatApp) admin(req extension.WireRequest) extension.WireResponse {
	if !extension.UserAuthenticated(req) || !extension.UserCan(req, managePermission) {
		return extension.Error(http.StatusForbidden, "permission denied")
	}
	adminURL, err := url.Parse(req.URL)
	if err != nil {
		return extension.Error(http.StatusBadRequest, err.Error())
	}
	base, parts := adminRoute(adminURL.Path)
	if base == "" {
		base = "/admin/extension-apps/" + extensionName
	}
	if len(parts) != 0 || strings.EqualFold(req.Method, http.MethodPost) {
		return extension.Error(http.StatusNotFound, "not found")
	}
	return app.renderChat(req, base, adminURL.Query().Get("notice"), adminURL.Query().Get("error"))
}

func (app *chatApp) renderChat(req extension.WireRequest, base, notice, problem string) extension.WireResponse {
	settings, err := app.loadSettings()
	if err != nil {
		return extension.Error(http.StatusInternalServerError, err.Error())
	}
	page := chatPage{
		Base:      base,
		WSURL:     base + "/ws",
		ConfigURL: configURL,
		Notice:    notice,
		Error:     problem,
		Backend:   settings.activeLabel(),
		Ready:     settings.ready(),
		Model:     "",
	}
	probeCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	status := app.credentialStatus(probeCtx, settings)
	page.CredentialState = status.State
	page.CredentialDetail = status.Detail
	page.Model = status.Model
	if backend, err := settings.activeBackend(); err == nil {
		if page.Model == "" {
			page.Model = backend.Model
		}
		page.Models = app.catalogOptions(backend.ID, page.Model)
		for _, option := range page.Models {
			if option.Selected {
				page.Model = option.Name
				break
			}
		}
	}
	db, err := app.db()
	if err != nil {
		return extension.Error(http.StatusInternalServerError, err.Error())
	}
	if err := app.migrateChat(db); err != nil {
		return extension.Error(http.StatusInternalServerError, err.Error())
	}
	messages, err := app.recentMessages(db)
	if err != nil {
		return extension.Error(http.StatusInternalServerError, err.Error())
	}
	for _, row := range messages {
		page.Messages = append(page.Messages, messageView{
			Role: row.Role,
			Body: row.Body,
			When: row.CreatedAt.Local().Format("Jan 2, 15:04"),
		})
	}
	var actions []chatAction
	if err := db.Table(app.actionsTable).Order("action_id desc").Limit(30).Find(&actions).Error; err != nil {
		return extension.Error(http.StatusInternalServerError, err.Error())
	}
	for _, row := range actions {
		if row.Status != "pending" && row.Status != "failed" {
			continue
		}
		page.Actions = append(page.Actions, actionView{
			ID:       row.ActionID,
			Summary:  row.Summary,
			Status:   row.Status,
			Detail:   actionDetail(row.Payload),
			Result:   row.Result,
			CanApply: row.Status == "pending" || row.Status == "failed",
		})
	}
	var buf bytes.Buffer
	if err := chatTemplate.Execute(&buf, page); err != nil {
		return extension.Error(http.StatusInternalServerError, err.Error())
	}
	return htmlInline(http.StatusOK, buf.String())
}

type chatPage struct {
	Base             string
	WSURL            string
	ConfigURL        string
	Notice           string
	Error            string
	Backend          string
	Model            string
	Models           []modelOption
	Ready            bool
	CredentialState  string
	CredentialDetail string
	Messages         []messageView
	Actions          []actionView
}

type messageView struct {
	Role string
	Body string
	When string
}

type actionView struct {
	ID       uint   `json:"id"`
	Summary  string `json:"summary"`
	Status   string `json:"status"`
	Detail   string `json:"detail"`
	Result   string `json:"result"`
	CanApply bool   `json:"can_apply"`
}

func actionDetail(payload string) string {
	var action proposedAction
	if err := json.Unmarshal([]byte(payload), &action); err != nil {
		return ""
	}
	switch action.Type {
	case "create_article":
		return strings.TrimSpace(action.Title + "\n" + action.Intro + "\n" + action.Body)
	case "create_bio":
		return strings.TrimSpace(action.Name + " — " + action.Title + "\n" + action.Summary + "\n" + action.Bio)
	case "create_block":
		return strings.TrimSpace(action.Space + "\n" + firstNonEmpty(action.Title, action.Name) + "\n" + action.Body)
	case "create_menu_item":
		return strings.TrimSpace(action.Menu + " / " + firstNonEmpty(action.Name, action.Title) + " → " + action.Path)
	default:
		return payload
	}
}

func adminRoute(path string) (base string, parts []string) {
	marker := "/admin/extension-apps/" + extensionName
	idx := strings.Index(path, marker)
	if idx < 0 {
		return "", nil
	}
	base = path[:idx+len(marker)]
	rest := strings.Trim(path[idx+len(marker):], "/")
	if rest == "" {
		return base, nil
	}
	return base, strings.Split(rest, "/")
}
