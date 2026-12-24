package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

func init() {
	m.Register(func(app core.App) error {
		return setLoanedToHidden(app, true)
	}, func(app core.App) error {
		return setLoanedToHidden(app, false)
	})
}

// setLoanedToHidden controls whether the public wishlist API includes borrowers' names.
func setLoanedToHidden(app core.App, hidden bool) error {
	items, err := app.FindCollectionByNameOrId("items")
	if err != nil {
		return err
	}

	// The field may have been removed in the admin UI.
	field := items.Fields.GetByName("loaned_to")
	if field == nil {
		return nil
	}
	field.SetHidden(hidden)

	return app.Save(items)
}
