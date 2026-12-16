package main

import (
	"testing"

	"github.com/rob121/cannon/extension"
)

func TestCatalogMarksRetiredModelsInactive(t *testing.T) {
	setupExtensionDB(t)
	info := extension.Info{Name: extensionName}
	app := &chatApp{
		info:          info,
		modelsTable:   extension.TableName(info.TablePrefix(), "models"),
		settingsTable: extension.TableName(info.TablePrefix(), "settings"),
	}
	if err := app.syncCatalog(providerOpenAI, []string{"gpt-4o"}); err != nil {
		t.Fatal(err)
	}
	options := app.catalogOptions(providerOpenAI, "gpt-4o-mini")
	var miniInactive, fourSelected bool
	for _, option := range options {
		if option.Name == "gpt-4o-mini" && !option.Active {
			miniInactive = true
		}
		if option.Name == "gpt-4o" && option.Active && option.Selected {
			fourSelected = true
		}
	}
	if !miniInactive || !fourSelected {
		t.Fatalf("options %+v", options)
	}
	chosen, ok := app.chooseActive(providerOpenAI, "gpt-4o-mini")
	if !ok || chosen != "gpt-4o" {
		t.Fatalf("chosen %q ok %v", chosen, ok)
	}
	if err := app.setActiveModel(providerOpenAI, "gpt-4o-mini"); err == nil {
		t.Fatal("inactive model was accepted")
	}
}
