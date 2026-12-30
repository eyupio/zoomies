package backend

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/store"
)

// resolvedImage is what the pool's image, runner:dev, names on the test host.
const resolvedImage = "runner@sha256:immutable"

// busyPool is a pool with live containers and a cache well over its limit: one
// package folder in use, and a tool generation from each of three images. The
// pool's current image is the oldest of them, because a tag can be moved back
// and a folder's age does not say which one the next runner is given.
func busyPool(t *testing.T, containers func(tools string) []ContainerSummary, more map[string]http.HandlerFunc) (*DockerBackend, string, string) {
	t.Helper()
	shared := t.TempDir()
	spec := serviceSpec("pool_maintenance")
	spec.Cache.Source = filepath.Join(shared, "packages")
	spec.Cache.Tools = true
	spec.Cache.SizeLimit = 150
	identity, err := cacheIdentity(spec)
	if err != nil {
		t.Fatal(err)
	}
	packages, _ := cacheDirectory(spec)
	tools := filepath.Join(shared, "cache", "tools", identity)
	spec.Image = resolvedImage
	dir, err := toolCacheDir(spec, shared)
	if err != nil {
		t.Fatal(err)
	}
	current := filepath.Base(dir)
	routes := map[string]http.HandlerFunc{
		"GET " + v + "/images/runner:dev/json": func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, 200, map[string]any{"Id": "sha256:config", "RepoDigests": []string{resolvedImage}})
		},
		"GET " + v + "/containers/json": func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, 200, containers(tools))
		},
	}
	maps.Copy(routes, more)
	f := newFakeEngine(t, routes)
	b := dockerBackendFor(t, f, DockerOptions{SharedDir: shared})
	b.SetCachePolicies([]CachePolicy{{PoolID: spec.PoolID, Backend: store.BackendDocker, Image: "runner:dev", Cache: spec.Cache}})
	writeCacheBytes(t, packages, "go-build/entry", 100, 9*time.Hour)
	at := time.Now().Add(-9 * time.Hour)
	if err := os.Chtimes(filepath.Join(packages, "go-build"), at, at); err != nil {
		t.Fatal(err)
	}
	for name, age := range map[string]time.Duration{current: 3 * time.Hour, "image-running": 2 * time.Hour, "image-unused": time.Hour} {
		writeCacheBytes(t, tools, name+"/version", 100, age)
		at := time.Now().Add(-age)
		if err := os.Chtimes(filepath.Join(tools, name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	return b, packages, tools
}

// currentGeneration is the tool folder busyPool's next runner would be given.
func currentGeneration(t *testing.T, b *DockerBackend) string {
	t.Helper()
	p := b.cachePolicies[0]
	dir, err := toolCacheDir(Spec{PoolID: p.PoolID, Image: resolvedImage, Cache: p.Cache}, b.sharedDir)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Base(dir)
}

// liveRunner is a runner's listing row, with the mounts the daemon reports.
func liveRunner(farm string, mounts ...string) ContainerSummary {
	c := ContainerSummary{ID: "runner", State: "running", Labels: map[string]string{LabelPoolID: "pool_maintenance", LabelToolFarm: farm}}
	for _, m := range mounts {
		c.Mounts = append(c.Mounts, struct {
			Source string `json:"Source"`
		}{m})
	}
	return c
}

func entryNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// Every runner image that moves leaves a whole set of toolchains behind, over a
// gigabyte each. On a host that is seldom idle they were kept until the disk
// filled, although nothing had them mounted.
func TestABusyPoolLosesTheToolGenerationsNoContainerHasMounted(t *testing.T) {
	b, packages, tools := busyPool(t, func(tools string) []ContainerSummary {
		return []ContainerSummary{
			liveRunner("farm", filepath.Join(tools, "image-running")),
			// The sidecar is given no tool cache, and has no say in it.
			{ID: "sidecar", State: "running", Labels: map[string]string{LabelPoolID: "pool_maintenance", LabelRole: roleDinD}},
			// Zoomies' own container mounts the whole shared folder.
			{ID: "zoomies", State: "running", Mounts: liveRunner("", filepath.Dir(filepath.Dir(filepath.Dir(tools)))).Mounts},
		}
	}, nil)
	b.MaintainCaches(context.Background())
	if got := entryNames(t, tools); !slices.Equal(got, []string{currentGeneration(t, b), "image-running"}) {
		t.Fatalf("tool generations left = %v, want the mounted one and the current image's", got)
	}
	if got := entryNames(t, packages); !slices.Equal(got, []string{"go-build"}) {
		t.Fatalf("a running job lost its packages: %v", got)
	}
	st := storageOf(t, b)
	if st.ToolsBytes != 200 || st.PackageBytes != 100 || !strings.HasPrefix(st.Deferred, "A container") {
		t.Fatalf("storage = %+v", st)
	}
}

// Podman's listing, and Docker Desktop's, need not give a mount by the path it
// was asked for. A runner whose tool cache cannot be matched to a generation
// says only that one of them is in use.
func TestAToolCacheThatCannotBeMatchedHoldsEveryGeneration(t *testing.T) {
	for name, c := range map[string]ContainerSummary{
		"no mounts listed":  liveRunner("farm"),
		"mounts respelt":    liveRunner("farm", "/host_mnt/somewhere/image-running"),
		"the whole folder":  liveRunner("farm", "TOOLS"),
		"a fill still open": {ID: "fill", State: "running", Labels: map[string]string{LabelPoolID: "pool_maintenance", LabelRole: roleToolFill}},
	} {
		t.Run(name, func(t *testing.T) {
			b, _, tools := busyPool(t, func(tools string) []ContainerSummary {
				for i := range c.Mounts {
					c.Mounts[i].Source = strings.Replace(c.Mounts[i].Source, "TOOLS", tools, 1)
				}
				return []ContainerSummary{c}
			}, nil)
			b.MaintainCaches(context.Background())
			if got := entryNames(t, tools); len(got) != 3 {
				t.Fatalf("tool generations left = %v, want all three", got)
			}
		})
	}
}

// No runner will be given an older image's toolchains again, so they are waste
// whatever the limit says, and with nothing running as much as with a job on.
// Packages are only given up for the limit.
func TestSupersededToolGenerationsGoEvenUnderTheLimit(t *testing.T) {
	for name, running := range map[string]bool{"busy": true, "idle": false} {
		t.Run(name, func(t *testing.T) {
			b, packages, tools := busyPool(t, func(tools string) []ContainerSummary {
				if !running {
					return nil
				}
				return []ContainerSummary{liveRunner("farm", filepath.Join(tools, "image-running"))}
			}, nil)
			b.cachePolicies[0].Cache.SizeLimit = 1000
			b.MaintainCaches(context.Background())
			want := []string{currentGeneration(t, b)}
			if running {
				want = append(want, "image-running")
			}
			if got := entryNames(t, tools); !slices.Equal(got, want) {
				t.Fatalf("tool generations left = %v, want %v", got, want)
			}
			if got := entryNames(t, packages); len(got) != 1 {
				t.Fatalf("a pool under its limit lost its packages: %v", got)
			}
			if st := storageOf(t, b); st.Deferred != "" {
				t.Fatalf("a cache inside its limit has nothing to defer: %q", st.Deferred)
			}
		})
	}
}

// Without knowing which generation the next runner gets, every one of them may
// be it. An unlimited pool was promised that its tools are kept.
func TestToolGenerationsAreKeptWhenNoneIsKnownToBeSupersededOrThePoolHasNoLimit(t *testing.T) {
	for name, change := range map[string]func(*CachePolicy){
		"an older controller names no image": func(p *CachePolicy) { p.Image = "" },
		"the image is not on this host":      func(p *CachePolicy) { p.Image = "elsewhere:dev" },
		"no limit":                           func(p *CachePolicy) { p.Cache.SizeLimit = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			b, _, tools := busyPool(t, func(tools string) []ContainerSummary {
				return []ContainerSummary{liveRunner("farm", filepath.Join(tools, "image-running"))}
			}, map[string]http.HandlerFunc{
				"GET " + v + "/images/elsewhere:dev/json": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) },
			})
			change(&b.cachePolicies[0])
			b.MaintainCaches(context.Background())
			if got := entryNames(t, tools); len(got) != 3 {
				t.Fatalf("tool generations left = %v, want all three", got)
			}
		})
	}
}

