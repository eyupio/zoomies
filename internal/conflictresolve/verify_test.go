package conflictresolve

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/eyupio/zoomies/internal/gitbare"
	"github.com/eyupio/zoomies/internal/gitfetch"
	"github.com/eyupio/zoomies/internal/gitmerge"
)

// tree is one commit's files. A path ending in "*" is executable.
type tree map[string]string

func (tr tree) files() []gitbare.File {
	var out []gitbare.File
	for name, content := range tr {
		mode := "100644"
		if path, executable := strings.CutSuffix(name, "*"); executable {
			name, mode = path, "100755"
		}
		out = append(out, gitbare.File{Path: name, Mode: mode, Content: []byte(content)})
	}
	return out
}

// repository writes the three commits as the controller does, and returns what an
// honest worker answers for them, which is what Git itself merges them to.
func repository(t *testing.T, ancestor, base, head tree) (gitfetch.Repository, gitmerge.Result) {
	t.Helper()
	dir := t.TempDir()
	write := func(files tree, parents ...string) string {
		ids, err := gitbare.Write(dir, []gitbare.Commit{{Files: files.files(), Parents: parents, Message: "a commit"}})
		if err != nil {
			t.Fatal(err)
		}
		return ids[0]
	}
	repo := gitfetch.Repository{Dir: dir, Ancestor: write(ancestor)}
	repo.Base, repo.Head = write(base, repo.Ancestor), write(head, repo.Ancestor)
	result, err := gitmerge.Merge(context.Background(), gitmerge.Request{Dir: dir, Ancestor: repo.Ancestor, Base: repo.Base, Head: repo.Head})
	if err != nil {
		t.Fatalf("merging the fixture: %v", err)
	}
	return repo, result
}

// lines is a file of n numbered lines with some of them replaced.
func lines(n int, edits map[int]string) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		if edit, ok := edits[i]; ok {
			b.WriteString(edit)
			continue
		}
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

var (
	verifyAncestor = tree{
		"both.txt": lines(20, nil), "clash.txt": "a\nb\nc\n", "base.txt": "old\n", "head.txt": "old\n",
		"gone.txt": "old\n", "tool": "#!/bin/sh\n", "quiet.txt": "never touched\n",
		"was/moved.txt": lines(20, nil), "will/move.txt": lines(20, nil),
		"was/also.txt": strings.Repeat("another file\n", 9) + lines(9, nil),
	}
	verifyBase = tree{
		"both.txt": lines(20, map[int]string{2: "two, from base\n"}), "clash.txt": "a\nbase\nc\n", "base.txt": "new\n",
		"head.txt": "old\n", "tool*": "#!/bin/sh\n", "quiet.txt": "never touched\n", "added.txt": "from base\n",
		"was/moved.txt": lines(20, map[int]string{3: "three, from base\n"}), "now/here.txt": lines(20, nil),
		"was/also.txt": strings.Repeat("another file\n", 9) + lines(9, map[int]string{8: "eight, from base\n"}),
	}
	verifyHead = tree{
		"both.txt": lines(20, map[int]string{18: "eighteen, from head\n"}), "clash.txt": "a\nhead\nc\n", "base.txt": "old\n",
		"head.txt": "new\n", "gone.txt": "old\n", "tool": "#!/bin/sh\n", "quiet.txt": "never touched\n",
		"now/moved.txt": lines(20, nil), "will/move.txt": lines(20, map[int]string{4: "four, from head\n"}),
		"now/also.txt": strings.Repeat("another file\n", 9) + lines(9, nil),
	}
)

