package gitbare

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Entry is one file of a commit's tree: its mode and the id of its content. The
// zero Entry is a path the commit does not have.
type Entry struct{ Mode, ID string }

// maxTreeObject bounds one commit or directory listing. Write made them from an
// archive that was itself bounded, so nothing real comes near it.
const maxTreeObject = 64 << 20

var errMalformedTree = errors.New("gitbare: a tree object is malformed")

// ReadTree lists every file of a commit Write wrote, by path.
func ReadTree(dir, commit string) (map[string]Entry, error) {
	body, err := readObject(dir, "commit", commit, maxTreeObject)
	if err != nil {
		return nil, err
	}
	tree, _, _ := strings.Cut(strings.TrimPrefix(string(body), "tree "), "\n")
	entries := map[string]Entry{}
	return entries, readTree(dir, tree, "", entries)
}

func readTree(dir, id, prefix string, into map[string]Entry) error {
	body, err := readObject(dir, "tree", id, maxTreeObject)
	if err != nil {
		return err
	}
	const rawID = 20
	for len(body) > 0 {
		head, rest, ended := bytes.Cut(body, []byte{0})
		mode, name, named := strings.Cut(string(head), " ")
		if !ended || !named || len(rest) < rawID {
			return errMalformedTree
		}
		child := hex.EncodeToString(rest[:rawID])
		body = rest[rawID:]
		if mode != modeTree {
			into[prefix+name] = Entry{Mode: mode, ID: child}
		} else if err := readTree(dir, child, prefix+name+"/", into); err != nil {
			return err
		}
	}
	return nil
}

// ReadBlob reads one file's content, and refuses one longer than limit.
func ReadBlob(dir, id string, limit int) ([]byte, error) {
	return readObject(dir, "blob", id, limit)
}

// readObject reads one loose object of the kind asked for. The length is checked
// before the content is read, so an object over the limit costs its header.
func readObject(dir, kind, id string, limit int) ([]byte, error) {
	if raw, err := hex.DecodeString(id); err != nil || len(raw) < 2 {
		return nil, fmt.Errorf("gitbare: %q is not an object id", id)
	}
	f, err := os.Open(filepath.Join(dir, "objects", id[:2], id[2:]))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	reader, err := zlib.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("gitbare: reading object %s: %w", id, err)
	}
	defer reader.Close()
	content := bufio.NewReader(reader)
	header, err := content.ReadString(0)
	if err != nil {
		return nil, fmt.Errorf("gitbare: reading object %s: %w", id, err)
	}
	got, length, _ := strings.Cut(strings.TrimSuffix(header, "\x00"), " ")
	size, err := strconv.Atoi(length)
	if err != nil || size < 0 || got != kind {
		return nil, fmt.Errorf("gitbare: object %s is not a %s", id, kind)
	}
	if size > limit {
		return nil, fmt.Errorf("gitbare: object %s is %d bytes, over the limit of %d", id, size, limit)
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(content, body); err != nil {
		return nil, fmt.Errorf("gitbare: reading object %s: %w", id, err)
	}
	return body, nil
}