// Under Compose, Zoomies is itself a container with the whole shared folder
// mounted. Counting that as a use of every cache below it left such a host
// never idle, and its packages never evicted.
func TestZoomiesOwnContainerDoesNotHoldTheCachesItLooksAfter(t *testing.T) {
	b, packages, _ := busyPool(t, func(tools string) []ContainerSummary {
		shared := filepath.Dir(filepath.Dir(filepath.Dir(tools)))
		return []ContainerSummary{{ID: "zoomies", State: "running", Mounts: liveRunner("", shared).Mounts}}
	}, nil)
	b.MaintainCaches(context.Background())
	if got := entryNames(t, packages); len(got) != 0 {
		t.Fatalf("packages left = %v", got)
	}
}

// One folder the agent may not write to is no reason to leave the other one
// over the limit, and the host card has to say what to change.
func TestACacheFolderTheAgentCannotWriteToDoesNotStopTheOther(t *testing.T) {
	requirePOSIX(t)
	if os.Geteuid() == 0 {
		t.Skip("root may write to any folder")
	}
	b, packages, tools := busyPool(t, func(string) []ContainerSummary { return nil }, nil)
	if err := os.Chmod(packages, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(packages, 0o755) })
	b.MaintainCaches(context.Background())
	// The packages are older and are tried first, and the pool stays over its
	// limit without them, so the idle pool gives up all of its tools.
	if got := entryNames(t, tools); len(got) != 0 {
		t.Fatalf("tool generations left = %v", got)
	}
	if st := storageOf(t, b); st.PackageBytes != 100 || !strings.Contains(st.Deferred, "cannot write") {
		t.Fatalf("storage = %+v", st)
	}
}