// Everything a merge ordinarily does at once: a clean file from each side, a file
// both changed in different places, a deletion, a mode change, renames on both
// sides of files the other edited, and one real conflict. All of it is Git's own
// answer, and none of it may cost a contributor their repair.
func TestAnHonestMergeIsPublishedAsGitMadeIt(t *testing.T) {
	repo, answer := repository(t, verifyAncestor, verifyBase, verifyHead)
	changes, conflicts, err := Verify(context.Background(), repo, answer)
	if err != nil {
		t.Fatalf("an honest answer was refused: %v", err)
	}
	if len(conflicts) != 1 || conflicts[0] != answer.Conflicts[0] {
		t.Fatalf("conflicts = %+v, want %+v", conflicts, answer.Conflicts)
	}
	got, want := byPath(t, changes), byPath(t, answer.Changes)
	delete(want, "clash.txt")
	if len(got) != len(want)+1 {
		t.Fatalf("%d changes, want %d", len(got), len(want)+1)
	}
	for path, change := range want {
		if g := got[path]; string(g.Content) != string(change.Content) || g.Mode != change.Mode || g.Deleted != change.Deleted {
			t.Errorf("%s = %+v, want %+v", path, g, change)
		}
	}
	// The fixture is only worth its name while it holds each of those shapes.
	for _, path := range []string{"added.txt", "base.txt", "both.txt", "gone.txt", "now/also.txt", "now/here.txt", "now/moved.txt", "tool", "will/move.txt"} {
		if _, ok := want[path]; !ok {
			t.Errorf("the merge does not change %s, so this test does not cover it", path)
		}
	}
	if _, err := ApplyChanges(changes, []Resolution{{Path: "clash.txt", Content: "a\nboth\nc\n"}}); err != nil {
		t.Errorf("the conflict's resolution has nowhere to go: %v", err)
	}
}

func byPath(t *testing.T, changes []gitmerge.Change) map[string]gitmerge.Change {
	t.Helper()
	out := map[string]gitmerge.Change{}
	for _, change := range changes {
		if _, twice := out[change.Path]; twice {
			t.Fatalf("%s is changed twice", change.Path)
		}
		out[change.Path] = change
	}
	return out
}

// Each of these is a commit a contributor's branch would have carried on the word
// of whoever holds one host's token. Leaving a change out is as bad as adding one:
// the commit still names the target as its parent, so merging the pull request
// would quietly take the target's own work back out.
func TestAnAnswerTheThreeCommitsDoNotAccountForIsRefused(t *testing.T) {
	edit := func(r *gitmerge.Result, path string, change func(*gitmerge.Change)) {
		i := slices.IndexFunc(r.Changes, func(c gitmerge.Change) bool { return c.Path == path })
		if i < 0 {
			panic("the honest merge does not change " + path)
		}
		change(&r.Changes[i])
	}
	drop := func(r *gitmerge.Result, path string) {
		r.Changes = slices.DeleteFunc(r.Changes, func(c gitmerge.Change) bool { return c.Path == path })
	}
	for name, tamper := range map[string]func(*gitmerge.Result){
		"a file nobody has": func(r *gitmerge.Result) {
			r.Changes = append(r.Changes, gitmerge.Change{Path: ".github/workflows/pwn.yml", Mode: "100644", Content: []byte("on: push\n")})
		},
		"a file neither side touched": func(r *gitmerge.Result) {
			r.Changes = append(r.Changes, gitmerge.Change{Path: "quiet.txt", Mode: "100644", Content: []byte("touched\n")})
		},
		"a deletion nobody made": func(r *gitmerge.Result) {
			r.Changes = append(r.Changes, gitmerge.Change{Path: "quiet.txt", Deleted: true})
		},
		"the pull request's own file": func(r *gitmerge.Result) {
			r.Changes = append(r.Changes, gitmerge.Change{Path: "head.txt", Mode: "100644", Content: []byte("old\n")})
		},
		"the target's file with other content": func(r *gitmerge.Result) {
			edit(r, "base.txt", func(c *gitmerge.Change) { c.Content = []byte("new\nand more\n") })
		},
		"the target's file with another mode": func(r *gitmerge.Result) {
			edit(r, "base.txt", func(c *gitmerge.Change) { c.Mode = "120000" })
		},
		"the target's file turned into a submodule": func(r *gitmerge.Result) {
			edit(r, "base.txt", func(c *gitmerge.Change) { c.Mode, c.SHA = "160000", strings.Repeat("a", 40) })
		},
		"the target's file deleted": func(r *gitmerge.Result) {
			edit(r, "base.txt", func(c *gitmerge.Change) { *c = gitmerge.Change{Path: "base.txt", Deleted: true} })
		},
		"the target's file left out":     func(r *gitmerge.Result) { drop(r, "base.txt") },
		"the target's new file left out": func(r *gitmerge.Result) { drop(r, "added.txt") },
		"the target's deletion left out": func(r *gitmerge.Result) { drop(r, "gone.txt") },
		"one file twice": func(r *gitmerge.Result) {
			r.Changes = append(r.Changes, gitmerge.Change{Path: "base.txt", Mode: "100644", Content: []byte("new\n")})
		},
		"a renamed file with other content": func(r *gitmerge.Result) {
			edit(r, "now/moved.txt", func(c *gitmerge.Change) { c.Content = append(c.Content, "and more\n"...) })
		},
		"a renamed file whose old name stays": func(r *gitmerge.Result) { drop(r, "will/move.txt") },
		"a conflict in a file only the target changed": func(r *gitmerge.Result) {
			r.Conflicts = append(r.Conflicts, gitmerge.Conflict{Path: "base.txt", Mode: "100644", Base: "new\n", Head: "old\n"})
		},
		"a conflict in a file nobody has": func(r *gitmerge.Result) {
			r.Conflicts = append(r.Conflicts, gitmerge.Conflict{Path: "Makefile", Mode: "100644", Base: "a\n", Head: "b\n"})
		},
		"nothing at all": func(r *gitmerge.Result) { *r = gitmerge.Result{} },
	} {
		t.Run(name, func(t *testing.T) {
			repo, answer := repository(t, verifyAncestor, verifyBase, verifyHead)
			tamper(&answer)
			if changes, conflicts, err := Verify(context.Background(), repo, answer); !errors.Is(err, ErrUnverified) {
				t.Fatalf("answered %d changes, %d conflicts and %v", len(changes), len(conflicts), err)
			}
		})
	}
}

