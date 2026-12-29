package internal

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const lockfileHashMarker = ".wishlist-lockfile-hash"

type buildMode int

const (
	buildModeCached buildMode = iota
	buildModeForceReinstall
)

func lockfileHash(buildDir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(buildDir, "package-lock.json"))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func shouldInstallDeps(buildDir string, mode buildMode) (bool, string) {
	if mode == buildModeForceReinstall {
		return true, "force reinstall"
	}

	nmInfo, err := os.Stat(filepath.Join(buildDir, "node_modules"))
	if err != nil || !nmInfo.IsDir() {
		return true, "node_modules missing"
	}

	markerBytes, err := os.ReadFile(filepath.Join(buildDir, "node_modules", lockfileHashMarker))
	if err != nil {
		return true, "marker missing"
	}

	current, err := lockfileHash(buildDir)
	if err != nil {
		return true, "lockfile unreadable"
	}

	if string(markerBytes) != current {
		return true, "lockfile changed"
	}

	return false, "lockfile unchanged"
}

func (b *Backend) buildFrontend(mode buildMode) error {
	start := time.Now()

	b.Logger().Info("Building frontend")

	if err := b.resolveBuildDir(); err != nil {
		return err
	}

	if err := b.ensureDependencies(mode); err != nil {
		return err
	}

	if err := b.runNpm("build"); err != nil {
		return err
	}

	if b.deployCF {
		if err := b.runNpm("deploy"); err != nil {
			return err
		}
	}

	b.Logger().
		With("duration", time.Since(start).String()).
		Info("Frontend build completed")

	return nil
}

func (b *Backend) resolveBuildDir() error {
	if stat, err := os.Stat(b.buildDir); os.IsNotExist(err) || (err == nil && !stat.IsDir()) {
		possiblePaths := []string{"./frontend", "../frontend"}

		var validPath string
		for _, path := range possiblePaths {
			if stat, err = os.Stat(path); err == nil && stat.IsDir() {
				validPath = path
				break
			}
		}

		if validPath == "" {
			return errors.New("no valid frontend directory found")
		}

		b.Logger().
			With("old_path", b.buildDir).
			With("new_path", validPath).
			Info("Updating frontend build directory path")
		b.buildDir = validPath
	}

	fullPath, err := filepath.Abs(b.buildDir)
	if err != nil {
		b.Logger().
			With("path", b.buildDir).
			With("error", err).
			Error("Failed to get absolute path for frontend directory")
		return err
	}

	if b.buildDir != fullPath {
		b.Logger().
			With("old_path", b.buildDir).
			With("new_path", fullPath).
			Info("Updating frontend build directory path")
		b.buildDir = fullPath
	}

	return nil
}

func (b *Backend) ensureDependencies(mode buildMode) error {
	install, reason := shouldInstallDeps(b.buildDir, mode)
	if !install {
		b.Logger().
			With("reason", reason).
			Info("Skipping npm install (lockfile unchanged)")
		return nil
	}

	b.Logger().
		With("reason", reason).
		Info("Installing frontend dependencies")

	cmd := b.npmCommand(false, "ci", "--prefer-offline", "--no-audit", "--no-fund")

	if output, err := cmd.CombinedOutput(); err != nil {
		b.Logger().
			With("error", err, "output", string(output)).
			Error("Failed to build frontend (npm ci)")
		return err
	}

	hash, err := lockfileHash(b.buildDir)
	if err != nil {
		b.Logger().
			With("error", err).
			Warn("Skipping lockfile-hash marker write (lockfile unreadable after install)")
		return nil
	}

	markerPath := filepath.Join(b.buildDir, "node_modules", lockfileHashMarker)
	if err := os.WriteFile(markerPath, []byte(hash), 0o644); err != nil {
		b.Logger().
			With("error", err).
			With("path", markerPath).
			Warn("Failed to write lockfile-hash marker")
		return nil
	}

	return nil
}

// npmCommand prepares an npm command without our credentials in its environment, as npm packages
// can run any code. Only deploys get the Cloudflare ones.
func (b *Backend) npmCommand(deploy bool, args ...string) *exec.Cmd {
	cmd := exec.Command("npm", args...)
	cmd.Dir = b.buildDir
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "BGG_") || (!deploy && strings.HasPrefix(kv, "CLOUDFLARE_"))
	})
	return cmd
}

func (b *Backend) runNpm(script string) error {
	cmd := b.npmCommand(script == "deploy", "run", script)

	if output, err := cmd.CombinedOutput(); err != nil {
		b.Logger().
			With("error", err, "output", string(output)).
			Error("Failed to run frontend script (npm run " + script + ")")
		return err
	}

	return nil
}
