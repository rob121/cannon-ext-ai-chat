package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/rob121/cannon-ext-ai-chat/api"
	"github.com/rob121/cannon-ext-ai-chat/client"
	"github.com/rob121/cannon/extension"
)

func TestAdminChatProposesAndApplies(t *testing.T) {
	setupExtensionDB(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "Draft is ready.\n```actions\n[{\"type\":\"create_article\",\"title\":\"Pool Hours\",\"slug\":\"pool-hours\",\"intro\":\"Summer hours\",\"body\":\"<p>Open at 9.</p>\",\"status\":\"draft\"}]\n```"}}},
		})
	}))
	defer upstream.Close()

	handler := newServer().Handler()
	postWire(t, handler, "/install", extension.WireRequest{Method: http.MethodPost, URL: "/install", SiteID: "ai-chat"})
	db, _, err := extension.OpenDB()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE items (
		item_id INTEGER PRIMARY KEY AUTOINCREMENT,
		locale TEXT, title TEXT, slug TEXT, intro TEXT, body TEXT, status TEXT,
		featured BOOLEAN, featured_sort INTEGER, sort INTEGER, category_id INTEGER,
		created_at DATETIME, updated_at DATETIME
	)`).Error; err != nil {
		t.Fatal(err)
	}
	saveBody := fmt.Sprintf(`{"section":"general","data":{"active":"openai","openai_api_key":"sk-test","openai_base_url":%q,"openai_model":"gpt-4o-mini"}}`, upstream.URL)
	req := httptest.NewRequest(http.MethodPost, "/configuration", strings.NewReader(saveBody))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("save config %d %s", rec.Code, rec.Body.String())
	}

	denied := postWire(t, handler, "/admin", extension.WireRequest{
		Method: http.MethodGet,
		URL:    "/admin/extension-apps/" + extensionName,
		User:   map[string]any{"authenticated": true},
	})
	if denied.StatusCode != http.StatusForbidden {
		t.Fatalf("expected forbidden, got %+v", denied)
	}

	page := postWire(t, handler, "/admin/", extension.WireRequest{
		Method: http.MethodGet,
		URL:    "/admin/extension-apps/" + extensionName,
		User:   adminUser(),
	})
	if page.StatusCode != http.StatusOK || !strings.Contains(page.Body, "ai-cred-ok") || !strings.Contains(page.Body, `data-ws="`) {
		t.Fatalf("chat page %+v", page)
	}
	if len(page.Header["X-Cannon-Admin-Display"]) == 0 || page.Header["X-Cannon-Admin-Display"][0] != "inline" {
		t.Fatalf("chat page should render in the admin document, got %+v", page.Header)
	}
	if strings.Contains(page.Body, "<iframe") || strings.Contains(page.Body, `method="post"`) {
		t.Fatal("chat page still uses a frame or a form post")
	}
	if !strings.Contains(page.Body, `id="ai-model"`) || !strings.Contains(page.Body, "gpt-4o-mini") {
		t.Fatal("chat page is missing the model menu")
	}

	capsReq := httptest.NewRequest(http.MethodGet, "/capabilities", nil)
	capsRec := httptest.NewRecorder()
	handler.ServeHTTP(capsRec, capsReq)
	if !strings.Contains(capsRec.Body.String(), adminSocketPath) {
		t.Fatalf("capabilities %s", capsRec.Body.String())
	}

	blocked := httptest.NewRequest(http.MethodGet, adminSocketPath, nil)
	blockedRec := httptest.NewRecorder()
	handler.ServeHTTP(blockedRec, blocked)
	if blockedRec.Code != http.StatusForbidden {
		t.Fatalf("socket without a user: %d", blockedRec.Code)
	}

	srv := httptest.NewServer(handler)
	defer srv.Close()
	enc, err := extension.EncodeProxyUser(adminUser())
	if err != nil {
		t.Fatal(err)
	}
	hdr := http.Header{}
	hdr.Set(extension.WireUserHeader, enc)
	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+adminSocketPath, hdr)
	if err != nil {
		detail := ""
		if resp != nil && resp.Body != nil {
			raw, _ := io.ReadAll(resp.Body)
			detail = string(raw)
		}
		t.Fatalf("dial: %v %s", err, detail)
	}
	defer conn.Close()
	if err := conn.WriteJSON(map[string]any{"type": "model", "text": "gpt-4o"}); err != nil {
		t.Fatal(err)
	}
	var picked struct {
		Type   string `json:"type"`
		Model  string `json:"model"`
		Detail string `json:"detail"`
	}
	if err := conn.ReadJSON(&picked); err != nil {
		t.Fatal(err)
	}
	if picked.Type != "model" || picked.Model != "gpt-4o" {
		t.Fatalf("model select %+v", picked)
	}
	if err := conn.WriteJSON(map[string]any{"type": "message", "text": "Write the pool hours article"}); err != nil {
		t.Fatal(err)
	}
	var turn struct {
		Type    string `json:"type"`
		Notice  string `json:"notice"`
		Actions []struct {
			ID      uint   `json:"id"`
			Summary string `json:"summary"`
		} `json:"actions"`
		Assistant struct {
			Body string `json:"body"`
		} `json:"assistant"`
	}
	if err := conn.ReadJSON(&turn); err != nil {
		t.Fatal(err)
	}
	if turn.Type != "turn" || len(turn.Actions) == 0 || !strings.Contains(turn.Assistant.Body, "Draft is ready.") || !strings.Contains(turn.Actions[0].Summary, "Pool Hours") {
		t.Fatalf("turn %+v", turn)
	}
	if err := conn.WriteJSON(map[string]any{"type": "apply", "id": turn.Actions[0].ID}); err != nil {
		t.Fatal(err)
	}
	var applied struct {
		Type   string `json:"type"`
		Notice string `json:"notice"`
	}
	if err := conn.ReadJSON(&applied); err != nil {
		t.Fatal(err)
	}
	if applied.Type != "applied" || !strings.Contains(applied.Notice, "pool-hours") {
		t.Fatalf("apply %+v", applied)
	}
	if err := conn.WriteJSON(map[string]any{"type": "apply", "id": turn.Actions[0].ID}); err != nil {
		t.Fatal(err)
	}
	var again struct {
		Type   string `json:"type"`
		Notice string `json:"notice"`
		Detail string `json:"detail"`
	}
	if err := conn.ReadJSON(&again); err != nil {
		t.Fatal(err)
	}
	if again.Type != "applied" || again.Detail != "" {
		t.Fatalf("second apply %+v", again)
	}

	var count int64
	if err := db.Table("items").Where("slug = ?", "pool-hours").Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("items %d", count)
	}
}