// A file both sides changed is the one place a host's word could stand in for a
// merge. Where the controller does not reach the same text, the model is given the
// two branches' own files, and what the host sent goes nowhere.
func TestAMergedFileTheControllerCannotReproduceGoesToTheModel(t *testing.T) {
	for name, tamper := range map[string]func(*gitmerge.Result){
		"other content": func(r *gitmerge.Result) {
			i := slices.IndexFunc(r.Changes, func(c gitmerge.Change) bool { return c.Path == "both.txt" })
			r.Changes[i].Content = append(r.Changes[i].Content, "planted\n"...)
		},
		"left as the pull request has it": func(r *gitmerge.Result) {
			r.Changes = slices.DeleteFunc(r.Changes, func(c gitmerge.Change) bool { return c.Path == "both.txt" })
		},
		"a real conflict called clean": func(r *gitmerge.Result) {
			r.Conflicts = nil
			i := slices.IndexFunc(r.Changes, func(c gitmerge.Change) bool { return c.Path == "clash.txt" })
			r.Changes[i].Content = []byte("planted\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			repo, answer := repository(t, verifyAncestor, verifyBase, verifyHead)
			tamper(&answer)
			changes, conflicts, err := Verify(context.Background(), repo, answer)
			if err != nil {
				t.Fatal(err)
			}
			if len(conflicts) == 0 {
				t.Fatal("nothing was left for the model")
			}
			for _, c := range conflicts {
				if c.Ancestor != verifyAncestor[c.Path] || c.Base != verifyBase[c.Path] || c.Head != verifyHead[c.Path] {
					t.Errorf("the model is given %+v, which is not what the branches say", c)
				}
			}
			for _, c := range changes {
				if strings.Contains(string(c.Content), "planted") {
					t.Errorf("%s still carries what the host wrote", c.Path)
				}
			}
		})
	}
}

