package main

import (
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestGuidanceText(t *testing.T) {
	if guidanceText("  ") != "" {
		t.Fatal("blank guidance should be omitted")
	}
	got := guidanceText("Use the site wrappers.")
	if got != "\nSite guidance:\nUse the site wrappers." {
		t.Fatalf("guidance %q", got)
	}
	if strings.Contains(systemPrompt, "keys-") {
		t.Fatal("system prompt contains a site theme class")
	}
}

func TestSiteContextIgnoresThemeMarkup(t *testing.T) {
	db := testSQLite(t)
	mustExec(t, db, `CREATE TABLE blocks (block_id INTEGER PRIMARY KEY, metadata TEXT)`)
	mustExec(t, db, `INSERT INTO blocks (metadata) VALUES ('{"content":"<div class=\"keys-band\"></div>"}')`)
	if strings.Contains(siteContext(db), "keys-") {
		t.Fatalf("site context %q", siteContext(db))
	}
}

func TestSplitAssistantReply(t *testing.T) {
	raw := "I drafted a post.\n```actions\n[{\"type\":\"create_article\",\"title\":\"Spring\",\"body\":\"<p>Hi</p>\",\"status\":\"published\"},{\"type\":\"create_block\",\"title\":\"Featured\",\"space\":\"home-featured\",\"body\":\"<p>Later</p>\"},{\"type\":\"ignore\"}]\n```"
	visible, actions := splitAssistantReply(raw)
	if visible != "I drafted a post." || len(actions) != 2 || actions[0].Title != "Spring" || actions[1].Space != "home-featured" {
		t.Fatalf("visible %q actions %#v", visible, actions)
	}
	visible, actions = splitAssistantReply("No change needed.")
	if visible != "No change needed." || actions != nil {
		t.Fatalf("plain visible %q actions %#v", visible, actions)
	}
	visible, actions = splitAssistantReply("```actions\nnot-json\n```")
	if actions != nil || !strings.Contains(visible, "not-json") {
		t.Fatalf("bad fence visible %q actions %#v", visible, actions)
	}
}

func TestApplyArticleAndBio(t *testing.T) {
	db := testSQLite(t)
	mustExec(t, db, `CREATE TABLE items (
		item_id INTEGER PRIMARY KEY AUTOINCREMENT,
		locale TEXT, title TEXT, slug TEXT, intro TEXT, body TEXT, status TEXT,
		featured BOOLEAN, featured_sort INTEGER, sort INTEGER, category_id INTEGER,
		created_at DATETIME, updated_at DATETIME
	)`)
	mustExec(t, db, `CREATE TABLE categories (category_id INTEGER PRIMARY KEY AUTOINCREMENT, slug TEXT)`)
	mustExec(t, db, `INSERT INTO categories (slug) VALUES ('news')`)
	mustExec(t, db, `CREATE TABLE bios_categories (
		category_id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT, title TEXT, slug TEXT, description TEXT, sort_order INTEGER, status TEXT,
		created_at DATETIME, updated_at DATETIME
	)`)
	mustExec(t, db, `CREATE TABLE bios_profiles (
		bio_id INTEGER PRIMARY KEY AUTOINCREMENT,
		category_id INTEGER, name TEXT, title TEXT, slug TEXT, summary TEXT, bio TEXT,
		image_url TEXT, email TEXT, phone TEXT, location TEXT, linkedin_url TEXT,
		sort_order INTEGER, status TEXT, created_at DATETIME, updated_at DATETIME
	)`)

	msg, err := applyArticle(db, proposedAction{
		Type: "create_article", Title: "Spring Care", Body: "<p>Mulch</p>", Status: "published", Category: "news",
	})
	if err != nil || !strings.Contains(msg, "spring-care") {
		t.Fatalf("article %q err %v", msg, err)
	}
	var status string
	if err := db.Table("items").Select("status").Where("slug = ?", "spring-care").Scan(&status).Error; err != nil {
		t.Fatal(err)
	}
	if status != "published" {
		t.Fatalf("status %s", status)
	}
	if _, err := applyArticle(db, proposedAction{Title: "Spring Care", Body: "again", Status: "live"}); err != nil {
		t.Fatal(err)
	}
	var draft string
	if err := db.Table("items").Select("status").Where("slug = ?", "spring-care-2").Scan(&draft).Error; err != nil {
		t.Fatal(err)
	}
	if draft != "draft" {
		t.Fatalf("second status %s", draft)
	}

	msg, err = applyBio(db, proposedAction{Type: "create_bio", Name: "Ada Lovelace", Title: "Director", Bio: "<p>Bio</p>"})
	if err != nil || !strings.Contains(msg, "ada-lovelace") {
		t.Fatalf("bio %q err %v", msg, err)
	}
	var count int64
	db.Table("bios_categories").Where("slug = ?", "leadership").Count(&count)
	if count != 1 {
		t.Fatalf("leadership categories %d", count)
	}

	mustExec(t, db, `CREATE TABLE blocks (
		block_id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL, type TEXT NOT NULL, space TEXT, status TEXT NOT NULL,
		sort INTEGER NOT NULL, extension_name TEXT, extension_block_id TEXT, metadata TEXT
	)`)
	mustExec(t, db, `CREATE TABLE block_spaces (
		block_space_id INTEGER PRIMARY KEY AUTOINCREMENT,
		block_id INTEGER NOT NULL, space TEXT NOT NULL, sort INTEGER NOT NULL
	)`)
	msg, err = applyBlock(db, proposedAction{
		Type: "create_block", Title: "Featured community", Space: "home-featured", Body: "<p>Placeholder</p>",
	})
	if err != nil || !strings.Contains(msg, "home-featured") {
		t.Fatalf("block %q err %v", msg, err)
	}

	mustExec(t, db, `CREATE TABLE menus (menu_id INTEGER PRIMARY KEY AUTOINCREMENT, menu_name TEXT, status TEXT)`)
	mustExec(t, db, `INSERT INTO menus (menu_name, status) VALUES ('header', 'active')`)
	mustExec(t, db, `CREATE TABLE routes (route_id INTEGER PRIMARY KEY AUTOINCREMENT, path TEXT, status TEXT)`)
	mustExec(t, db, `INSERT INTO routes (path, status) VALUES ('/communities', 'active')`)
	mustExec(t, db, `CREATE TABLE menu_items (
		menu_item_id INTEGER PRIMARY KEY AUTOINCREMENT,
		menu_id INTEGER NOT NULL, parent_id INTEGER, name TEXT NOT NULL, route_id INTEGER,
		class TEXT, target TEXT, status TEXT NOT NULL, sort INTEGER NOT NULL
	)`)
	msg, err = applyMenuItem(db, proposedAction{
		Type: "create_menu_item", Menu: "header", Name: "Communities", Path: "/communities",
	})
	if err != nil || !strings.Contains(msg, "header") {
		t.Fatalf("menu %q err %v", msg, err)
	}
	if _, err = applyMenuItem(db, proposedAction{Menu: "header", Name: "Missing", Path: "/nope"}); err == nil {
		t.Fatal("expected missing route to fail")
	}
}

func testSQLite(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/actions.sqlite"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func mustExec(t *testing.T, db *gorm.DB, sql string) {
	t.Helper()
	if err := db.Exec(sql).Error; err != nil {
		t.Fatal(err)
	}
}
