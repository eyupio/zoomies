package backend

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/store"
)

const (
	checkoutSHA = "3d3c42e5aac5ba805825da76410c181273ba90b1"
	cacheSHA    = "55cc8345863c7cc4c66a329aec7e433d2d1c52a9"
)

// gzipBytes is enough of an archive for a fill, which checks that what it was
// sent is gzip and leaves reading it to the runner.
var gzipBytes = []byte{0x1f, 0x8b, 0x08, 0x00, 0x00}

// actionArchives serves an archive for actions/checkout, a page that is not an
// archive for actions/cache, and nothing for anything else, counting requests.
func actionArchives(t *testing.T) (*httptest.Server, *int) {
	t.Helper()
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		switch r.URL.Path {
		case "/actions/checkout/legacy.tar.gz/" + checkoutSHA:
			_, _ = w.Write(gzipBytes)
		case "/actions/cache/legacy.tar.gz/" + cacheSHA:
			_, _ = w.Write([]byte("<html>try again later</html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &requests
}

func actionBackend(shared, base string) *DockerBackend {
	return &DockerBackend{sharedDir: shared, actionArchiveBase: base, log: quietLogger()}
}

// A runner is given the host's archives read-only and told where they are only
// when its pool asks; a pool that does not is created exactly as before.
func TestARunnerIsGivenTheActionArchivesReadOnly(t *testing.T) {
	cfg := buildRunnerConfig(jitSpec(), dockerFlavor(), containerOptions{Now: time.Now(), ActionCacheDir: "/srv/zoomies/cache/actions"})
	if want := "/srv/zoomies/cache/actions:" + RunnerActionCacheMount + ":ro"; !slices.Contains(cfg.HostConfig.Binds, want) {
		t.Errorf("binds = %v, want %q", cfg.HostConfig.Binds, want)
	}
	if want := EnvActionArchiveCache + "=" + RunnerActionCacheMount; !slices.Contains(cfg.Env, want) {
		t.Errorf("env = %v, want %q", cfg.Env, want)
	}

	cfg = buildRunnerConfig(jitSpec(), dockerFlavor(), containerOptions{Now: time.Now()})
	for _, b := range cfg.HostConfig.Binds {
		if strings.Contains(b, RunnerActionCacheMount) {
			t.Errorf("a pool that did not ask was bound %q", b)
		}
	}
	for _, e := range cfg.Env {
		if strings.HasPrefix(e, EnvActionArchiveCache+"=") {
			t.Errorf("a pool that did not ask was told %q", e)
		}
	}
}

// The folder is the pool's to ask for and the host's to have: without a shared
// folder there is nowhere to keep archives, and the runner starts without.
func TestTheActionArchivesAreMountedOnlyWhereThePoolAsksAndTheHostCanKeepThem(t *testing.T) {
	shared := t.TempDir()
	for _, tc := range []struct {
		name    string
		shared  string
		actions bool
		want    string
	}{
		{"asked for, with a shared folder", shared, true, filepath.Join(shared, "cache", "actions")},
		{"not asked for", shared, false, ""},
		{"asked for, with no shared folder", "", true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := jitSpec()
			spec.Cache = store.CacheConfig{Scope: store.CacheScopePool, Actions: tc.actions}
			var opts containerOptions
			actionBackend(tc.shared, "").prepareCacheDirs(spec, &opts)
			if opts.ActionCacheDir != tc.want {
				t.Errorf("ActionCacheDir = %q, want %q", opts.ActionCacheDir, tc.want)
			}
		})
	}
}

// The archives are one copy for every pool because no job can write to them. A
// pool cache is writable, so a pool whose cache reaches that folder is refused,
// as its source is written or through a link, and whether or not the pool reads
// the archives itself.
func TestAPoolCacheThatReachesTheActionArchivesIsRefused(t *testing.T) {
	shared := t.TempDir()
	archives := filepath.Join(shared, "cache", "actions")
	if err := os.MkdirAll(archives, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Symlink(archives, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		shared  string
		source  string
		refused bool
	}{
		{"kept in the archive folder", shared, archives, true},
		{"kept below the archive folder", shared, filepath.Join(archives, "pools"), true},
		{"kept in the archive folder through a link", shared, link, true},
		{"kept beside the archive folder", shared, filepath.Join(shared, "cache"), false},
		{"kept in a daemon volume", shared, "", false},
		{"on a host with no shared folder", "", archives, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := jitSpec()
			spec.Cache = store.CacheConfig{Enabled: true, Scope: store.CacheScopePool, Source: tc.source}
			err := poolCacheInActionArchives(spec, tc.shared)
			if tc.refused != (err != nil) {
				t.Fatalf("refused = %v, want %v (error: %v)", err != nil, tc.refused, err)
			}
			if err != nil && !strings.Contains(err.Error(), "cache source") {
				t.Errorf("the refusal does not say what to change: %v", err)
			}
		})
	}
	spec := jitSpec()
	spec.Cache = store.CacheConfig{Enabled: true, Scope: store.CacheScopePool, Source: archives}
	if _, err := actionBackend(shared, "").Create(context.Background(), spec); err == nil || !strings.Contains(err.Error(), "action archives") {
		t.Errorf("Create = %v; want the pool refused before anything is mounted", err)
	}
}

// A fill downloads what the host lacks to the path the runner reads, leaves
// what it has alone, and reports each archive on its own: one that cannot be
// had does not cost the others.
func TestFillActionCacheKeepsEachArchiveWhereTheRunnerLooks(t *testing.T) {
	srv, requests := actionArchives(t)
	shared := t.TempDir()
	b := actionBackend(shared, srv.URL)
	ask := []ActionRequest{
		{Repository: "actions/checkout", SHA: checkoutSHA},
		{Repository: "actions/cache", SHA: cacheSHA},
		{Repository: "private/action", SHA: checkoutSHA},
		{Repository: "../escape", SHA: checkoutSHA},
		{Repository: "actions/checkout", SHA: "v7"},
	}

	fills, err := b.FillActionCache(context.Background(), ask)
	if err != nil {
		t.Fatalf("FillActionCache: %v", err)
	}
	var got []string
	for _, f := range fills {
		got = append(got, f.Repository+" "+f.Outcome)
	}
	want := []string{"actions/checkout fetched", "actions/cache failed", "private/action failed", "../escape failed", "actions/checkout failed"}
	if !slices.Equal(got, want) {
		t.Fatalf("outcomes = %v, want %v", got, want)
	}
	if !strings.Contains(fills[1].Reason, "not a gzip archive") || !strings.Contains(fills[2].Reason, "private") {
		t.Errorf("reasons = %q and %q; want what was wrong with each", fills[1].Reason, fills[2].Reason)
	}

	dir := filepath.Join(shared, "cache", "actions")
	archive := filepath.Join(dir, "actions_checkout", checkoutSHA+".tar.gz")
	fi, err := os.Stat(archive)
	if err != nil {
		t.Fatalf("the archive is not where the runner looks for it: %v", err)
	}
	if fi.Mode().Perm()&0o004 == 0 {
		t.Errorf("the archive's mode is %v; the runner, another account, has to read it", fi.Mode().Perm())
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*", "*"))
	if len(left) != 1 {
		t.Errorf("the folder holds %v; want only the archive that was fetched", left)
	}
	if *requests != 3 {
		t.Errorf("%d requests were made; a request that names no repository or no commit must not reach GitHub", *requests)
	}

	*requests = 0
	fills, err = b.FillActionCache(context.Background(), ask[:1])
	if err != nil || len(fills) != 1 || fills[0].Outcome != ActionPresent || *requests != 0 {
		t.Errorf("a second fill = %+v, %v, after %d requests; want the archive present and nothing downloaded", fills, err, *requests)
	}
}

// An archive stays for as long as fills keep asking for it, and goes once none
// has for a long time, with the folder it leaves empty.
func TestFillActionCacheDropsArchivesNothingAsksForAnyMore(t *testing.T) {
	srv, _ := actionArchives(t)
	shared := t.TempDir()
	b := actionBackend(shared, srv.URL)
	dir := filepath.Join(shared, "cache", "actions")
	old := time.Now().Add(-2 * actionArchiveKeep)
	stale := filepath.Join(dir, "old_action", cacheSHA+".tar.gz")
	kept := filepath.Join(dir, "actions_checkout", checkoutSHA+".tar.gz")
	for _, p := range []string{stale, kept} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, gzipBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := b.FillActionCache(context.Background(), []ActionRequest{{Repository: "actions/checkout", SHA: checkoutSHA}}); err != nil {
		t.Fatalf("FillActionCache: %v", err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("an archive the fill asked for was dropped: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(stale)); !os.IsNotExist(err) {
		t.Errorf("an archive nothing asks for, and its folder, are still there: %v", err)
	}
}

func TestFillActionCacheNeedsASharedFolder(t *testing.T) {
	if _, err := actionBackend("", "").FillActionCache(context.Background(), []ActionRequest{{Repository: "actions/checkout", SHA: checkoutSHA}}); err == nil {
		t.Fatal("a host with nowhere to keep archives filled its cache")
	}
}

// A host behind a proxy that re-signs TLS reaches GitHub through a certificate
// only its extra authority vouches for, and the fill has to trust it as the
// runners do: without the bundle the same download fails on the certificate.
func TestFillActionCacheTrustsTheHostsExtraAuthority(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(gzipBytes)
	}))
	t.Cleanup(srv.Close)
	bundle := filepath.Join(t.TempDir(), "extra-ca.crt")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(bundle, cert, 0o644); err != nil {
		t.Fatal(err)
	}
	request := []ActionRequest{{Repository: "actions/checkout", SHA: checkoutSHA}}

	without := &DockerBackend{sharedDir: t.TempDir(), actionArchiveBase: srv.URL, log: quietLogger()}
	fills, err := without.FillActionCache(context.Background(), request)
	if err != nil || len(fills) != 1 || fills[0].Outcome != ActionFailed {
		t.Fatalf("without the bundle: fills = %+v, err = %v; want the one archive failed", fills, err)
	}

	with := &DockerBackend{sharedDir: t.TempDir(), actionArchiveBase: srv.URL, extraCA: bundle, log: quietLogger()}
	fills, err = with.FillActionCache(context.Background(), request)
	if err != nil || len(fills) != 1 || fills[0].Outcome != ActionFetched {
		t.Fatalf("with the bundle: fills = %+v, err = %v; want the archive fetched", fills, err)
	}
}

// The folder shares a disk with every runner on the host, and anyone who can
// merge a workflow chooses what is asked for, so the folder as a whole has a
// limit: an archive that would take it past that is refused, without a
// download when there is no room at all, and nothing half-written is left.
func TestFillActionCacheKeepsTheFolderWithinItsLimit(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_, _ = w.Write(gzipBytes)
	}))
	t.Cleanup(srv.Close)
	shared := t.TempDir()
	b := actionBackend(shared, srv.URL)
	b.actionArchiveBudget = 2 * int64(len(gzipBytes))
	ask := []ActionRequest{
		{Repository: "big/one", SHA: checkoutSHA},
		{Repository: "big/two", SHA: checkoutSHA},
		{Repository: "big/three", SHA: checkoutSHA},
	}

	fills, err := b.FillActionCache(context.Background(), ask)
	if err != nil {
		t.Fatalf("FillActionCache: %v", err)
	}
	var got []string
	for _, f := range fills {
		got = append(got, f.Repository+" "+f.Outcome)
	}
	if want := []string{"big/one fetched", "big/two fetched", "big/three failed"}; !slices.Equal(got, want) {
		t.Fatalf("outcomes = %v, want %v", got, want)
	}
	if !strings.Contains(fills[2].Reason, "limit") || requests != 2 {
		t.Errorf("the third archive failed with %q after %d requests; want it refused for the limit, never downloaded", fills[2].Reason, requests)
	}

	// Room for part of an archive is not room for it.
	b.actionArchiveBudget += int64(len(gzipBytes)) - 1
	fills, err = b.FillActionCache(context.Background(), ask[2:])
	if err != nil || len(fills) != 1 || fills[0].Outcome != ActionFailed || !strings.Contains(fills[0].Reason, "room") {
		t.Fatalf("a fill with too little room = %+v, %v; want the archive refused for its size", fills, err)
	}
	if left, _ := filepath.Glob(filepath.Join(shared, "cache", "actions", "*", "*")); len(left) != 2 {
		t.Errorf("the folder holds %v; want only the two archives that fit", left)
	}
}
