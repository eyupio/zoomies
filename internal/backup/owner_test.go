//go:build unix

package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

// ownedByAnother makes dir belong to somebody other than root and returns who.
// Root can give a directory away, and anybody else already is that somebody, so
// the tests that follow run, and mean the same thing, under either.
func ownedByAnother(t *testing.T, dir string) (uid, gid int) {
	t.Helper()
	if os.Geteuid() == 0 {
		if err := os.Chown(dir, 4242, 4243); err != nil {
			t.Skipf("this sandbox will not change ownership: %v", err)
		}
	}
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	uid, gid, _ = fileOwner(fi)
	return uid, gid
}

type chownCall struct {
	path     string
	uid, gid int
}

// recordChown stands in for (*os.File).Chown, so the choice of who gets the
// copy is tested without needing to be root to see it made.
func recordChown(calls *[]chownCall, failOn ...string) func(*os.File, int, int) error {
	return func(f *os.File, uid, gid int) error {
		*calls = append(*calls, chownCall{filepath.Clean(f.Name()), uid, gid})
		if slices.Contains(failOn, filepath.Base(f.Name())) {
			return errors.New("operation not permitted")
		}
		return nil
	}
}

// aStagedCopy is a finished backup in a directory of its own, as takeIn leaves
// it for deliver.
func aStagedCopy(t *testing.T) string {
	t.Helper()
	from := filepath.Join(t.TempDir(), DirPrefix+"20260101-000000")
	if err := os.Mkdir(from, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{DBName, ManifestName} {
		if err := os.WriteFile(filepath.Join(from, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return from
}

// placeOf is findPlace for a directory that somebody the test is not running as
// owns, whoever it is running as.
func placeOf(t *testing.T, root string) *place {
	t.Helper()
	p, err := findPlace(root)
	if err != nil {
		t.Fatalf("findPlace: %v", err)
	}
	t.Cleanup(func() { p.at.Close() })
	p.uid, p.gid = 4242, 4243
	return p
}

// The service that lists and prunes the backups runs as the account that owns
// their directory. A copy that stays root's is one it cannot open, which is how
// an upgrade once left a backup the retention could not see. A directory root
// had to make on the way is one the service could not write to at all.
func TestADeliveredCopyIsGivenToTheOwnerOfTheDirectoryItGoesIn(t *testing.T) {
	state := t.TempDir()
	root := filepath.Join(state, "copies", "zoomies")
	var calls []chownCall
	id, notGiven, err := placeOf(t, root).deliver(aStagedCopy(t), recordChown(&calls))
	if err != nil || notGiven != nil {
		t.Fatalf("deliver: %v, not given: %v", err, notGiven)
	}
	dest := filepath.Join(root, id)
	want := []string{filepath.Join(state, "copies"), root, filepath.Join(dest, ManifestName), filepath.Join(dest, DBName), dest}
	var got []string
	for _, c := range calls {
		got = append(got, c.path)
		if c.uid != 4242 || c.gid != 4243 {
			t.Errorf("%s was given to %d:%d, want 4242:4243", c.path, c.uid, c.gid)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("handed over %v, want %v", got, want)
	}
	if b, err := os.ReadFile(filepath.Join(dest, DBName)); err != nil || string(b) != DBName {
		t.Errorf("the delivered database holds %q, %v", b, err)
	}
}

// A directory of root's is meant to stay that way, and so is a copy in it.
func TestACopyForADirectoryOfRootsStaysRoots(t *testing.T) {
	p := placeOf(t, t.TempDir())
	p.uid, p.gid = 0, 0
	var calls []chownCall
	if _, _, err := p.deliver(aStagedCopy(t), recordChown(&calls)); err != nil {
		t.Fatal(err)
	}
	if len(calls) > 0 {
		t.Errorf("gave away %v", calls)
	}
}

// A share that cannot change ownership fails every file alike, and the copy is
// sound all the same: the rest are still tried, and the failure is reported.
func TestHandingOnGoesOnAfterAFileCannotBeGiven(t *testing.T) {
	root := t.TempDir()
	var calls []chownCall
	id, notGiven, err := placeOf(t, root).deliver(aStagedCopy(t), recordChown(&calls, DBName))
	if err != nil {
		t.Fatalf("a copy that could not be given away was not kept: %v", err)
	}
	if notGiven == nil {
		t.Error("a file that could not be given was not reported")
	}
	if len(calls) != 3 {
		t.Errorf("tried %v, want both files and the copy's directory", calls)
	}
	if _, err := os.Stat(filepath.Join(root, id, ManifestName)); err != nil {
		t.Error(err)
	}
}

// Two copies in one second are two copies.
func TestADeliveredCopyDoesNotReplaceOneOfTheSameName(t *testing.T) {
	root, from := t.TempDir(), aStagedCopy(t)
	if err := os.Mkdir(filepath.Join(root, filepath.Base(from)), 0o700); err != nil {
		t.Fatal(err)
	}
	id, _, err := placeOf(t, root).deliver(from, recordChown(new([]chownCall)))
	if err != nil || id != filepath.Base(from)+"-2" {
		t.Errorf("deliver = %q, %v; want the next free name", id, err)
	}
}

// A read-only container may have nowhere but /tmp to write.
func TestACopyIsTakenInTheFirstDirectoryThatTakesOne(t *testing.T) {
	file, usable := filepath.Join(t.TempDir(), "file"), t.TempDir()
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	stage, err := makeStage(filepath.Join(file, "not-a-directory"), usable)
	if err != nil || filepath.Dir(stage) != usable {
		t.Fatalf("makeStage = %q, %v; want one in %s", stage, err, usable)
	}
	if fi, err := os.Stat(stage); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("the directory is %v, %v; want one only its owner can enter", fi, err)
	}
	if _, err := makeStage(file); err == nil {
		t.Error("nowhere to take the copy was not reported")
	}
}

// Only what root alone can change may be written by name. Anybody who can
// change one directory on the way can put a link there.
func TestOnlyAPathThatIsRootsAllTheWayIsWrittenByName(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("only root's own directories pass, and only root can make one")
	}
	// The test's own temporary directory is under /tmp, which everybody can
	// write to, so the good case is one of the system's.
	if !rootsAlone("/etc/zoomies-that-is-not-there/deeper") {
		t.Error("a directory root would make in /etc was not taken as root's alone")
	}
	theirs := t.TempDir()
	ownedByAnother(t, theirs)
	inTheirs := filepath.Join(theirs, "roots")
	if err := os.Mkdir(inTheirs, 0o700); err != nil {
		t.Fatal(err)
	}
	for what, path := range map[string]string{
		"another account's":               theirs,
		"root's, in another account's":    inTheirs,
		"missing, in another account's":   filepath.Join(theirs, "missing", "deeper"),
		"root's, where anybody can write": t.TempDir(),
	} {
		if rootsAlone(path) {
			t.Errorf("a directory that is %s was taken as root's alone", what)
		}
	}
}

// The whole of it, through Take: what the upgrade and `sudo zoomies backup`
// both call.
func TestTakeAsRootLeavesNothingBehindThatTheServiceCannotOpen(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("only root can give a copy away")
	}
	cfg, st, _ := host(t)
	state := filepath.Dir(cfg.Database.Path)
	uid, gid := ownedByAnother(t, state)

	e := take(t, cfg, st, TakeOptions{IncludeKey: true, Source: SourceUpgrade})

	owned := func(path string) {
		t.Helper()
		fi, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if u, g, _ := fileOwner(fi); u != uid || g != gid {
			t.Errorf("%s belongs to %d:%d, want %d:%d", path, u, g, uid, gid)
		}
	}
	owned(Dir(cfg))
	owned(e.Dir)
	files, err := os.ReadDir(e.Dir)
	if err != nil || len(files) == 0 {
		t.Fatalf("the copy holds %d files, %v", len(files), err)
	}
	for _, f := range files {
		owned(filepath.Join(e.Dir, f.Name()))
	}
}

// The backup directory is the service account's, so that account can rename
// anything in it away while root is still taking the copy, and leave a link to
// /etc under the name. Following the name gave root's own files away, and wrote
// a manifest whose words that account chose into a directory of root's.
func TestACopyTakenAsRootReachesNothingThroughALinkPutInItsWay(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("only root can write where the link leads")
	}
	for _, tc := range []struct {
		name string
		// inTheWay are the names the service account swaps for the link.
		inTheWay func(root string) []string
	}{
		{"the copy's own directory", func(root string) []string {
			made, _ := filepath.Glob(filepath.Join(root, DirPrefix+"*"))
			return made
		}},
		{"the backup directory", func(root string) []string { return []string{root} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, st, key := host(t)
			state, root := filepath.Dir(cfg.Database.Path), Dir(cfg)
			if err := os.Mkdir(root, 0o700); err != nil {
				t.Fatal(err)
			}
			ownedByAnother(t, state)
			ownedByAnother(t, root)
			// Stands for /etc: a directory of root's.
			victim := t.TempDir()

			// Take reads the key once the database is copied and before the
			// manifest is written. A pipe in the key's place holds it there.
			keyFile := cfg.Security.EncryptionKeyFile
			if err := errors.Join(os.Remove(keyFile), syscall.Mkfifo(keyFile, 0o600)); err != nil {
				t.Fatal(err)
			}
			swapped := make(chan error, 1)
			go func() {
				pipe, err := os.OpenFile(keyFile, os.O_WRONLY, 0)
				if err != nil {
					swapped <- err
					return
				}
				defer pipe.Close()
				for _, name := range tc.inTheWay(root) {
					err = errors.Join(err, os.Rename(name, filepath.Join(state, "moved")), os.Symlink(victim, name))
				}
				_, werr := pipe.WriteString(key.Encode() + "\n")
				swapped <- errors.Join(err, werr)
			}()

			e, err := Take(context.Background(), st, TakeOptions{Config: cfg, Source: SourceUpgrade})
			select {
			case serr := <-swapped:
				if serr != nil {
					t.Fatalf("putting the link in the way: %v", serr)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("Take never read the key, so nothing was swapped: %v", err)
			}
			fi, serr := os.Stat(victim)
			if serr != nil {
				t.Fatal(serr)
			}
			if uid, _, _ := fileOwner(fi); uid != 0 {
				t.Errorf("a directory of root's was given to uid %d through the link", uid)
			}
			left, rerr := os.ReadDir(victim)
			if rerr != nil {
				t.Fatal(rerr)
			}
			for _, f := range left {
				t.Errorf("root wrote %s through the link, into a directory of its own", f.Name())
			}
			// A copy reported as taken is one that is where it says it is.
			if err == nil {
				if real, rerr := filepath.EvalSymlinks(e.Dir); rerr != nil || real != e.Dir {
					t.Errorf("the copy was reported in %s, which leads to %q, %v", e.Dir, real, rerr)
				}
			}
		})
	}
}
