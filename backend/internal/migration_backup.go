package internal

import (
	"fmt"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// backupBeforeMigrations backs up an existing database at startup if it has migrations to run.
// Migrations can't do this themselves: they run in a transaction, where SQLite can't back up.
func backupBeforeMigrations(app core.App) {
	app.OnBootstrap().BindFunc(func(e *core.BootstrapEvent) error {
		if err := e.Next(); err != nil {
			return err
		}

		var files []string
		if err := e.App.DB().Select("file").From(core.DefaultMigrationsTable).Column(&files); err != nil {
			return fmt.Errorf("failed to check for new migrations: %w", err)
		}
		applied := make(map[string]bool, len(files))
		for _, file := range files {
			applied[file] = true
		}

		existing, waiting := false, false
		for _, migration := range core.AppMigrations.Items() {
			if applied[migration.File] {
				existing = true
			} else {
				waiting = true
			}
		}
		if !existing || !waiting {
			return nil
		}

		name := fmt.Sprintf("pre-migration-%s.zip", time.Now().UTC().Format("20060102-150405"))
		if err := e.App.CreateBackup(name); err != nil {
			return fmt.Errorf("stopped before migrating the database because the backup failed: %w", err)
		}
		e.App.Logger().With("name", name).Info("Backed up the database before migrating")

		return nil
	})
}
