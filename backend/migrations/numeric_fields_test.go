package migrations

import (
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

func TestNumericFields_ConvertsExistingData(t *testing.T) {
	app := core.NewBaseApp(core.BaseAppConfig{DataDir: t.TempDir()})
	if err := app.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.ResetBootstrapState() })
	if err := app.RunAllMigrations(); err != nil {
		t.Fatal(err)
	}

	// PocketBase runs each migration inside a transaction.
	err := app.RunInTransaction(func(txApp core.App) error {
		if err := numericFieldsDown(txApp); err != nil {
			return err
		}
		items, err := txApp.FindCollectionByNameOrId("items")
		if err != nil {
			return err
		}
		record := core.NewRecord(items)
		record.Load(map[string]any{"name": "Abyss", "price": "80", "rating": "7.3"})
		if err := txApp.Save(record); err != nil {
			return err
		}
		return numericFieldsUp(txApp)
	})
	if err != nil {
		t.Fatal(err)
	}

	record, err := app.FindFirstRecordByData("items", "name", "Abyss")
	if err != nil {
		t.Fatal(err)
	}
	if price, ok := record.GetRaw("price").(float64); !ok || price != 80 {
		t.Errorf("price = %#v, want the number 80", record.GetRaw("price"))
	}
	if got := record.GetFloat("rating"); got != 7.3 {
		t.Errorf("rating = %v, want 7.3", got)
	}
}
