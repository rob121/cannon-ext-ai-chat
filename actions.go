package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm"
)

var actionFence = regexp.MustCompile("(?s)```(?:actions|json)?\\s*(\\[.*?\\])\\s*```")

type proposedAction struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Slug     string `json:"slug"`
	Intro    string `json:"intro"`
	Body     string `json:"body"`
	Status   string `json:"status"`
	Name     string `json:"name"`
	Summary  string `json:"summary"`
	Bio      string `json:"bio"`
	Category string `json:"category"`
	Space    string `json:"space"`
	Menu     string `json:"menu"`
	Path     string `json:"path"`
	Parent   string `json:"parent"`
}

func splitAssistantReply(raw string) (visible string, actions []proposedAction) {
	match := actionFence.FindStringSubmatch(raw)
	if match == nil {
		return strings.TrimSpace(raw), nil
	}
	visible = strings.TrimSpace(raw[:strings.Index(raw, match[0])])
	var parsed []proposedAction
	if err := json.Unmarshal([]byte(match[1]), &parsed); err != nil {
		return strings.TrimSpace(raw), nil
	}
	out := make([]proposedAction, 0, len(parsed))
	for _, action := range parsed {
		action.Type = strings.TrimSpace(action.Type)
		switch action.Type {
		case "create_article", "create_bio", "create_block", "create_menu_item":
			out = append(out, action)
		}
	}
	if visible == "" {
		visible = "I prepared the site changes below. Review them before applying."
	}
	return visible, out
}

func actionSummary(action proposedAction) string {
	switch action.Type {
	case "create_article":
		status := action.Status
		if status == "" {
			status = "draft"
		}
		return fmt.Sprintf("Save %s article “%s”", status, strings.TrimSpace(action.Title))
	case "create_bio":
		return fmt.Sprintf("Add bio for %s", strings.TrimSpace(action.Name))
	case "create_block":
		return fmt.Sprintf("Add HTML block “%s” in %s", strings.TrimSpace(firstNonEmpty(action.Title, action.Name)), strings.TrimSpace(action.Space))
	case "create_menu_item":
		return fmt.Sprintf("Add “%s” to the %s menu", strings.TrimSpace(firstNonEmpty(action.Name, action.Title)), strings.TrimSpace(action.Menu))
	default:
		return action.Type
	}
}

func applyAction(db *gorm.DB, action proposedAction) (string, error) {
	switch action.Type {
	case "create_article":
		return applyArticle(db, action)
	case "create_bio":
		return applyBio(db, action)
	case "create_block":
		return applyBlock(db, action)
	case "create_menu_item":
		return applyMenuItem(db, action)
	default:
		return "", fmt.Errorf("unknown action %q", action.Type)
	}
}

func applyArticle(db *gorm.DB, action proposedAction) (string, error) {
	title := strings.TrimSpace(action.Title)
	body := strings.TrimSpace(action.Body)
	if title == "" || body == "" {
		return "", fmt.Errorf("an article needs a title and a body")
	}
	status := strings.TrimSpace(action.Status)
	if status != "published" && status != "pending" {
		status = "draft"
	}
	slug := uniqueSlug(db, "items", "slug", firstNonEmpty(action.Slug, slugify(title)))
	now := time.Now().UTC()
	row := map[string]any{
		"locale":        "en-US",
		"title":         title,
		"slug":          slug,
		"intro":         strings.TrimSpace(action.Intro),
		"body":          body,
		"status":        status,
		"featured":      false,
		"featured_sort": 0,
		"sort":          0,
		"created_at":    now,
		"updated_at":    now,
	}
	if categoryID, ok, err := categoryIDBySlug(db, action.Category); err != nil {
		return "", err
	} else if ok {
		row["category_id"] = categoryID
	}
	if err := db.Table("items").Create(row).Error; err != nil {
		return "", err
	}
	return fmt.Sprintf("Saved %s article “%s” (%s).", status, title, slug), nil
}

func applyBio(db *gorm.DB, action proposedAction) (string, error) {
	if !db.Migrator().HasTable("bios_profiles") || !db.Migrator().HasTable("bios_categories") {
		return "", fmt.Errorf("the Bios extension is not installed")
	}
	name := strings.TrimSpace(action.Name)
	bio := strings.TrimSpace(action.Bio)
	if name == "" || bio == "" {
		return "", fmt.Errorf("a bio needs a name and a biography")
	}
	categoryID, err := bioCategoryID(db, action.Category)
	if err != nil {
		return "", err
	}
	slug := uniqueSlug(db, "bios_profiles", "slug", slugify(name))
	now := time.Now().UTC()
	row := map[string]any{
		"category_id":  categoryID,
		"name":         name,
		"title":        strings.TrimSpace(action.Title),
		"slug":         slug,
		"summary":      strings.TrimSpace(action.Summary),
		"bio":          bio,
		"image_url":    "",
		"email":        "",
		"phone":        "",
		"location":     "",
		"linkedin_url": "",
		"sort_order":   0,
		"status":       "active",
		"created_at":   now,
		"updated_at":   now,
	}
	if err := db.Table("bios_profiles").Create(row).Error; err != nil {
		return "", err
	}
	return fmt.Sprintf("Added bio for %s (%s).", name, slug), nil
}