func TestSocketChatAndClient(t *testing.T) {
	setupExtensionDB(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			t.Errorf("missing authorization")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "socket reply"}}},
		})
	}))
	defer upstream.Close()

	handler := newServer().Handler()
	postWire(t, handler, "/install", extension.WireRequest{Method: http.MethodPost, URL: "/install", SiteID: "ai-chat"})
	saveBody := fmt.Sprintf(`{"section":"general","data":{"active":"compatible","compatible_api_key":"compat","compatible_base_url":%q,"compatible_model":"mixtral"}}`, upstream.URL)
	req := httptest.NewRequest(http.MethodPost, "/configuration", strings.NewReader(saveBody))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("save config %d %s", rec.Code, rec.Body.String())
	}

	body := bytes.NewBufferString(`{"messages":[{"role":"user","content":"Hello"}]}`)
	req = httptest.NewRequest(http.MethodPost, api.ChatPath, body)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat %d %s", rec.Code, rec.Body.String())
	}
	var direct api.CompleteResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &direct); err != nil {
		t.Fatal(err)
	}
	if direct.Text != "socket reply" || direct.Provider != providerCompatible || direct.Model != "mixtral" {
		t.Fatalf("%+v", direct)
	}

	socketPath := filepath.Join(t.TempDir(), "ai.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go http.Serve(listener, handler)

	db, _, err := extension.OpenDB()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE extensions (extension_id INTEGER PRIMARY KEY, name TEXT, socket TEXT, status TEXT)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO extensions (name, socket, status) VALUES (?, ?, ?)`, api.ExtensionName, socketPath, "active").Error; err != nil {
		t.Fatal(err)
	}
	got, err := client.Complete(context.Background(), db, api.CompleteRequest{Messages: []api.Message{{Role: "user", Content: "Hello"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "socket reply" {
		t.Fatalf("%+v", got)
	}
}

func adminUser() map[string]any {
	return map[string]any{
		"authenticated": true,
		"permissions":   []any{managePermission},
	}
}

func setupExtensionDB(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "sites.json")
	dbPath := filepath.Join(dir, "ai-chat.sqlite")
	raw := fmt.Sprintf(`{
  "install_enabled": false,
  "data_root": %q,
  "sites": [{
    "id": "ai-chat",
    "name": "AI Chat",
    "host": "http://localhost:8001",
    "database": {"type": "sqlite", "dsn": %q},
    "template_dir": %q,
    "assets_dir": %q,
    "tmp_dir": %q,
    "language_dir": %q
  }]
}`, dir, dbPath, filepath.Join(dir, "templates"), filepath.Join(dir, "assets"), filepath.Join(dir, "tmp"), filepath.Join(dir, "language"))
	if err := os.WriteFile(cfgPath, []byte(raw), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CANNON_CONFIG", cfgPath)
	old := os.Args
	os.Args = []string{"cannon-ext-ai-chat", "--site=ai-chat", "--socket=" + filepath.Join(dir, "ext.sock")}
	t.Cleanup(func() { os.Args = old })
}

func postWire(t *testing.T, handler http.Handler, path string, wire extension.WireRequest) extension.WireResponse {
	t.Helper()
	raw, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("wire HTTP %d %s", rec.Code, rec.Body.String())
	}
	var resp extension.WireResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	return resp
}
