package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rob121/cannon/extension"
)

func TestDashboardBlockLinksToAdmin(t *testing.T) {
	handler := newServer().Handler()
	raw, err := json.Marshal(extension.WireRequest{
		Method:     http.MethodGet,
		BlockSpace: dashboardBlockSpace,
		BlockItem:  dashboardBlockID,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/block/"+dashboardBlockID, bytes.NewReader(raw))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("block HTTP %d %s", rec.Code, rec.Body.String())
	}
	var resp extension.WireResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d body %s", resp.StatusCode, resp.Body)
	}
	for _, want := range []string{"Open AI Chat", dashboardAdminPath, "admin-form-card"} {
		if !bytes.Contains([]byte(resp.Body), []byte(want)) {
			t.Fatalf("block HTML missing %q: %s", want, resp.Body)
		}
	}
}

func TestEnsureDashboardBlockOnce(t *testing.T) {
	setupExtensionDB(t)
	db, _, err := extension.OpenDB()
	if err != nil {
		t.Fatal(err)
	}
	stmts := []string{
		`CREATE TABLE blocks (
			block_id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			type TEXT NOT NULL,
			space TEXT,
			status TEXT NOT NULL DEFAULT "active",
			sort INTEGER NOT NULL DEFAULT 0,
			extension_name TEXT,
			extension_block_id TEXT,
			metadata TEXT
		)`,
		`CREATE TABLE block_spaces (
			block_space_id INTEGER PRIMARY KEY AUTOINCREMENT,
			block_id INTEGER NOT NULL,
			space TEXT NOT NULL,
			sort INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE groups (
			group_id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT "active"
		)`,
		`CREATE TABLE block_groups (
			block_block_id INTEGER,
			group_group_id INTEGER,
			PRIMARY KEY (block_block_id, group_group_id)
		)`,
		`INSERT INTO groups (name, status) VALUES ('Administrators', 'active'), ('public', 'active')`,
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := ensureDashboardBlock(); err != nil {
		t.Fatal(err)
	}
	if err := ensureDashboardBlock(); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Table("blocks").Where("extension_block_id = ?", dashboardBlockID).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("dashboard blocks = %d", count)
	}
	var space string
	if err := db.Table("block_spaces").Select("space").Take(&space).Error; err != nil {
		t.Fatal(err)
	}
	if space != dashboardBlockSpace {
		t.Fatalf("space %q", space)
	}
	if err := db.Table("block_groups").Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("group links = %d", count)
	}
}
