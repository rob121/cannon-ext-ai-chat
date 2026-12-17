package main

import (
	"net/http"

	"github.com/rob121/cannon/extension"
	"gorm.io/gorm"
)

const (
	dashboardBlockID    = "dashboard"
	dashboardBlockSpace = "admin-dashboard-widgets"
	dashboardBlockSort  = 40
	dashboardAdminPath  = "/admin/extension-apps/" + extensionName
)

const dashboardBlockHTML = `<div class="admin-form-card">
  <div class="admin-form-card-header">
    <div class="admin-form-card-heading">
      <h2 class="admin-form-card-title">AI Chat</h2>
      <p class="admin-form-card-desc">Draft articles and bios, or check that the AI connection is ready.</p>
    </div>
  </div>
  <div class="admin-form-card-body">
    <a class="btn-admin-primary" href="` + dashboardAdminPath + `" data-turbo-frame="_top">Open AI Chat</a>
  </div>
</div>`

func renderDashboardBlock(item string, req extension.WireRequest) extension.WireResponse {
	return extension.HTML(http.StatusOK, dashboardBlockHTML)
}

type dashboardBlockRow struct {
	BlockID          uint   `gorm:"primaryKey;column:block_id"`
	Name             string `gorm:"column:name"`
	Type             string `gorm:"column:type"`
	Space            string `gorm:"column:space"`
	Status           string `gorm:"column:status"`
	Sort             int    `gorm:"column:sort"`
	ExtensionName    string `gorm:"column:extension_name"`
	ExtensionBlockID string `gorm:"column:extension_block_id"`
	Metadata         string `gorm:"column:metadata"`
}

func (dashboardBlockRow) TableName() string { return "blocks" }

// ensureDashboardBlock places the AI Chat card on the admin dashboard once.
// An existing placement is left alone so sort, status, and spaces stay editable.
func ensureDashboardBlock() error {
	db, _, err := extension.OpenDB()
	if err != nil {
		return err
	}
	var count int64
	err = db.Model(&dashboardBlockRow{}).
		Where("type = ? AND extension_name = ? AND extension_block_id = ?", "extension", extensionName, dashboardBlockID).
		Count(&count).Error
	if err != nil || count > 0 {
		return err
	}
	row := dashboardBlockRow{
		Name:             "AI Chat",
		Type:             "extension",
		Space:            dashboardBlockSpace,
		Status:           "active",
		Sort:             dashboardBlockSort,
		ExtensionName:    extensionName,
		ExtensionBlockID: dashboardBlockID,
		Metadata:         `{"template_wrapper":"default/partials/blocks/plain.html"}`,
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		if err := tx.Exec(
			`INSERT INTO block_spaces (block_id, space, sort) VALUES (?, ?, ?)`,
			row.BlockID, dashboardBlockSpace, dashboardBlockSort,
		).Error; err != nil {
			return err
		}
		var groupIDs []uint
		if err := tx.Table("groups").
			Where("name IN ? AND status = ?", []string{"Administrators", "public"}, "active").
			Pluck("group_id", &groupIDs).Error; err != nil {
			return err
		}
		for _, groupID := range groupIDs {
			if err := tx.Exec(
				`INSERT INTO block_groups (block_block_id, group_group_id) VALUES (?, ?)`,
				row.BlockID, groupID,
			).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
