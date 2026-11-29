package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/eyupio/zoomies/internal/config"
	"github.com/eyupio/zoomies/internal/store"
)

// savedDatabase makes a deployment's database with the disk warning levels an
// operator saved on the Settings page.
func savedDatabase(t *testing.T, path string, percent, gib string) {
	t.Helper()
	st, err := store.Open(context.Background(), store.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	err = st.PutInstanceSettings(context.Background(), "test", []store.InstanceSetting{
		{Key: "agent.disk.warn_free_percent", Value: percent},
		{Key: "agent.disk.warn_free_gib", Value: gib},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
}

// A level changed on the Settings page is a stored setting, and zoomies doctor
// used to read only zoomies.yaml and the environment, so its report disagreed
// with the controller's about the same host.
func TestDoctorJudgesAHostByTheWarningLevelsSavedOnTheSettingsPage(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "zoomies.db")
	savedDatabase(t, db, "35", "75")

	cfg := config.Default()
	cfg.Database.Path = db
	layerSavedSettings(cfg, "")
	if cfg.Agent.Disk.WarnFreePercent != 35 || cfg.Agent.Disk.WarnFreeGiB != 75 {
		t.Fatalf("levels = %+v, want the saved 35%% and 75 GiB", cfg.Agent.Disk)
	}
}

// The host-health service on a container deployment has no zoomies.yaml and its
// unit names only the work folder inside the data volume, so the database is
// found beside it.
func TestDoctorFindsAContainerDeploymentsDatabaseBesideItsWorkDirectory(t *testing.T) {
	volume := t.TempDir()
	savedDatabase(t, filepath.Join(volume, "zoomies.db"), "20", "40")

	cfg := config.Default()
	cfg.Database.Path = filepath.Join(t.TempDir(), "not-here.db") // the container's path means nothing on the host
	layerSavedSettings(cfg, filepath.Join(volume, "work"))
	if cfg.Agent.Disk.WarnFreePercent != 20 || cfg.Agent.Disk.WarnFreeGiB != 40 {
		t.Fatalf("levels = %+v, want the saved 20%% and 40 GiB", cfg.Agent.Disk)
	}
}

// Where the database cannot be read the report is made from the file and the
// environment, as it always was, and nothing is created on the way: a database
// opened to look must not appear where there was none.
func TestDoctorKeepsTheFileLevelsWhereThereIsNoDatabaseToRead(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "zoomies.db")
	cfg := config.Default()
	cfg.Database.Path = missing
	cfg.Agent.Disk.WarnFreePercent = 12
	layerSavedSettings(cfg, filepath.Join(dir, "work"))
	if cfg.Agent.Disk.WarnFreePercent != 12 || cfg.Agent.Disk.WarnFreeGiB != 10 {
		t.Fatalf("levels = %+v, want the file's 12%% and the default 10 GiB", cfg.Agent.Disk)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("looking for a database created %s: %v", missing, err)
	}

	// A file that is not a database is left alone too.
	garbage := filepath.Join(dir, "garbage.db")
	if err := os.WriteFile(garbage, []byte("not sqlite"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.Database.Path = garbage
	layerSavedSettings(cfg, "")
	if cfg.Agent.Disk.WarnFreePercent != 12 {
		t.Fatalf("levels = %+v after an unreadable database", cfg.Agent.Disk)
	}
}

func TestTheSameDatabaseIsNotTriedTwice(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "zoomies.db")
	if err := os.WriteFile(db, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// The configured path and the one beside the work directory are the same file.
	got := savedSettingsDatabases(db, filepath.Join(dir, "work"))
	if len(got) != 1 || got[0] != db {
		t.Fatalf("candidates = %v, want %s once", got, db)
	}
	if got := savedSettingsDatabases("", ""); len(got) != 0 {
		t.Fatalf("candidates = %v, want none", got)
	}
}

// The watching reporter asks once a minute, and a level changed on the Settings
// page has to reach the report without restarting the service, so the answer is
// read again each time and never kept.
func TestTheWatchingReporterSeesALevelChangedOnTheSettingsPageWithoutARestart(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "zoomies.db")
	savedDatabase(t, db, "35", "75")
	file := filepath.Join(dir, "zoomies.yaml")
	if err := os.WriteFile(file, []byte("database:\n  path: "+db+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got := savedDiskLevels(file, "")
	if got == nil || got.WarnFreePercent != 35 || got.WarnFreeGiB != 75 {
		t.Fatalf("first read = %+v, want 35%% and 75 GiB", got)
	}

	st, err := store.Open(context.Background(), store.Options{Path: db})
	if err != nil {
		t.Fatal(err)
	}
	err = st.PutInstanceSettings(context.Background(), "test", []store.InstanceSetting{{Key: "agent.disk.warn_free_gib", Value: "5"}})
	_ = st.Close()
	if err != nil {
		t.Fatal(err)
	}
	if got := savedDiskLevels(file, ""); got == nil || got.WarnFreeGiB != 5 || got.WarnFreePercent != 35 {
		t.Fatalf("second read = %+v, want the new 5 GiB and the unchanged 35%%", got)
	}

	if savedDiskLevels(filepath.Join(dir, "no-such.yaml"), "") != nil {
		t.Fatal("an unreadable configuration should give no levels, so the previous ones stand")
	}
}

// A database that is there and cannot be read this minute is not one that says
// nothing. Answering with the file's levels would swap the warning for one tick
// and swap it back, so the reporter is told nothing and keeps what it had.
func TestADatabaseThatCannotBeReadLeavesTheReportersLevelsAsTheyWere(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "zoomies.db")
	if err := os.WriteFile(db, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "zoomies.yaml")
	if err := os.WriteFile(file, []byte("database:\n  path: "+db+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := savedDiskLevels(file, ""); got != nil {
		t.Fatalf("levels = %+v, want none so the previous ones stand", got)
	}
}