// A job can leave a folder only its own account may open. That is weighed as
// what can be seen of it; failing the whole measurement switched the limit off.
func TestAFolderTheAgentCannotOpenDoesNotStopThePoolBeingMeasured(t *testing.T) {
	info, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	refused := &os.PathError{Op: "open", Path: "private", Err: os.ErrPermission}
	var e cacheDiskEntry
	if err := e.weigh(fs.FileInfoToDirEntry(info), refused); !errors.Is(err, fs.SkipDir) {
		t.Fatalf("weighing a private folder = %v, want it skipped", err)
	}
}

// The agent is the unprivileged zoomies account, and what a job or a fill wrote
// belongs to the runner's. Deleting it as the agent fails, so before this an
// idle host over its limit stayed over it for ever, saying nothing in the log.
func TestAnIdleCacheTheAgentCannotDeleteIsRemovedByTheDaemon(t *testing.T) {
	requirePOSIX(t)
	for _, scenario := range []string{"removed", "helper fails", "no image known"} {
		t.Run(scenario, func(t *testing.T) {
			var created []ContainerCreateRequest
			b, packages, tools := busyPool(t, func(string) []ContainerSummary { return nil }, map[string]http.HandlerFunc{
				"GET " + v + "/containers/{id}/json": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) },
				"POST " + v + "/containers/create": func(w http.ResponseWriter, r *http.Request) {
					var req ContainerCreateRequest
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Error(err)
					}
					created = append(created, req)
					writeJSON(w, 201, map[string]string{"Id": "helper"})
				},
				"POST " + v + "/containers/helper/start": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) },
				"POST " + v + "/containers/helper/wait": func(w http.ResponseWriter, r *http.Request) {
					if scenario == "helper fails" {
						writeJSON(w, 200, map[string]int{"StatusCode": 1})
						return
					}
					// Model the daemon removing exactly what the command names.
					req := created[len(created)-1]
					dir, _, _ := strings.Cut(req.HostConfig.Binds[0], ":")
					for _, path := range req.Entrypoint[3:] {
						if err := os.RemoveAll(filepath.Join(dir, strings.TrimPrefix(path, "/cleanup/"))); err != nil {
							t.Error(err)
						}
					}
					writeJSON(w, 200, map[string]int{"StatusCode": 0})
				},
				"DELETE " + v + "/containers/{id}": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) },
			})
			if scenario == "no image known" {
				b.cachePolicies[0].Image = ""
			}
			b.removeEntry = func(_ *os.Root, name string) error {
				return &os.PathError{Op: "unlinkat", Path: name, Err: os.ErrPermission}
			}
			b.MaintainCaches(context.Background())
			st := storageOf(t, b)
			if scenario != "removed" {
				if st.TotalBytes != 400 || st.Deferred == "" {
					t.Fatalf("bytes still on the disk were reported freed: %+v", st)
				}
				return
			}
			if st.TotalBytes != 100 || st.Deferred != "" {
				t.Fatalf("storage = %+v", st)
			}
			if got := entryNames(t, tools); !slices.Equal(got, []string{currentGeneration(t, b)}) || len(entryNames(t, packages)) != 0 {
				t.Fatalf("left behind: tools %v, packages %v", got, entryNames(t, packages))
			}
			for _, req := range created {
				hc := req.HostConfig
				if req.Image != resolvedImage || req.User != "0:0" || !slices.Equal(req.Entrypoint[:3], []string{"/bin/rm", "-rf", "--"}) {
					t.Fatalf("unsafe helper: %+v", req)
				}
				if hc.NetworkMode != "none" || !hc.ReadonlyRootfs || hc.Privileged || !slices.Equal(hc.CapDrop, []string{"ALL"}) || len(hc.Binds) != 1 {
					t.Fatalf("helper has excessive access: %+v", hc)
				}
			}
		})
	}
}

