package installer

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// notRoots gives paths to an account that is not root, as the installer gives a
// native install's configuration directory to the service's.
func notRoots(t *testing.T, paths ...string) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("only root acts on a record somebody else could write, and only root can make one")
	}
	for _, p := range paths {
		if err := os.Lchown(p, 4242, 4242); err != nil {
			t.Skipf("this sandbox will not change ownership: %v", err)
		}
	}
}

// The upgrade runs the Compose command the record names, and the update helper
// runs the upgrade as root whenever the service asks. A record the service
// could write would be the service choosing what root runs.
func TestRootActsOnNoDeploymentRecordSomebodyElseCouldHaveWritten(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(t *testing.T, dir string)
	}{
		{"the service wrote the record", func(t *testing.T, dir string) { notRoots(t, DeploymentRecordPath(dir)) }},
		{"the service owns the folder", func(t *testing.T, dir string) { notRoots(t, dir) }},
		{"anybody can write to the folder", func(t *testing.T, dir string) {
			notRoots(t)
			if err := os.Chmod(dir, 0o777); err != nil {
				t.Fatal(err)
			}
		}},
		{"the record is a link", func(t *testing.T, dir string) {
			notRoots(t)
			elsewhere := filepath.Join(t.TempDir(), "record")
			if err := errors.Join(os.Rename(DeploymentRecordPath(dir), elsewhere), os.Symlink(elsewhere, DeploymentRecordPath(dir))); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SUDO_UID", "")
			opts, _ := upgradeFixture(t, DeploymentCompose)
			tc.make(t, opts.ConfigDir)
			var ran []string
			opts.run = func(_ context.Context, name string, args ...string) (string, error) {
				ran = append(ran, name+" "+strings.Join(args, " "))
				return "", nil
			}
			_, backupErr := BackupBeforeUpgrade(context.Background(), opts)
			for what, err := range map[string]error{
				"upgrade":           Upgrade(context.Background(), opts),
				"backup":            backupErr,
				"deployment action": ControlDeployment(context.Background(), DeploymentControlOptions{ConfigDir: opts.ConfigDir, Action: DeploymentStart, run: opts.run}),
				"uninstall":         Uninstall(context.Background(), UninstallOptions{ConfigDir: opts.ConfigDir, StateDir: t.TempDir(), Yes: true, Out: io.Discard}),
			} {
				if err == nil || !strings.Contains(err.Error(), "sudo chown root") {
					t.Errorf("%s = %v, want a refusal that says how to put the record right", what, err)
				}
			}
			if len(ran) > 0 {
				t.Errorf("root ran %q on the word of that record", ran)
			}
			if _, ok := ReadDeploymentRecord(opts.ConfigDir); ok {
				t.Error("the record was read as this host's deployment")
			}
			if !exists(filepath.Join(opts.ConfigDir, ".env")) {
				t.Error("the uninstall that was refused removed something")
			}
		})
	}
}

// Who asked for root matters: an operator's own folder, under their own sudo,
// is theirs to use, and a native install's folder is the service's and holds no
// record at all, which is not a record to refuse.
func TestARecordRootMayUseIsStillUsed(t *testing.T) {
	t.Run("the person who ran sudo owns it", func(t *testing.T) {
		opts, _ := upgradeFixture(t, DeploymentCompose)
		notRoots(t, opts.ConfigDir, DeploymentRecordPath(opts.ConfigDir))
		t.Setenv("SUDO_UID", "4242")
		if _, ok := ReadDeploymentRecord(opts.ConfigDir); !ok {
			t.Error("an operator's own record was refused under their own sudo")
		}
	})
	t.Run("a native install has none", func(t *testing.T) {
		dir := t.TempDir()
		notRoots(t, dir)
		if _, err := readRecordFile(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("a native install's folder = %v, want no record", err)
		}
		if err := DeploymentRecordRefused(dir); err != nil {
			t.Errorf("a host with no record was refused: %v", err)
		}
	})
}
