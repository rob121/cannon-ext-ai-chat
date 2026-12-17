package main

import (
	"embed"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/rob121/cannon-ext-ai-chat/api"
	"github.com/rob121/cannon/extension"
)

//go:embed help/*.md
var helpFiles embed.FS

//go:embed templates/chat.html
var templateFiles embed.FS

const (
	extensionName        = api.ExtensionName
	extensionTitle       = "AI Chat"
	extensionDescription = "Stores AI credentials for other extensions and provides an admin chat that can draft site articles and bios."
	extensionVersion     = "0.1.0"
	updateURLBase        = "https://github.com/rob121/cannon-ext-ai-chat/releases/download"
	managePermission     = extensionName + ".manage"
	maxAPIMessages       = 40
	maxAPIMessageBytes   = 16000
	adminSocketPath      = "/terminal/ws"
)

type chatApp struct {
	info          extension.Info
	settingsTable string
	messagesTable string
	actionsTable  string
	modelsTable   string
	gate          *gateway

	settingsMu     sync.RWMutex
	settingsCache  aiSettings
	settingsCached bool
	chatMu         sync.Mutex
}

func main() {
	if !hasDataArg(os.Args) {
		if err := ensureDashboardBlock(); err != nil {
			log.Printf("ai chat dashboard block: %v", err)
		}
	}
	if err := newServer().Run(); err != nil {
		log.Fatal(err)
	}
}

func hasDataArg(args []string) bool {
	for _, arg := range args {
		if arg == "--data" || strings.HasPrefix(arg, "--data=") {
			return true
		}
	}
	return false
}

func newServer() *extension.Server {
	info := extension.Info{
		Name:          extensionName,
		Title:         extensionTitle,
		Description:   extensionDescription,
		Version:       extensionVersion,
		UpdateURLBase: updateURLBase,
		AdminMenuName: "AI Chat",
	}
	app := &chatApp{
		info:          info,
		settingsTable: extension.TableName(info.TablePrefix(), "settings"),
		messagesTable: extension.TableName(info.TablePrefix(), "messages"),
		actionsTable:  extension.TableName(info.TablePrefix(), "actions"),
		modelsTable:   extension.TableName(info.TablePrefix(), "models"),
		gate:          newGateway(nil),
	}
	s := extension.New(info)
	s.EmbedHelp(helpFiles, "help")
	s.RegisterPermissions([]extension.PermissionDef{{
		ID:          "manage",
		DisplayName: "Manage AI Chat",
		Description: "Use the admin chat and apply proposed site changes.",
	}})
	s.OnInstall(app.install)
	s.OnConfiguration(extension.MapConfiguration([]extension.ConfigurationDefinition{{
		ID:       configSection,
		Title:    "AI backends",
		Schema:   configSchema,
		UISchema: configUI,
	}}, settingsStore{table: app.settingsTable, app: app}))
	s.HandleAdmin("/admin", app.admin)
	s.RegisterBlock(extension.BlockDefinition{
		ID:     dashboardBlockID,
		Title:  "AI Chat",
		Spaces: []string{dashboardBlockSpace},
	}, renderDashboardBlock)
	s.Handle(adminSocketPath, app.serveAdminSocket)
	s.Handle(api.ChatPath, app.serveChat)
	return s
}

func (app *chatApp) install(req extension.WireRequest) error {
	db, err := app.db()
	if err != nil {
		return err
	}
	if err := extension.MigrateConfigurationStore(db, app.settingsTable); err != nil {
		return err
	}
	return app.migrateChat(db)
}

func (app *chatApp) serveChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req api.CompleteRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "invalid chat request", http.StatusBadRequest)
		return
	}
	if err := validateAPIMessages(req.Messages); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	settings, err := app.loadSettings()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	backend, err := settings.activeBackend()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.MaxTokens > 0 {
		backend.MaxTokens = req.MaxTokens
	}
	text, err := app.complete(r.Context(), backend, req.Messages)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, api.CompleteResponse{
		Text:     text,
		Provider: backend.ID,
		Model:    backend.Model,
	})
}

func validateAPIMessages(messages []api.Message) error {
	if len(messages) == 0 {
		return errString("at least one message is required")
	}
	if len(messages) > maxAPIMessages {
		return errString("too many messages")
	}
	for _, message := range messages {
		if strings.TrimSpace(message.Content) == "" {
			return errString("message content is required")
		}
		if len(message.Content) > maxAPIMessageBytes {
			return errString("message is too long")
		}
	}
	return nil
}

type errString string

func (e errString) Error() string { return string(e) }

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
