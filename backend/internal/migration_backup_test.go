package internal

import (
	"os"
	"path/filepath"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// startApp opens the database in dir with migration backups on, without running migrations.
func startApp(t *testing.T, dir string) (*pocketbase.PocketBase, error) {
	t.Helper()
	app := pocketbase.NewWithConfig(pocketbase.Config{DefaultDataDir: dir})
	backupBeforeMigrations(app)
	t.Cleanup(func() { _ = app.ResetBootstrapState() })
	return app, app.Bootstrap()
}

func countBackups(t *testing.T, dir string) int {
	t.Helper()
	backups, err := filepath.Glob(filepath.Join(dir, "backups", "pre-migration-*.zip"))
	if err != nil {
		t.Fatal(err)
	}
	return len(backups)
}

// outdatedDataDir returns a database with one migration still to run.
func outdatedDataDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	app, err := startApp(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.RunAllMigrations(); err != nil {
		t.Fatal(err)
	}
	if got := countBackups(t, dir); got != 0 {
		t.Fatalf("new database made %d backups, want 0", got)
	}
	if _, err := core.NewMigrationsRunner(app, core.AppMigrations).Down(1); err != nil {
		t.Fatal(err)
	}
	if err := app.ResetBootstrapState(); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestBackupBeforeMigrations(t *testing.T) {
	dir := outdatedDataDir(t)

	app, err := startApp(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := countBackups(t, dir); got != 1 {
		t.Fatalf("made %d backups before migrating, want 1", got)
	}
	if err := app.RunAllMigrations(); err != nil {
		t.Fatal(err)
	}
	_ = app.ResetBootstrapState()

	if _, err := startApp(t, dir); err != nil {
		t.Fatal(err)
	}
	if got := countBackups(t, dir); got != 1 {
		t.Errorf("have %d backups after an up-to-date start, want 1", got)
	}
}

func TestBackupBeforeMigrations_StopsIfBackupFails(t *testing.T) {
	dir := outdatedDataDir(t)
	// A file where the backups directory should be makes the backup fail.
	if err := os.WriteFile(filepath.Join(dir, "backups"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := startApp(t, dir); err == nil {
		t.Error("want startup to fail when the backup does")
	}
}
