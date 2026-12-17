package main

import (
	"context"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rob121/cannon/extension"
)

var chatUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

type wsClientMessage struct {
	Type string `json:"type"`
	Text string `json:"text"`
	ID   uint   `json:"id"`
}

type wsText struct {
	Body string `json:"body"`
	When string `json:"when"`
}

type wsServerMessage struct {
	Type      string       `json:"type"`
	Notice    string       `json:"notice,omitempty"`
	Detail    string       `json:"detail,omitempty"`
	ID        uint         `json:"id,omitempty"`
	Model     string       `json:"model,omitempty"`
	User      *wsText      `json:"user,omitempty"`
	Assistant *wsText      `json:"assistant,omitempty"`
	Actions   []actionView `json:"actions,omitempty"`
}

func (app *chatApp) serveAdminSocket(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := extension.UserFromProxyHeader(r.Header)
	scope := extension.WireRequest{User: user}
	if !ok || !extension.UserAuthenticated(scope) || !extension.UserCan(scope, managePermission) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	conn, err := chatUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	for {
		var in wsClientMessage
		if err := conn.ReadJSON(&in); err != nil {
			return
		}
		switch in.Type {
		case "message":
			app.writeSocketMessage(conn, in.Text)
		case "apply":
			app.writeSocketApply(conn, in.ID)
		case "model":
			app.writeSocketModel(conn, in.Text)
		case "clear":
			app.writeSocketClear(conn)
		default:
			_ = conn.WriteJSON(wsServerMessage{Type: "error", Detail: "Unknown request."})
		}
	}
}

func (app *chatApp) writeSocketMessage(conn *websocket.Conn, text string) {
	app.chatMu.Lock()
	defer app.chatMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	turn, err := app.sendChat(ctx, text)
	if err != nil {
		msg := wsServerMessage{Type: "error", Detail: err.Error()}
		if turn.User.MessageID != 0 {
			msg.User = &wsText{Body: turn.User.Body, When: chatWhen(turn.User.CreatedAt)}
		}
		_ = conn.WriteJSON(msg)
		return
	}
	out := wsServerMessage{
		Type:      "turn",
		Notice:    turn.Notice,
		User:      &wsText{Body: turn.User.Body, When: chatWhen(turn.User.CreatedAt)},
		Assistant: &wsText{Body: turn.Assistant.Body, When: chatWhen(turn.Assistant.CreatedAt)},
	}
	for _, row := range turn.Actions {
		out.Actions = append(out.Actions, storedActionView(row))
	}
	_ = conn.WriteJSON(out)
}

func (app *chatApp) writeSocketModel(conn *websocket.Conn, name string) {
	app.chatMu.Lock()
	defer app.chatMu.Unlock()
	settings, err := app.loadSettings()
	if err != nil {
		_ = conn.WriteJSON(wsServerMessage{Type: "error", Detail: err.Error()})
		return
	}
	backend, err := settings.activeBackend()
	if err != nil {
		_ = conn.WriteJSON(wsServerMessage{Type: "error", Detail: err.Error()})
		return
	}
	if err := app.setActiveModel(backend.ID, name); err != nil {
		_ = conn.WriteJSON(wsServerMessage{Type: "error", Detail: err.Error()})
		return
	}
	_ = conn.WriteJSON(wsServerMessage{Type: "model", Model: name})
}

func (app *chatApp) writeSocketClear(conn *websocket.Conn) {
	app.chatMu.Lock()
	defer app.chatMu.Unlock()
	if err := app.clearChat(); err != nil {
		_ = conn.WriteJSON(wsServerMessage{Type: "error", Detail: err.Error()})
		return
	}
	_ = conn.WriteJSON(wsServerMessage{Type: "cleared", Notice: "Conversation cleared."})
}

func (app *chatApp) writeSocketApply(conn *websocket.Conn, id uint) {
	app.chatMu.Lock()
	defer app.chatMu.Unlock()
	notice, err := app.applyStoredAction(id)
	if err != nil {
		_ = conn.WriteJSON(wsServerMessage{Type: "error", ID: id, Detail: err.Error()})
		return
	}
	_ = conn.WriteJSON(wsServerMessage{Type: "applied", ID: id, Notice: notice})
}

func storedActionView(row chatAction) actionView {
	return actionView{
		ID:       row.ActionID,
		Summary:  row.Summary,
		Status:   row.Status,
		Detail:   actionDetail(row.Payload),
		Result:   row.Result,
		CanApply: row.Status == "pending" || row.Status == "failed",
	}
}

func chatWhen(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("Jan 2, 15:04")
}
