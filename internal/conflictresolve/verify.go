package conflictresolve

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/eyupio/zoomies/internal/gitbare"
	"github.com/eyupio/zoomies/internal/gitfetch"
	"github.com/eyupio/zoomies/internal/gitmerge"
)

// ErrUnverified says a merge worker's answer holds something the three pinned
// commits do not account for, or that the controller cannot check.
var ErrUnverified = errors.New("conflictresolve: the merge does not match the pinned commits")

const (
	// maxMergeBytes is the longest file the controller merges for itself. It is
	// twice what a model may be given, so past it a file is a person's either way.
	maxMergeBytes = 1 << 20
	// maxRenameTries bounds the pairs of old and new names tried. A pull request's
	// author chooses how many there are, and each one is a merge.
	maxRenameTries = 500
)

// Verify holds a merge worker's answer to the three commits it was asked to
// merge, and returns the changes that may be published and the conflicts a model
// may be given.
//
// The worker runs on an agent's host, where jobs run too, and its answer becomes a
// commit on a contributor's branch. So nothing in it is taken on trust: a file
// only the target changed must be the target's, byte for byte, and must be there;
// a file nobody but the pull request changed must be left alone; and a file both
// changed counts as clean only where the controller's own merge reaches the same
// text. Any other file both changed goes to the model, from the controller's copy
// of the two sides, which is also where every conflict's text comes from.
//
// repo is the controller's own repository, which no host has ever been able to
// write to.
func Verify(ctx context.Context, repo gitfetch.Repository, answer gitmerge.Result) ([]gitmerge.Change, []gitmerge.Conflict, error) {
	var trees [3]map[string]gitbare.Entry
	for i, commit := range []string{repo.Ancestor, repo.Base, repo.Head} {
		tree, err := gitbare.ReadTree(repo.Dir, commit)
		if err != nil {
			return nil, nil, err
		}
		trees[i] = tree
	}
	ancestor, base, head := trees[0], trees[1], trees[2]

	// all is every path anybody names, so a path only the worker names is looked
	// at like the rest and found to be in none of the commits.
	all, claimed, conflicted := map[string]bool{}, map[string]gitmerge.Change{}, map[string]bool{}
	for _, tree := range trees {
		for path := range tree {
			all[path] = true
		}
	}
	for _, change := range answer.Changes {
		if _, twice := claimed[change.Path]; twice {
			return nil, nil, unverified(change.Path, "is changed twice")
		}
		all[change.Path], claimed[change.Path] = true, change
	}
	for _, conflict := range answer.Conflicts {
		all[conflict.Path], conflicted[conflict.Path] = true, true
	}
	paths := slices.Sorted(maps.Keys(all))

	// merged is a path as the worker says the merge leaves it: the change it
	// reported, or else the pull request's own file.
	merged := func(path string) gitbare.Entry {
		change, changed := claimed[path]
		switch {
		case !changed:
			return head[path]
		case change.Deleted:
			return gitbare.Entry{}
		}
		return gitbare.Entry{Mode: change.Mode, ID: gitbare.BlobID(change.Content)}
	}
	renamed, err := renames(ctx, repo.Dir, ancestor, base, head, paths, claimed, merged)
	if err != nil {
		return nil, nil, err
	}

	var changes []gitmerge.Change
	var conflicts []gitmerge.Conflict
	for _, path := range paths {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		a, b, h := ancestor[path], base[path], head[path]
		want, known := renamed[path]
		switch {
		case known:
		case a == b || b == h:
			want = h
		case a == h:
			want = b
		default:
			sides, err := readSides(repo.Dir, path, a, b, h)
			if err != nil {
				return nil, nil, err
			}
			text, clean := merge(sides)
			want = gitbare.Entry{Mode: sides.Mode, ID: gitbare.BlobID([]byte(text))}
			if clean && !conflicted[path] && merged(path) == want {
				break
			}
			for _, side := range []string{sides.Ancestor, sides.Base, sides.Head} {
				if !utf8.ValidString(side) || strings.ContainsRune(side, 0) {
					return nil, nil, unverified(path, "is not text a model can be given")
				}
			}
			conflicts = append(conflicts, sides)
			changes = append(changes, gitmerge.Change{Path: path, Mode: sides.Mode})
			continue
		}
		if conflicted[path] || merged(path) != want {
			return nil, nil, unverified(path, "is not what the two branches make of it")
		}
		if want != h {
			changes = append(changes, claimed[path])
		}
	}
	return changes, conflicts, nil
}

func unverified(path, why string) error { return fmt.Errorf("%w: %s %s", ErrUnverified, path, why) }

// renames finds the files one side renamed and the other edited, which Git merges
// under the new name. It returns what both names must hold afterwards.
//
// Git pairs the names by likeness. Here a pair is an old name one side dropped and
// a new one only that side has, for which the worker gave exactly the text the
// three versions merge to, so a wrong guess is a merge of the wrong files and
// matches nothing.
func renames(ctx context.Context, dir string, ancestor, base, head map[string]gitbare.Entry, paths []string, claimed map[string]gitmerge.Change, merged func(string) gitbare.Entry) (map[string]gitbare.Entry, error) {
	var none gitbare.Entry
	var added []string
	for _, path := range paths {
		if _, changed := claimed[path]; changed && ancestor[path] == none && (base[path] == none) != (head[path] == none) {
			added = append(added, path)
		}
	}
	found, tries := map[string]gitbare.Entry{}, 0
	for _, from := range paths {
		a, b, h := ancestor[from], base[from], head[from]
		if a == none || a == b || a == h || (b == none) == (h == none) || merged(from) != none {
			continue
		}
		for _, to := range added {
			// The new name has to be on the side that dropped the old one.
			if _, taken := found[to]; taken || (base[to] == none) != (h == none) {
				continue
			}
			if tries++; tries > maxRenameTries || ctx.Err() != nil {
				return nil, unverified(from, "was renamed among too many files to follow")
			}
			ours, theirs := b, h
			if b == none {
				ours = base[to]
			} else {
				theirs = head[to]
			}
			sides, err := readSides(dir, to, a, ours, theirs)
			if err != nil {
				continue
			}
			text, clean := merge(sides)
			if want := (gitbare.Entry{Mode: sides.Mode, ID: gitbare.BlobID([]byte(text))}); clean && merged(to) == want {
				found[from], found[to] = none, want
				break
			}
		}
	}
	return found, nil
}

// readSides reads one file as the three commits have it. It refuses what has no
// text to merge: a file one side does not have, a symbolic link, a mode the two
// sides set differently.
func readSides(dir, path string, a, b, h gitbare.Entry) (gitmerge.Conflict, error) {
	sides := gitmerge.Conflict{Path: path}
	switch {
	case a.Mode == b.Mode || b.Mode == h.Mode:
		sides.Mode = h.Mode
	case a.Mode == h.Mode:
		sides.Mode = b.Mode
	}
	if b.ID == "" || h.ID == "" || (sides.Mode != "100644" && sides.Mode != "100755") {
		return sides, unverified(path, "was changed on both sides and is not a file both still have")
	}
	for _, side := range []struct {
		id   string
		into *string
	}{{a.ID, &sides.Ancestor}, {b.ID, &sides.Base}, {h.ID, &sides.Head}} {
		if side.id == "" {
			continue
		}
		content, err := gitbare.ReadBlob(dir, side.id, maxMergeBytes)
		if err != nil {
			return sides, unverified(path, "cannot be read: "+err.Error())
		}
		*side.into = string(content)
	}
	return sides, nil
}
