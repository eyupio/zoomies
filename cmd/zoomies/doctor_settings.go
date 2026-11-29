package main

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/eyupio/zoomies/internal/config"
	"github.com/eyupio/zoomies/internal/store"
)

// stateDatabase is the database's name in a deployment's state folder, for a
// native install (database.path) and a container one (the data volume) alike.
const stateDatabase = "zoomies.db"

// layerSavedSettings puts the settings saved in the deployment's database over
// cfg, as the controller does when it starts, so that `zoomies doctor` judges a
// host by what the Settings page says and not only by zoomies.yaml. Without it a
// warning level changed on that page was ignored here, and the report disagreed
// with the controller's own.
//
// It is best effort and never an error: the database is opened read-only, which
// is safe beside the running controller for the reason a backup is, and a
// database that is missing, locked, newer than this binary or unreadable by this
// account leaves cfg as the file and environment made it.
//
// The database is looked for where the configuration says it is, and then
// beside the work directory. The second is how the host-health service on a
// container deployment finds it: its unit names the volume's work folder, and
// the volume's root holds the database.
//
// It reports whether a database was there and none could be read, which is not
// the same as there being none: the caller that asks every minute keeps what it
// had, so a database busy for one read does not swap the levels for the
// file's and back.
func layerSavedSettings(cfg *config.Config, workDir string) (unread bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, path := range savedSettingsDatabases(cfg.Database.Path, workDir) {
		st, err := store.Open(ctx, store.Options{Path: path, ReadOnly: true})
		if err != nil {
			continue
		}
		rows, err := st.InstanceSettings(ctx)
		_ = st.Close()
		if err != nil {
			continue
		}
		// No key: nothing read here is a secret, and a sealed row that cannot be
		// opened is a finding, not a failure.
		_, _ = cfg.Rebuild(rows, nil)
		return false
	}
	return len(savedSettingsDatabases(cfg.Database.Path, workDir)) > 0
}

// savedSettingsDatabases are the regular files a deployment's database could be,
// most likely first and without repeats.
func savedSettingsDatabases(configured, workDir string) []string {
	var candidates []string
	if configured != "" {
		candidates = append(candidates, configured)
	}
	if workDir != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(filepath.Clean(workDir)), stateDatabase))
	}
	var out []string
	seen := map[string]bool{}
	for _, p := range candidates {
		if seen[p] {
			continue
		}
		seen[p] = true
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			out = append(out, p)
		}
	}
	return out
}
