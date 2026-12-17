package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/rob121/cannon-ext-ai-chat/api"
	"github.com/rob121/cannon/extension"
	"gorm.io/gorm"
)

const (
	maxChatRunes    = 8000
	historyMessages = 20
	systemPrompt    = `You help an administrator update a Cannon CMS site. Reply in plain language.
When the administrator asks for a site change, end the reply with one fenced block and no other code fence. Use only these types:

` + "```actions" + `
[{"type":"create_block","title":"Welcome","space":"main","body":"<h2>Welcome</h2><p>Placeholder copy to replace later.</p>"}]
` + "```" + `

Put every requested change in one JSON array inside that fence.
create_article stays draft unless the administrator explicitly asks to publish.
create_block adds an HTML block. space is a template space listed below. Write placeholder HTML in body when they ask for boilerplate. Follow the site guidance when it is included.
create_menu_item adds a link to an existing menu. path must be one of the routes listed below. parent is an existing item name in that menu, or empty for a top-level item.
Do not refuse blocks or menu items. Propose the action. Omit the fence when no site change is requested.`
)

type chatMessage struct {
	MessageID uint      `gorm:"primaryKey;column:message_id"`
	Role      string    `gorm:"size:16;not null"`
	Body      string    `gorm:"type:text;not null"`
	CreatedAt time.Time `gorm:"not null"`
}

type chatAction struct {
	ActionID  uint      `gorm:"primaryKey;column:action_id"`
	MessageID uint      `gorm:"index;not null"`
	Kind      string    `gorm:"size:32;not null"`
	Summary   string    `gorm:"size:512;not null"`
	Payload   string    `gorm:"type:text;not null"`
	Status    string    `gorm:"size:16;not null;index"`
	Result    string    `gorm:"type:text"`
	CreatedAt time.Time `gorm:"not null"`
	UpdatedAt time.Time `gorm:"not null"`
}

func (app *chatApp) db() (*gorm.DB, error) {
	db, _, err := extension.OpenDB()
	return db, err
}

func (app *chatApp) migrateChat(db *gorm.DB) error {
	if err := db.Table(app.messagesTable).AutoMigrate(&chatMessage{}); err != nil {
		return err
	}
	if err := db.Table(app.actionsTable).AutoMigrate(&chatAction{}); err != nil {
		return err
	}
	return db.Table(app.modelsTable).AutoMigrate(&catalogModel{})
}

type chatTurn struct {
	Notice    string
	User      chatMessage
	Assistant chatMessage
	Actions   []chatAction
}

func (app *chatApp) sendChat(ctx context.Context, text string) (chatTurn, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return chatTurn{}, fmt.Errorf("enter a message")
	}
	if len([]rune(text)) > maxChatRunes {
		return chatTurn{}, fmt.Errorf("message is too long")
	}
	db, err := app.db()
	if err != nil {
		return chatTurn{}, err
	}
	now := time.Now().UTC()
	userRow := chatMessage{Role: "user", Body: text, CreatedAt: now}
	if err := db.Table(app.messagesTable).Create(&userRow).Error; err != nil {
		return chatTurn{}, err
	}
	turn := chatTurn{User: userRow}
	history, err := app.recentMessages(db)
	if err != nil {
		return turn, err
	}
	settings, err := app.loadSettings()
	if err != nil {
		return turn, err
	}
	backend, err := settings.activeBackend()
	if err != nil {
		return turn, err
	}
	messages := make([]api.Message, 0, len(history)+1)
	messages = append(messages, api.Message{Role: "system", Content: systemPrompt + siteContext(db) + guidanceText(settings.SiteGuidance)})
	for _, row := range history {
		messages = append(messages, api.Message{Role: row.Role, Content: row.Body})
	}
	reply, err := app.complete(ctx, backend, messages)
	if err != nil {
		return turn, err
	}
	visible, actions := splitAssistantReply(reply)
	assistant := chatMessage{Role: "assistant", Body: visible, CreatedAt: time.Now().UTC()}
	if err := db.Table(app.messagesTable).Create(&assistant).Error; err != nil {
		return turn, err
	}
	turn.Assistant = assistant
	for _, action := range actions {
		raw, err := json.Marshal(action)
		if err != nil {
			return turn, err
		}
		row := chatAction{
			MessageID: assistant.MessageID,
			Kind:      action.Type,
			Summary:   actionSummary(action),
			Payload:   string(raw),
			Status:    "pending",
			CreatedAt: time.Now().UTC(),
			UpdatedAt: time.Now().UTC(),
		}
		if err := db.Table(app.actionsTable).Create(&row).Error; err != nil {
			return turn, err
		}
		turn.Actions = append(turn.Actions, row)
	}
	if len(actions) == 0 {
		turn.Notice = "Reply saved."
	} else {
		turn.Notice = fmt.Sprintf("Reply saved with %d change(s) waiting for review.", len(actions))
	}
	return turn, nil
}

func (app *chatApp) clearChat() error {
	db, err := app.db()
	if err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM " + app.actionsTable).Error; err != nil {
			return err
		}
		return tx.Exec("DELETE FROM " + app.messagesTable).Error
	})
}

func (app *chatApp) recentMessages(db *gorm.DB) ([]chatMessage, error) {
	var rows []chatMessage
	err := db.Table(app.messagesTable).Order("message_id desc").Limit(historyMessages).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	return rows, nil
}

func (app *chatApp) applyStoredAction(id uint) (string, error) {
	db, err := app.db()
	if err != nil {
		return "", err
	}
	var row chatAction
	err = db.Table(app.actionsTable).Where("action_id = ?", id).Take(&row).Error
	if err == gorm.ErrRecordNotFound {
		return "", fmt.Errorf("change not found")
	}
	if err != nil {
		return "", err
	}
	if row.Status == "applied" {
		if strings.TrimSpace(row.Result) == "" {
			return "This change was already applied.", nil
		}
		return row.Result, nil
	}
	if row.Status != "pending" && row.Status != "failed" {
		return "", fmt.Errorf("this change is %s", row.Status)
	}
	var action proposedAction
	if err := json.Unmarshal([]byte(row.Payload), &action); err != nil {
		return "", err
	}
	result, applyErr := applyAction(db, action)
	status := "applied"
	if applyErr != nil {
		status = "failed"
		result = applyErr.Error()
	}
	update := map[string]any{
		"status":     status,
		"result":     result,
		"updated_at": time.Now().UTC(),
	}
	if err := db.Table(app.actionsTable).Where("action_id = ? AND status IN ?", id, []string{"pending", "failed"}).Updates(update).Error; err != nil {
		return "", err
	}
	if applyErr != nil {
		return "", applyErr
	}
	return result, nil
}
