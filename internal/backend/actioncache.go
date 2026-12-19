package backend

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A runner downloads the archive of every action a job uses at the start of
// that job, and deletes them all at the start of the next one, so a reusable
// runner downloads them again as an ephemeral one does. actions/runner reads an
// archive from a folder instead when ACTIONS_RUNNER_ACTION_ARCHIVE_CACHE names
// one that holds it, as <owner>_<name>/<sha>.tar.gz, and never writes to that
// folder itself.
//
// The folder here is one per host, under the host's shared folder, and every
// runner of a pool that asks for it is given it read-only. It is filled by the
// agent, from GitHub, with the actions the workflow scan found pinned to a
// commit: nothing a job does can change an archive another job is handed,
// which is what lets one folder serve every pool, and a commit never changes,
// which is what lets an archive be kept without ever being checked again.
//
// The agent has no GitHub credentials, so only the archives anyone can
// download are kept. An action in a private repository is reported as failed
// and its jobs download it as before.

// RunnerActionCacheMount is where the host's action archive cache is mounted,
// read-only, in a runner whose pool asks for it.
const RunnerActionCacheMount = "/opt/zoomies-actions"

// EnvActionArchiveCache is the variable actions/runner reads the folder from.
const EnvActionArchiveCache = "ACTIONS_RUNNER_ACTION_ARCHIVE_CACHE"

// defaultActionArchiveBase serves a repository's archive at a commit without
// credentials: <base>/<owner>/<name>/legacy.tar.gz/<sha>, the same archive the
// runner is sent to by the API.
const defaultActionArchiveBase = "https://codeload.github.com"

const (
	// maxActionArchiveBytes bounds one archive. The largest actions in common
	// use are a few megabytes; something dozens of times that is not an action
	// worth a host's disk.
	maxActionArchiveBytes = 128 << 20
	// maxActionFolderBytes bounds the whole folder. Anyone who can merge a
	// workflow chooses what a fill asks for, and the folder shares a disk with
	// every runner on the host, so without a total a few hundred large pins
	// would fill it and fail every job there.
	maxActionFolderBytes = 2 << 30
	// actionArchiveKeep is how long an archive no fill has asked for is kept.
	// A fill asks for everything the workflows name today, so an archive this
	// old is one every workflow has moved on from.
	actionArchiveKeep  = 14 * 24 * time.Hour
	actionFetchTimeout = 2 * time.Minute
)

// ActionRequest is one action archive to keep: a repository at a commit.
type ActionRequest struct {
	Repository string `json:"repository"`
	SHA        string `json:"sha"`
}