func applyBlock(db *gorm.DB, action proposedAction) (string, error) {
	if !db.Migrator().HasTable("blocks") || !db.Migrator().HasTable("block_spaces") {
		return "", fmt.Errorf("blocks are not available on this site")
	}
	name := strings.TrimSpace(firstNonEmpty(action.Title, action.Name))
	space := slugify(action.Space)
	body := strings.TrimSpace(action.Body)
	if name == "" || space == "" || body == "" {
		return "", fmt.Errorf("a block needs a title, a space, and HTML content")
	}
	raw, err := json.Marshal(map[string]string{"content": body})
	if err != nil {
		return "", err
	}
	var existing int64
	db.Table("block_spaces").Where("space = ?", space).Count(&existing)
	var maxSort int
	db.Table("block_spaces").Where("space = ?", space).Select("COALESCE(MAX(sort), 0)").Scan(&maxSort)
	sort := maxSort + 1
	if existing == 0 {
		sort = 1
	}
	row := map[string]any{
		"name":               name,
		"type":               "html",
		"space":              space,
		"status":             "active",
		"sort":               sort,
		"extension_name":     "",
		"extension_block_id": "",
		"metadata":           string(raw),
	}
	if err := db.Table("blocks").Create(row).Error; err != nil {
		return "", err
	}
	var blockID uint
	if err := db.Table("blocks").Select("block_id").Where("name = ? AND space = ?", name, space).Order("block_id desc").Limit(1).Scan(&blockID).Error; err != nil || blockID == 0 {
		return "", fmt.Errorf("could not save the block")
	}
	if err := db.Table("block_spaces").Create(map[string]any{
		"block_id": blockID,
		"space":    space,
		"sort":     sort,
	}).Error; err != nil {
		return "", err
	}
	note := fmt.Sprintf("Added HTML block “%s” in space %s.", name, space)
	if existing == 0 {
		note += fmt.Sprintf(" It appears where the template includes {{space %q}}.", space)
	}
	return note, nil
}

