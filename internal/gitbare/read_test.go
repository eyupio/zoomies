package gitbare

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What is read back is what a merge worker's answer is held to, so it has to be
// the commit exactly: every path, its mode, and an id its content hashes to.
func TestReadTreeGivesBackWhatWasWritten(t *testing.T) {
	files := []File{
		{Path: "README.md", Mode: "100644", Content: []byte("hello\n")},
		{Path: "bin/run", Mode: "100755", Content: []byte("#!/bin/sh\n")},
		{Path: "docs/deep/er/link", Mode: "120000", Content: []byte("../../README.md")},
		{Path: "docs/empty", Mode: "100644"},
	}
	dir := t.TempDir()
	ids, err := Write(dir, []Commit{{Files: files, Message: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadTree(dir, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Entry{}
	for _, f := range files {
		want[f.Path] = Entry{Mode: f.Mode, ID: BlobID(f.Content)}
	}
	if !maps.Equal(got, want) {
		t.Fatalf("read %+v, want %+v", got, want)
	}
	for _, f := range files {
		content, err := ReadBlob(dir, got[f.Path].ID, 64)
		if err != nil || string(content) != string(f.Content) {
			t.Errorf("%s reads %q, %v; want %q", f.Path, content, err, f.Content)
		}
	}
}

// Git names an object by its content; this is the id `git hash-object` prints.
func TestBlobIDIsTheNameGitGivesTheContent(t *testing.T) {
	if got := BlobID([]byte("hello\n")); got != "ce013625030ba8dba906f756967f9e9ca394464a" {
		t.Fatalf("BlobID = %s", got)
	}
}

func TestAnObjectThatCannotBeUsedIsRefused(t *testing.T) {
	dir := t.TempDir()
	ids, err := Write(dir, []Commit{{Files: []File{{Path: "a", Content: []byte("12345")}}, Message: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	blob := BlobID([]byte("12345"))
	if _, err := ReadBlob(dir, blob, 4); err == nil {
		t.Error("a blob over the limit was read")
	}
	if _, err := ReadBlob(dir, ids[0], 1024); err == nil {
		t.Error("a commit was read as a blob")
	}
	if _, err := ReadTree(dir, blob); err == nil {
		t.Error("a blob was read as a commit")
	}
	for _, id := range []string{"", "a", strings.Repeat("0", 40), "../../config"} {
		if _, err := ReadBlob(dir, id, 1024); err == nil {
			t.Errorf("%q was read", id)
		}
	}
	target := filepath.Join(dir, "objects", blob[:2], blob[2:])
	if err := os.Chmod(target, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("not zlib"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadBlob(dir, blob, 1024); err == nil {
		t.Error("a corrupt object was read")
	}
}
