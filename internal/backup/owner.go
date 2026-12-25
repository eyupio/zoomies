package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/eyupio/zoomies/internal/store"
)

// takeForOwner takes a copy as root into a directory another account can
// change, and gives it to whoever owns that directory.
//
// A copy taken by `sudo zoomies upgrade` or `sudo zoomies backup` is root's
// unless somebody hands it on, and the service that lists, prunes and ships the
// backups runs as an unprivileged account. One copy it cannot open is invisible
// to the Backups page and to retention, so the backup directory itself is the
// record of which account that is. It needs no lookup by name, which a
// container's volume would not have a host account for.
//
// That account can also put a link anywhere in its own directory, at any
// moment. SQLite writes by name, so a copy written straight there is root
// writing wherever the link leads. It is taken where only root can write
// instead, and then put in place through handles, which no link redirects.
//
// shortcut: the database is on the disk twice until it is delivered; stream it
// into place when a database too big for that turns up.
func takeForOwner(ctx context.Context, st *store.Store, opts TakeOptions, root string) (*Entry, error) {
	to, err := findPlace(root)
	if err != nil {
		return nil, fmt.Errorf("backup: opening %s: %w", root, err)
	}
	defer to.at.Close()

	// Never TMPDIR, which can name a directory that is not root's alone.
	stage, err := makeStage("/var/tmp", "/tmp")
	if err != nil {
		return nil, fmt.Errorf("backup: making a directory only root can write to: %w", err)
	}
	defer os.RemoveAll(stage)
	staged, err := takeIn(ctx, st, opts, stage)
	if err != nil {
		return nil, err
	}

	id, notGiven, err := to.deliver(staged.Dir, (*os.File).Chown)
	if err != nil {
		return nil, err
	}
	// The copy is sound whoever owns it, so a failure here is a warning and not
	// a reason to throw away the one thing an upgrade is waiting on.
	if notGiven != nil && opts.Warn != nil {
		dest := filepath.Join(root, id)
		opts.Warn("could not give the backup in %s to uid %d, the owner of %s, so the service may not be able to read it: %v; fix it with: sudo chown -R %d:%d %s",
			dest, to.uid, root, notGiven, to.uid, to.gid, dest)
	}
	return Get(root, id)
}

// makeStage makes a directory only this account can enter in the first of dirs
// that takes one. A container with a read-only filesystem often has /tmp alone.
func makeStage(dirs ...string) (string, error) {
	var errs []error
	for _, dir := range dirs {
		stage, err := os.MkdirTemp(dir, "zoomies-backup-")
		if err == nil {
			return stage, nil
		}
		errs = append(errs, err)
	}
	return "", errors.Join(errs...)
}