func applyMenuItem(db *gorm.DB, action proposedAction) (string, error) {
	if !db.Migrator().HasTable("menus") || !db.Migrator().HasTable("menu_items") || !db.Migrator().HasTable("routes") {
		return "", fmt.Errorf("menus are not available on this site")
	}
	label := strings.TrimSpace(firstNonEmpty(action.Name, action.Title))
	menuName := strings.TrimSpace(action.Menu)
	path := strings.TrimSpace(action.Path)
	if label == "" || menuName == "" || path == "" {
		return "", fmt.Errorf("a menu item needs a menu, a name, and a path")
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	var menuID uint
	if err := db.Table("menus").Select("menu_id").Where("lower(menu_name) = ?", strings.ToLower(menuName)).Limit(1).Scan(&menuID).Error; err != nil {
		return "", err
	}
	if menuID == 0 {
		return "", fmt.Errorf("there is no menu named %s", menuName)
	}
	var routeID uint
	if err := db.Table("routes").Select("route_id").Where("path = ? AND status = ?", path, "active").Limit(1).Scan(&routeID).Error; err != nil {
		return "", err
	}
	if routeID == 0 {
		return "", fmt.Errorf("no active route uses %s", path)
	}
	var parentID uint
	parentName := strings.TrimSpace(action.Parent)
	if parentName != "" {
		err := db.Table("menu_items").Select("menu_item_id").Where("menu_id = ? AND lower(name) = ?", menuID, strings.ToLower(parentName)).Order("sort asc").Limit(1).Scan(&parentID).Error
		if err != nil {
			return "", err
		}
		if parentID == 0 {
			return "", fmt.Errorf("the %s menu has no item named %s", menuName, parentName)
		}
	}
	query := db.Table("menu_items").Where("menu_id = ?", menuID)
	if parentID == 0 {
		query = query.Where("parent_id IS NULL")
	} else {
		query = query.Where("parent_id = ?", parentID)
	}
	var maxSort int
	query.Select("COALESCE(MAX(sort), 0)").Scan(&maxSort)
	row := map[string]any{
		"menu_id":  menuID,
		"name":     label,
		"route_id": routeID,
		"class":    "",
		"target":   "",
		"status":   "active",
		"sort":     maxSort + 1,
	}
	if parentID != 0 {
		row["parent_id"] = parentID
	}
	if err := db.Table("menu_items").Create(row).Error; err != nil {
		return "", err
	}
	if parentName != "" {
		return fmt.Sprintf("Added “%s” under %s in the %s menu, linking %s.", label, parentName, menuName, path), nil
	}
	return fmt.Sprintf("Added “%s” to the %s menu, linking %s.", label, menuName, path), nil
}

func guidanceText(notes string) string {
	notes = strings.TrimSpace(notes)
	if notes == "" {
		return ""
	}
	const maxGuidance = 4000
	if runes := []rune(notes); len(runes) > maxGuidance {
		notes = string(runes[:maxGuidance])
	}
	return "\nSite guidance:\n" + notes
}

func siteContext(db *gorm.DB) string {
	if db == nil {
		return ""
	}
	var buf strings.Builder
	if db.Migrator().HasTable("menus") {
		var names []string
		_ = db.Table("menus").Where("status = ?", "active").Order("menu_name").Pluck("menu_name", &names)
		if len(names) > 0 {
			buf.WriteString("\nMenus: ")
			buf.WriteString(strings.Join(names, ", "))
		}
	}
	if db.Migrator().HasTable("block_spaces") {
		var spaces []string
		_ = db.Table("block_spaces").Distinct("space").Order("space").Pluck("space", &spaces)
		if len(spaces) > 0 {
			buf.WriteString("\nBlock spaces: ")
			buf.WriteString(strings.Join(spaces, ", "))
		}
	}
	if db.Migrator().HasTable("routes") {
		var rows []struct {
			Name string
			Path string
		}
		_ = db.Table("routes").Select("name, path").
			Where("status = ? AND path NOT LIKE ? AND path NOT LIKE ? AND path NOT LIKE ?", "active", "/auth%", "/account%", "/content/%").
			Order("path").Limit(40).Find(&rows)
		if len(rows) > 0 {
			buf.WriteString("\nRoutes:")
			for _, row := range rows {
				fmt.Fprintf(&buf, "\n- %s %s", row.Name, row.Path)
			}
		}
	}
	if buf.Len() == 0 {
		return ""
	}
	return "\nCurrent site:" + buf.String()
}

func categoryIDBySlug(db *gorm.DB, slug string) (uint, bool, error) {
	slug = strings.TrimSpace(slug)
	if slug == "" || !db.Migrator().HasTable("categories") {
		return 0, false, nil
	}
	var row struct {
		ID uint `gorm:"column:category_id"`
	}
	err := db.Table("categories").Select("category_id").Where("slug = ?", slugify(slug)).Take(&row).Error
	if err == gorm.ErrRecordNotFound {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return row.ID, true, nil
}

func bioCategoryID(db *gorm.DB, slug string) (uint, error) {
	slug = slugify(firstNonEmpty(slug, "leadership"))
	var row struct {
		ID uint `gorm:"column:category_id"`
	}
	err := db.Table("bios_categories").Select("category_id").Where("slug = ?", slug).Take(&row).Error
	if err == nil {
		return row.ID, nil
	}
	if err != gorm.ErrRecordNotFound {
		return 0, err
	}
	now := time.Now().UTC()
	created := map[string]any{
		"name":        "Leadership",
		"title":       "Leadership",
		"slug":        slug,
		"description": "Profiles created from AI Chat.",
		"sort_order":  1,
		"status":      "active",
		"created_at":  now,
		"updated_at":  now,
	}
	if err := db.Table("bios_categories").Create(created).Error; err != nil {
		return 0, err
	}
	if err := db.Table("bios_categories").Select("category_id").Where("slug = ?", slug).Take(&row).Error; err != nil {
		return 0, err
	}
	return row.ID, nil
}

func uniqueSlug(db *gorm.DB, table, column, slug string) string {
	slug = slugify(slug)
	if slug == "" {
		slug = "entry"
	}
	candidate := slug
	for n := 2; ; n++ {
		var count int64
		db.Table(table).Where(column+" = ?", candidate).Count(&count)
		if count == 0 {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", slug, n)
	}
}

func slugify(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var buf strings.Builder
	dash := false
	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			buf.WriteRune(r)
			dash = false
			continue
		}
		if !dash && buf.Len() > 0 {
			buf.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(buf.String(), "-")
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
