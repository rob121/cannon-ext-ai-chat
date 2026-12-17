package main

import (
	"testing"
	"time"

	"github.com/rob121/cannon/extension"
)

func TestClearChatRemovesMessagesAndProposals(t *testing.T) {
	setupExtensionDB(t)
	info := extension.Info{Name: extensionName}
	app := &chatApp{
		messagesTable: extension.TableName(info.TablePrefix(), "messages"),
		actionsTable:  extension.TableName(info.TablePrefix(), "actions"),
		modelsTable:   extension.TableName(info.TablePrefix(), "models"),
	}
	db, err := app.db()
	if err != nil {
		t.Fatal(err)
	}
	if err := app.migrateChat(db); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	message := chatMessage{Role: "user", Body: "Hello", CreatedAt: now}
	if err := db.Table(app.messagesTable).Create(&message).Error; err != nil {
		t.Fatal(err)
	}
	action := chatAction{
		MessageID: message.MessageID,
		Kind:      "create_article",
		Summary:   "Draft",
		Payload:   `{"type":"create_article"}`,
		Status:    "pending",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := db.Table(app.actionsTable).Create(&action).Error; err != nil {
		t.Fatal(err)
	}
	if err := app.clearChat(); err != nil {
		t.Fatal(err)
	}
	var messages, actions int64
	if err := db.Table(app.messagesTable).Count(&messages).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Table(app.actionsTable).Count(&actions).Error; err != nil {
		t.Fatal(err)
	}
	if messages != 0 || actions != 0 {
		t.Fatalf("messages=%d actions=%d", messages, actions)
	}
}