// Runner starts wait on the gate, and a cache is hundreds of thousands of
// files. An entry is moved out of reach under it and deleted after it.
func TestDeletingAnEvictedEntryDoesNotHoldRunnerStarts(t *testing.T) {
	b, _, tools := busyPool(t, func(string) []ContainerSummary { return nil }, nil)
	b.removeEntry = func(root *os.Root, name string) error {
		if !b.cacheGate.TryLock() {
			t.Error("the gate is held while files are deleted")
		} else {
			b.cacheGate.Unlock()
		}
		return root.RemoveAll(name)
	}
	b.MaintainCaches(context.Background())
	if got := entryNames(t, tools); !slices.Equal(got, []string{currentGeneration(t, b)}) {
		t.Fatalf("tool generations left = %v", got)
	}
}

// An agent that stopped between the move and the deletion has left the bytes on
// the disk under a name nothing else will ever look for.
//
// It counts towards nothing live either: with it gone the pool is inside its
// limit, so evicting for the bytes it holds would cost a package for nothing.
func TestAnInterruptedEvictionIsFinishedBeforeAnythingElseIsEvicted(t *testing.T) {
	b, packages, tools := busyPool(t, func(string) []ContainerSummary { return nil }, nil)
	b.cachePolicies[0].Cache.SizeLimit = 200
	writeCacheBytes(t, packages, evictedPrefix+"1-0/entry", 50, time.Minute)
	b.MaintainCaches(context.Background())
	if got := entryNames(t, packages); !slices.Equal(got, []string{"go-build"}) {
		t.Fatalf("packages left = %v", got)
	}
	if got := entryNames(t, tools); !slices.Equal(got, []string{currentGeneration(t, b)}) {
		t.Fatalf("tool generations left = %v", got)
	}
}

func TestAnInterruptedEvictionIsFinishedEvenUnderTheLimitAndWhileBusy(t *testing.T) {
	b, packages, _ := busyPool(t, func(tools string) []ContainerSummary {
		return []ContainerSummary{liveRunner("farm", filepath.Join(tools, "image-running"))}
	}, nil)
	b.cachePolicies[0].Cache.SizeLimit = 1000
	writeCacheBytes(t, packages, evictedPrefix+"1-0/entry", 50, time.Hour)
	b.MaintainCaches(context.Background())
	if got := entryNames(t, packages); !slices.Equal(got, []string{"go-build"}) {
		t.Fatalf("packages left = %v", got)
	}
	if st := storageOf(t, b); st.PackageBytes != 100 {
		t.Fatalf("storage = %+v", st)
	}
}