// rootsAlone reports whether only root can change what path leads to: every
// directory on the way is root's, is no link, and is writable by nobody else.
// One that is missing is root's to make.
func rootsAlone(path string) bool {
	for {
		fi, err := os.Lstat(path)
		if err == nil {
			uid, _, ok := fileOwner(fi)
			if !ok || uid != 0 || !fi.IsDir() || fi.Mode().Perm()&0o022 != 0 {
				return false
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return false
		}
		up := filepath.Dir(path)
		if up == path {
			return true
		}
		path = up
	}
}

// place is where a copy taken as root goes.
type place struct {
	root string
	// at is the nearest directory to root that exists, held open so that what
	// its name comes to mean later changes nothing.
	at *os.Root
	// missing are the directories between at and root, outermost first.
	missing []string
	// uid and gid own at, and get everything made in it.
	uid, gid int
}

func findPlace(root string) (*place, error) {
	p := &place{root: root}
	for base := root; ; base = filepath.Dir(base) {
		at, err := os.OpenRoot(base)
		if errors.Is(err, os.ErrNotExist) && base != filepath.Dir(base) {
			p.missing = append(p.missing, filepath.Base(base))
			continue
		}
		if err != nil {
			return nil, err
		}
		slices.Reverse(p.missing)
		fi, err := at.Stat(".")
		if err != nil {
			at.Close()
			return nil, err
		}
		p.at = at
		p.uid, p.gid, _ = fileOwner(fi)
		return p, nil
	}
}

// deliver copies the backup in from to its place, gives it to the place's
// owner, and returns the name it has there. Not being able to give it away is
// reported apart, because a share that cannot change ownership fails every
// file alike and the copy is sound either way.
//
// The owner can swap a directory made here before it is opened, but only for
// another in the same directory, which was already theirs to change.
func (p *place) deliver(from string, chown func(f *os.File, uid, gid int) error) (id string, notGiven, err error) {
	var ungiven []error
	give := func(f *os.File) {
		if fi, err := f.Stat(); err == nil {
			// Root's directory keeps a copy that is root's, and a share that
			// sets the owner of everything on it has done this already.
			if uid, gid, ok := fileOwner(fi); p.uid == 0 || (ok && uid == p.uid && gid == p.gid) {
				return
			}
		}
		if err := chown(f, p.uid, p.gid); err != nil {
			ungiven = append(ungiven, err)
		}
	}
	giveDir := func(d *os.Root) error {
		f, err := d.Open(".")
		if err != nil {
			return err
		}
		defer f.Close()
		give(f)
		return nil
	}

	in := p.at
	for _, name := range p.missing {
		merr := in.Mkdir(name, 0o700)
		if merr != nil && !errors.Is(merr, os.ErrExist) {
			return "", nil, fmt.Errorf("backup: creating %s: %w", p.root, merr)
		}
		next, err := in.OpenRoot(name)
		if err != nil {
			return "", nil, fmt.Errorf("backup: opening %s: %w", p.root, err)
		}
		defer next.Close()
		if merr == nil {
			if err := giveDir(next); err != nil {
				return "", nil, fmt.Errorf("backup: opening %s: %w", p.root, err)
			}
		}
		in = next
	}

	id, err = firstFree(filepath.Base(from), func(name string) error { return in.Mkdir(name, 0o700) })
	if err != nil {
		return "", nil, fmt.Errorf("backup: creating a backup in %s: %w", p.root, err)
	}
	dest := filepath.Join(p.root, id)
	defer func() {
		if err != nil {
			_ = in.RemoveAll(id)
		}
	}()
	made, err := in.OpenRoot(id)
	if err != nil {
		return "", nil, fmt.Errorf("backup: opening %s: %w", dest, err)
	}
	defer made.Close()
	files, err := os.ReadDir(from)
	if err != nil {
		return "", nil, err
	}
	for _, f := range files {
		if err := copyInto(made, filepath.Join(from, f.Name()), give); err != nil {
			return "", nil, fmt.Errorf("backup: copying %s into %s: %w", f.Name(), dest, err)
		}
	}
	// Last, so that nobody else is in the directory while it is being filled.
	if err := giveDir(made); err != nil {
		return "", nil, fmt.Errorf("backup: opening %s: %w", dest, err)
	}
	if !isMade(dest, made) {
		return "", nil, fmt.Errorf("backup: %s was replaced while the copy was being taken, so the copy is not where it should be and was not kept; find out what else writes to %s, then take the backup again", dest, p.root)
	}
	return id, errors.Join(ungiven...), nil
}

// copyInto copies one file into a directory under the same name, which must
// not be there yet: a link left in its place is refused and not written through.
func copyInto(made *os.Root, from string, give func(*os.File)) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := made.OpenFile(filepath.Base(from), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err = io.Copy(dst, src); err == nil {
		err = dst.Sync()
	}
	give(dst)
	return errors.Join(err, dst.Close())
}

// isMade reports whether dest still names the directory made is a handle on,
// and not a link or another directory put in its place.
func isMade(dest string, made *os.Root) bool {
	named, err := os.Lstat(dest)
	if err != nil {
		return false
	}
	opened, err := made.Stat(".")
	return err == nil && os.SameFile(named, opened)
}