// ActionFill is what became of one ActionRequest.
type ActionFill struct {
	Repository string `json:"repository"`
	SHA        string `json:"sha"`
	// Outcome is fetched, present (it was already there) or failed.
	Outcome string `json:"outcome"`
	// Bytes is the archive's size, for fetched and present; Reason says why
	// for failed.
	Bytes  int64  `json:"bytes,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// The outcomes an action archive fill reports.
const (
	ActionFetched = "fetched"
	ActionPresent = "present"
	ActionFailed  = "failed"
)

// ActionCacheFiller is implemented by a backend that keeps the host's action
// archive cache.
type ActionCacheFiller interface {
	FillActionCache(ctx context.Context, actions []ActionRequest) ([]ActionFill, error)
}

// actionCacheDir is the host folder the action archives are kept in: "" when
// the host has no shared folder to keep them in.
func actionCacheDir(sharedDir string) string {
	if sharedDir == "" {
		return ""
	}
	return filepath.Join(sharedDir, "cache", "actions")
}

// poolCacheInActionArchives refuses a pool whose own cache would be, hold or
// sit inside the folder the action archives are read from. One copy of the
// archives serves every pool only because no job can write there: a pool cache
// is mounted writable, so one that reaches the folder, as written or through a
// link, would let that pool's jobs put an archive where every other pool's
// runner trusts it. The pool is refused whether or not it reads the archives
// itself, because the folder is the host's and not the pool's.
func poolCacheInActionArchives(spec Spec, sharedDir string) error {
	archives := actionCacheDir(sharedDir)
	dir, ok := cacheDirectory(spec)
	if archives == "" || !ok || !cachePathsOverlap(dir, archives) {
		return nil
	}
	return fmt.Errorf("backend: pool %q keeps its cache in %s, which reaches the host's action archives in %s; jobs must not be able to write there, so set the pool's cache source to a folder outside it", spec.PoolName, dir, archives)
}

// actionArchivePath is where the runner looks for an action's archive inside
// the cache: the repository with its slash replaced, then the commit.
func actionArchivePath(dir string, a ActionRequest) string {
	return filepath.Join(dir, strings.ReplaceAll(a.Repository, "/", "_"), a.SHA+".tar.gz")
}

// validActionRequest refuses anything that is not a repository and a commit,
// so that a request can only ever name one file below the cache folder.
func validActionRequest(a ActionRequest) error {
	owner, name, ok := strings.Cut(a.Repository, "/")
	if !ok || !actionNamePart(owner) || !actionNamePart(name) {
		return fmt.Errorf("%q is not a repository as owner/name", a.Repository)
	}
	if len(a.SHA) != 40 || strings.Trim(a.SHA, "0123456789abcdef") != "" {
		return fmt.Errorf("%q is not a commit", a.SHA)
	}
	return nil
}

func actionNamePart(s string) bool {
	if s == "" || s == "." || s == ".." {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

// ensureActionCacheDir makes the folder a runner is given read-only. It is the
// agent's, readable by everyone: the runner is another account and only reads.
func ensureActionCacheDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.Chmod(dir, 0o755)
}

// FillActionCache downloads the archives this host does not hold yet, and
// drops the ones no fill has asked for in a long time.
//
// One archive failing is that archive's outcome, not the fill's: the others are
// still worth having. The fill itself fails only when the host has nowhere to
// keep them.
func (b *DockerBackend) FillActionCache(ctx context.Context, actions []ActionRequest) ([]ActionFill, error) {
	dir := actionCacheDir(b.sharedDir)
	if dir == "" {
		return nil, errors.New("backend: this host has no shared folder to keep action archives in")
	}
	if err := ensureActionCacheDir(dir); err != nil {
		return nil, fmt.Errorf("backend: creating the action archive folder %s: %w", dir, err)
	}
	now := time.Now()
	budget := b.actionArchiveBudget
	if budget <= 0 {
		budget = maxActionFolderBytes
	}
	used := folderBytes(dir)
	// One client for the fill: a transport per archive would read the bundle
	// again each time and leave its own idle connections behind.
	client := b.actionHTTPClient()
	out := make([]ActionFill, 0, len(actions))
	for _, a := range actions {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		fill := ActionFill{Repository: a.Repository, SHA: a.SHA}
		if err := validActionRequest(a); err != nil {
			fill.Outcome, fill.Reason = ActionFailed, err.Error()
			out = append(out, fill)
			continue
		}
		path := actionArchivePath(dir, a)
		if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
			// Asked for again, so still in use: the time is what the
			// eviction below reads.
			_ = os.Chtimes(path, now, now)
			fill.Outcome, fill.Bytes = ActionPresent, fi.Size()
			out = append(out, fill)
			continue
		}
		room := min(int64(maxActionArchiveBytes), budget-used)
		if room <= 0 {
			fill.Outcome = ActionFailed
			fill.Reason = fmt.Sprintf("the host's action archive folder already holds its limit of %d MiB; its jobs download this action as before", budget>>20)
			out = append(out, fill)
			continue
		}
		n, err := b.fetchActionArchive(ctx, client, a, path, room)
		if err != nil {
			fill.Outcome, fill.Reason = ActionFailed, err.Error()
		} else {
			fill.Outcome, fill.Bytes = ActionFetched, n
			used += n
		}
		out = append(out, fill)
	}
	evictActionArchives(dir, now.Add(-actionArchiveKeep), b.log.Warn)
	return out, nil
}

// fetchActionArchive downloads one archive of at most limit bytes beside where
// it belongs and renames it into place, so a runner never finds half of one.
func (b *DockerBackend) fetchActionArchive(ctx context.Context, client *http.Client, a ActionRequest, path string, limit int64) (int64, error) {
	base := b.actionArchiveBase
	if base == "" {
		base = defaultActionArchiveBase
	}
	ctx, cancel := context.WithTimeout(ctx, actionFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/"+a.Repository+"/legacy.tar.gz/"+a.SHA, nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return 0, errors.New("GitHub has no archive of it for a request without credentials: the repository is private, or the commit is not in it")
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return 0, err
	}
	if err := os.Chmod(filepath.Dir(path), 0o755); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".fetch-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, io.LimitReader(resp.Body, limit+1))
	if err == nil && n > limit {
		err = fmt.Errorf("the archive is larger than the %d MiB this host has room for", limit>>20)
	}
	if err == nil {
		// What tar is about to be handed has to be a gzip stream; an error
		// page saved under an archive's name fails every job that finds it.
		var magic [2]byte
		if _, rerr := tmp.ReadAt(magic[:], 0); rerr != nil || magic != [2]byte{0x1f, 0x8b} {
			err = errors.New("what GitHub sent is not a gzip archive")
		}
	}
	if err == nil {
		err = tmp.Chmod(0o644)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return 0, err
	}
	return n, nil
}

// actionHTTPClient is what the archives are downloaded with: the agent's own
// proxy settings, and the host's extra certificate authority beside the
// system's, so a host behind a proxy that re-signs TLS can fetch them as its
// runners do. A bundle that cannot be read is left out, and the download then
// fails on the certificate and says so.
func (b *DockerBackend) actionHTTPClient() *http.Client {
	if b.extraCA == "" {
		return http.DefaultClient
	}
	pem, err := os.ReadFile(b.extraCA)
	if err != nil {
		return http.DefaultClient
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pem) {
		return http.DefaultClient
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	return &http.Client{Transport: transport}
}

// folderBytes is what the regular files below dir take, leftovers included:
// it is the disk the folder holds, not only what a runner reads.
func folderBytes(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	return total
}

// evictActionArchives removes the archives last asked for before cutoff, the
// downloads a stopped agent left half done, and the folders that leaves empty.
func evictActionArchives(dir string, cutoff time.Time, warn func(msg string, args ...any)) {
	repos, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, repo := range repos {
		if !repo.IsDir() {
			continue
		}
		sub := filepath.Join(dir, repo.Name())
		files, err := os.ReadDir(sub)
		if err != nil {
			continue
		}
		left := len(files)
		for _, f := range files {
			fi, err := f.Info()
			if err != nil || !fi.Mode().IsRegular() || fi.ModTime().After(cutoff) {
				continue
			}
			if err := os.Remove(filepath.Join(sub, f.Name())); err != nil {
				warn("could not remove an action archive nothing asks for any more", "file", filepath.Join(sub, f.Name()), "error", err)
				continue
			}
			left--
		}
		if left == 0 {
			_ = os.Remove(sub)
		}
	}
}
