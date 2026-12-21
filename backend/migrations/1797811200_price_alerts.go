package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
)

func init() {
	m.Register(func(app core.App) error {
		zero := types.Pointer(0.0)

		settings := core.NewBaseCollection("alert_settings")
		// 0 skips a field's Min check, so fields that must not be 0 are also required.
		settings.Fields.Add(
			&core.BoolField{Name: "enabled"},
			&core.EmailField{Name: "email"},
			&core.NumberField{Name: "drop_percent", Min: zero, Max: types.Pointer(99.0)},
			&core.NumberField{Name: "baseline_days", Required: true, OnlyInt: true, Min: types.Pointer(7.0), Max: types.Pointer(365.0)},
			&core.NumberField{Name: "low_months", OnlyInt: true, Min: zero, Max: types.Pointer(12.0)},
			&core.NumberField{Name: "low_margin_percent", Min: zero, Max: types.Pointer(99.0)},
			&core.NumberField{Name: "min_saving", Min: zero},
			&core.NumberField{Name: "repeat_drop_percent", Min: zero, Max: types.Pointer(99.0)},
			&core.NumberField{Name: "repeat_days", OnlyInt: true, Min: zero},
			&core.NumberField{Name: "max_price", Min: zero},
			&core.NumberField{Name: "lowest_priority", Required: true, OnlyInt: true, Min: types.Pointer(1.0), Max: types.Pointer(5.0)},
			&core.NumberField{Name: "failure_runs", OnlyInt: true, Min: zero},
			&core.NumberField{Name: "failed_runs", OnlyInt: true, Min: zero},
			&core.TextField{Name: "last_error"},
			&core.DateField{Name: "failure_sent_at"},
		)
		if err := app.Save(settings); err != nil {
			return err
		}

		record := core.NewRecord(settings)
		record.Load(map[string]any{
			"enabled":             true,
			"drop_percent":        25,
			"baseline_days":       90,
			"low_months":          6,
			"low_margin_percent":  5,
			"min_saving":          10,
			"repeat_drop_percent": 5,
			"repeat_days":         30,
			"lowest_priority":     5,
			"failure_runs":        2,
		})
		if err := app.Save(record); err != nil {
			return err
		}

		items, err := app.FindCollectionByNameOrId("items")
		if err != nil {
			return err
		}
		items.Fields.Add(
			&core.NumberField{Name: "alert_price", Hidden: true},
			&core.DateField{Name: "alerted_at", Hidden: true},
		)

		return app.Save(items)
	}, func(app core.App) error {
		items, err := app.FindCollectionByNameOrId("items")
		if err != nil {
			return err
		}
		items.Fields.RemoveByName("alert_price")
		items.Fields.RemoveByName("alerted_at")
		if err := app.Save(items); err != nil {
			return err
		}

		settings, err := app.FindCollectionByNameOrId("alert_settings")
		if err != nil {
			return err
		}

		return app.Delete(settings)
	})
}