// A merge this package cannot follow is a person's, and says which file it was.
func TestAMergeThatIsNotTextIsLeftForAPerson(t *testing.T) {
	for name, sides := range map[string][3]string{
		"binary":    {"\x00a\nb\nc\n", "\x00A\nb\nc\n", "\x00a\nb\nC\n"},
		"not UTF-8": {"\xffa\nb\nc\n", "\xffA\nb\nc\n", "\xffa\nb\nC\n"},
	} {
		t.Run(name, func(t *testing.T) {
			repo, answer := repository(t, tree{"f": sides[0]}, tree{"f": sides[1]}, tree{"f": sides[2]})
			answer.Unsupported, answer.Changes = nil, []gitmerge.Change{{Path: "f", Mode: "100644", Content: []byte("planted\n")}}
			if _, _, err := Verify(context.Background(), repo, answer); !errors.Is(err, ErrUnverified) || !strings.Contains(err.Error(), "f ") {
				t.Fatalf("answered %v, want a refusal that names the file", err)
			}
		})
	}
}

// The controller's own three-way merge exists to agree with Git's or to say it
// cannot, so it is held to Git over many small random histories: whatever Git
// merges cleanly is either published byte for byte as Git has it, or handed to the
// model. A merge it got wrong would be neither.
func TestVerifyAgreesWithGitOverRandomHistories(t *testing.T) {
	var clean, handed int
	for seed := range uint64(60) {
		rng := rand.New(rand.NewPCG(seed, 1))
		ancestor, base, head := tree{}, tree{}, tree{}
		for i := range 6 {
			name := fmt.Sprintf("dir%d/file%d", i%2, i)
			text := randomText(rng, 12+rng.IntN(30))
			ancestor[name] = strings.Join(text, "")
			base[name] = strings.Join(mutate(rng, text), "")
			head[name] = strings.Join(mutate(rng, text), "")
		}
		repo, answer := repository(t, ancestor, base, head)
		if len(answer.Unsupported) > 0 {
			t.Fatalf("seed %d: %+v", seed, answer.Unsupported)
		}
		changes, conflicts, err := Verify(context.Background(), repo, answer)
		if err != nil {
			t.Fatalf("seed %d: Git's own merge was refused: %v", seed, err)
		}
		mine, git := byPath(t, changes), byPath(t, answer.Changes)
		forModel := map[string]bool{}
		for _, c := range conflicts {
			forModel[c.Path] = true
		}
		for _, c := range answer.Conflicts {
			if !forModel[c.Path] {
				t.Fatalf("seed %d: Git calls %s a conflict and the model is not asked about it", seed, c.Path)
			}
		}
		for path := range git {
			clean++
			if forModel[path] {
				handed++
			} else if string(mine[path].Content) != string(git[path].Content) {
				t.Fatalf("seed %d: %s is published as\n%s\nand Git merges it to\n%s", seed, path, mine[path].Content, git[path].Content)
			}
		}
		handed -= len(answer.Conflicts)
		clean -= len(answer.Conflicts)
	}
	// Handing a clean file to the model is safe and costs money, so it must be rare.
	if clean == 0 || handed*20 > clean {
		t.Fatalf("%d of %d files Git merged cleanly were handed to the model", handed, clean)
	}
	t.Logf("%d of %d files Git merged cleanly were handed to the model", handed, clean)
}

// randomText is code-like: most lines are ordinary and some repeat, because blank
// lines and closing braces are where two diffs of the same edit disagree.
func randomText(rng *rand.Rand, n int) []string {
	out := make([]string, n)
	for i := range out {
		switch rng.IntN(5) {
		case 0:
			out[i] = "\n"
		case 1:
			out[i] = "}\n"
		default:
			out[i] = fmt.Sprintf("statement %d\n", rng.IntN(40))
		}
	}
	return out
}

func mutate(rng *rand.Rand, text []string) []string {
	out := slices.Clone(text)
	for range rng.IntN(3) {
		at := rng.IntN(len(out))
		switch rng.IntN(3) {
		case 0:
			out[at] = fmt.Sprintf("edited %d\n", rng.IntN(1000))
		case 1:
			out = slices.Insert(out, at, fmt.Sprintf("inserted %d\n", rng.IntN(1000)), "\n")
		default:
			out = slices.Delete(out, at, min(at+2, len(out)))
		}
		if len(out) == 0 {
			return []string{"empty\n"}
		}
	}
	return out
}
