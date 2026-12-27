package backend

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/eyupio/zoomies/internal/cacheservice"
	"github.com/eyupio/zoomies/internal/store"
)

// CachePolicy contains only the settings needed for host maintenance. It never
// carries a runner's credentials, environment or image-pull authorisation.
type CachePolicy struct {
	PoolID     string            `json:"pool_id"`
	Backend    store.BackendKind `json:"backend"`
	Repository string            `json:"repository,omitempty"`
	// Image is what the pool's next runner would be created from. It says which
	// tool generation is current, and is what deletes files the agent may not.
	// An older controller does not send it.
	Image string            `json:"image,omitempty"`
	Cache store.CacheConfig `json:"cache"`
}

// CacheStorage is an apparent-size measurement, not a quota or a placement
// estimate. Deferred explains why an over-limit cache could not be pruned.
type CacheStorage struct {
	PoolID       string    `json:"pool_id"`
	PackageBytes int64     `json:"package_bytes"`
	ToolsBytes   int64     `json:"tools_bytes"`
	ServiceBytes int64     `json:"service_bytes"`
	TotalBytes   int64     `json:"total_bytes"`
	SizeLimit    int64     `json:"size_limit"`
	MeasuredAt   time.Time `json:"measured_at"`
	Deferred     string    `json:"deferred,omitempty"`
}

type cacheMaintainer interface {
	SetCachePolicies([]CachePolicy)
	MaintainCaches(context.Context)
}

func (r *Registry) SetCachePolicies(policies []CachePolicy) {
	for _, b := range r.backends {
		if m, ok := b.(cacheMaintainer); ok {
			m.SetCachePolicies(policies)
		}
	}
}

func (r *Registry) MaintainCaches(ctx context.Context) {
	for _, b := range r.backends {
		if ctx.Err() != nil {
			return
		}
		if m, ok := b.(cacheMaintainer); ok {
			m.MaintainCaches(ctx)
		}
	}
}

func (b *DockerBackend) SetCachePolicies(policies []CachePolicy) {
	b.cacheGate.Lock()
	defer b.cacheGate.Unlock()
	b.cachePolicies = nil
	for _, p := range policies {
		if p.Backend == b.Kind() && p.Cache.Enabled {
			b.cachePolicies = append(b.cachePolicies, p)
		}
	}
	if len(b.cachePolicies) == 0 {
		b.cacheStorage = nil
	}
	if b.cacheSvcs != nil {
		b.cacheSvcs.mu.Lock()
		b.cacheSvcs.policyLimits = make(map[string]int64, len(b.cachePolicies))
		for _, p := range policies {
			if p.Cache.Enabled {
				b.cacheSvcs.policyLimits[p.PoolID] = p.Cache.SizeLimit
			}
		}
		b.cacheSvcs.mu.Unlock()
	}
}

// A start can be between preparing a bind and creating its container. The
// inventory cannot see that interval, so maintenance must also hold this gate.
func (b *DockerBackend) beginCacheUse() func() {
	b.cacheGate.Lock()
	b.cacheBusy++
	b.cacheGate.Unlock()
	return func() { b.cacheGate.Lock(); b.cacheBusy--; b.cacheGate.Unlock() }
}

// cachePass is one pool's cache as a maintenance pass found it: what was
// measured before the gates were taken, and what eviction may then act on.
type cachePass struct {
	policy                           CachePolicy
	spec                             Spec
	st                               CacheStorage
	packageDir, toolsDir, serviceDir string
	measurable                       bool
	roots                            []*os.Root
	entries                          []cacheDiskEntry
	// settled says the pool's line is already written and nothing may be
	// evicted for it: its folders could not be told apart or resolved.
	settled bool
	// stale says the pool's policy was changed or withdrawn while its cache
	// was being measured. Nothing is evicted on a policy that no longer stands,
	// and the line the host last reported is kept until the next pass.
	stale bool
	// image is the policy's image as this host's daemon resolves it now, and
	// generation the tool folder a runner created from it is given. Both are
	// empty when that cannot be told.
	image, generation string
	// evicted is what has been moved out of the runners' reach and is still to be
	// deleted, by its new name.
	evicted []cacheDiskEntry
	// budgetFailed says the cache service was not told its room, so what it
	// holds was not changed by this pass and is not read again.
	budgetFailed bool
}

// MaintainCaches also runs when placement is disk-blocked and no new runner
// will arrive to trigger the old create-time prune.
//
// It measures first and takes the gates second. A package cache is millions of
// small files on a busy host, and a runner start waits on the same gates, so a
// pass that walked every tree while holding them held every start on the host
// for as long as the walk took. What is measured without the gates can be a
// little stale by the time they are taken; whether anything is using the cache
// is asked only once they are held, so a stale size costs an eviction that is
// slightly too large or too small, never a file deleted under a job.
func (b *DockerBackend) MaintainCaches(ctx context.Context) {
	b.cacheGate.Lock()
	policies := append([]CachePolicy(nil), b.cachePolicies...)
	b.cacheGate.Unlock()
	if len(policies) == 0 {
		return
	}
	// Measuring is bounded on its own: a cache that takes too long to walk is
	// left as last reported, and must not use up the time a deletion is given.
	measuring, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	passes := make([]*cachePass, 0, len(policies))
	defer func() {
		for _, pass := range passes {
			for _, root := range pass.roots {
				_ = root.Close()
			}
		}
	}()
	for _, p := range policies {
		if measuring.Err() != nil {
			break
		}
		passes = append(passes, b.measureCache(measuring, p))
	}
	b.evictCaches(measuring, passes)
	measured := measuring.Err() == nil
	b.deleteEvicted(ctx, passes)
	b.budgetServices(passes)
	ctx, cancelRest := context.WithTimeout(ctx, 20*time.Second)
	defer cancelRest()
	out := make([]CacheStorage, 0, len(passes))
	for _, pass := range passes {
		st := &pass.st
		if pass.stale {
			continue
		}
		if !pass.settled && !st.MeasuredAt.IsZero() && pass.measurable && !pass.budgetFailed {
			// The service evicts through its own index as its budget shrinks,
			// so what it holds is read again, and again without the gates.
			if n, err := measuredCacheTree(ctx, pass.serviceDir); err == nil {
				st.ServiceBytes = n
			} else {
				st.MeasuredAt = time.Time{}
				st.Deferred = "Cache service storage could not be measured"
			}
		}
		st.TotalBytes = st.PackageBytes + st.ToolsBytes + st.ServiceBytes
		if st.overLimit() && st.Deferred == "" {
			st.Deferred = "Open cache transfers or metadata still exceed the limit"
		}
		out = append(out, *st)
	}
	b.cacheGate.Lock()
	defer b.cacheGate.Unlock()
	// Do not replace an earlier measurement with a false zero on cancellation,
	// nor bring one back for policies withdrawn while this pass was measuring.
	if measured && ctx.Err() == nil && len(b.cachePolicies) > 0 {
		for _, pass := range passes {
			if !pass.stale {
				continue
			}
			for _, earlier := range b.cacheStorage {
				if earlier.PoolID == pass.policy.PoolID {
					out = append(out, earlier)
				}
			}
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].PoolID < out[j].PoolID })
		b.cacheStorage = out
	}
}

// measureCache reads one pool's cache from disk. It holds no gate and deletes
// nothing.
func (b *DockerBackend) measureCache(ctx context.Context, p CachePolicy) *cachePass {
	pass := &cachePass{
		policy: p,
		spec:   Spec{PoolID: p.PoolID, Repository: p.Repository, Cache: p.Cache},
		st:     CacheStorage{PoolID: p.PoolID, SizeLimit: p.Cache.SizeLimit},
	}
	st := &pass.st
	identity, err := cacheIdentity(pass.spec)
	if err != nil {
		st.Deferred, pass.settled = "Cache identity could not be resolved", true
		return pass
	}
	pass.packageDir, pass.measurable = cacheDirectory(pass.spec)
	if b.sharedDir != "" {
		pass.toolsDir = filepath.Join(b.sharedDir, "cache", "tools", identity)
		pass.serviceDir = filepath.Join(b.sharedDir, "cache", "service", identity)
	}
	if pass.packageDir != "" && (cachePathsOverlap(pass.packageDir, pass.toolsDir) || cachePathsOverlap(pass.packageDir, pass.serviceDir)) {
		st.Deferred, pass.settled = "Package cache overlaps tool or service storage; choose a separate cache source", true
		return pass
	}
	if b.sharedDir == "" && (p.Cache.Tools || p.Cache.Service) {
		st.Deferred, pass.settled = "Tool or service storage is unavailable; total size is unknown", true
		return pass
	}
	for _, part := range []struct{ path, kind string }{{pass.packageDir, "package"}, {pass.toolsDir, "tools"}} {
		if part.path == "" {
			continue
		}
		root, err := openCacheRoot(part.path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			st.Deferred = cacheRootRefusal(err)
			break
		}
		pass.roots = append(pass.roots, root)
		items, err := readCacheEntries(ctx, root, part.kind)
		if err != nil {
			st.Deferred = "Cache size could not be measured"
			break
		}
		pass.entries = append(pass.entries, items...)
	}
	for _, e := range pass.entries {
		if e.kind == "package" {
			st.PackageBytes += e.size
		} else {
			st.ToolsBytes += e.size
		}
	}
	st.ServiceBytes, err = measuredCacheTree(ctx, pass.serviceDir)
	if err != nil {
		st.Deferred = "Cache service storage could not be measured"
	}
	if st.Deferred == "" {
		st.MeasuredAt = time.Now().UTC()
	}
	return pass
}

// evictCaches is the part of a pass that needs every backend's gate: asking
// whether anything is using a cache, deleting from it, and telling the cache
// service how much room is left.
func (b *DockerBackend) evictCaches(ctx context.Context, passes []*cachePass) {
	unlock := b.lockCachePeers()
	defer unlock()
	var inventory []ContainerSummary
	var inventoryErr error
	busy := false
	for _, peer := range b.cacheBackendPeers() {
		rows, err := peer.api.ContainerList(ctx, nil)
		inventory = append(inventory, rows...)
		inventoryErr = errors.Join(inventoryErr, err)
		busy = busy || peer.cacheBusy > 0
	}
	b.markStale(passes)
	for _, pass := range passes {
		if pass.stale || pass.settled {
			continue
		}
		st, p := &pass.st, pass.policy
		b.resolveGeneration(ctx, pass)
		used, held := false, func(string) bool { return true }
		if !st.MeasuredAt.IsZero() {
			switch {
			case !pass.measurable:
				st.Deferred = "Package cache is a daemon volume; its size is unknown"
			case inventoryErr != nil:
				st.Deferred = "Container inventory unavailable; cleanup deferred"
			case busy:
				st.Deferred = "A runner start or tool fill is in progress"
			default:
				used, held = pass.inUse(inventory)
			}
		}
		sort.Slice(pass.entries, func(i, j int) bool {
			a, b := pass.entries[i], pass.entries[j]
			if a.mtime == b.mtime {
				return a.kind+a.name < b.kind+b.name
			}
			return a.mtime < b.mtime
		})
		// What an earlier pass moved is out of every runner's reach already, so it
		// goes whatever the limit says and whoever is running, and it is taken off
		// the total before anything live is judged against the limit.
		var live []cacheDiskEntry
		for _, e := range pass.entries {
			if strings.HasPrefix(e.name, evictedPrefix) {
				pass.evicted = append(pass.evicted, e)
				st.add(e.kind, -e.size)
			} else {
				live = append(live, e)
			}
		}
		if st.Deferred == "" && st.SizeLimit > 0 {
			// The service evicts through its own index, so its bytes are
			// reserved here; it is then given the room that is left.
			stuck := map[string]bool{}
			evict := func(e cacheDiskEntry) {
				moved := fmt.Sprintf("%s%d-%d", evictedPrefix, time.Now().UnixNano(), len(pass.evicted))
				if err := e.root.Rename(e.name, moved); err != nil {
					b.log.Warn("could not evict a cache entry; the agent has to be able to write to the cache folder itself", "pool", p.PoolID, "kind", e.kind, "entry", e.name, "error", err)
					stuck[e.kind] = true
					return
				}
				e.name = moved
				pass.evicted = append(pass.evicted, e)
				st.add(e.kind, -e.size)
			}
			// Superseded tool generations first, and whether or not the pool is
			// over its limit: no runner will be given one again.
			var rest []cacheDiskEntry
			for _, e := range live {
				if e.kind == "tools" && pass.generation != "" && e.name != pass.generation && !held(e.name) {
					evict(e)
				} else {
					rest = append(rest, e)
				}
			}
			for _, e := range rest {
				if !used && st.overLimit() && !stuck[e.kind] {
					evict(e)
				}
			}
			switch {
			case len(stuck) > 0:
				st.Deferred = "The agent cannot write to this cache's folder; keep the pool's cache under the host's shared folder"
			case used && st.overLimit():
				st.Deferred = "A container is still using this pool's cache; packages wait for an idle host, or raise the pool's cache size limit"
			}
		}
	}
}

// markStale marks the passes whose policy no longer stands. Measuring and
// deleting are done without the gates, and a heartbeat can replace or withdraw
// the policies meanwhile: maintenance paused, a pool's limit raised. What is
// acted on has to be what the policy says now. Caller holds the gates.
func (b *DockerBackend) markStale(passes []*cachePass) {
	current := make(map[string]CachePolicy, len(b.cachePolicies))
	for _, p := range b.cachePolicies {
		current[p.PoolID] = p
	}
	for _, pass := range passes {
		if now, ok := current[pass.policy.PoolID]; !ok || !reflect.DeepEqual(now, pass.policy) {
			pass.stale = true
		}
	}
}

// resolveGeneration asks the daemon what the pool's image is here now. It is
// asked with starts and pulls held, so the answer is what the next runner gets.
func (b *DockerBackend) resolveGeneration(ctx context.Context, pass *cachePass) {
	if pass.policy.Image == "" {
		return
	}
	ref, _, err := b.api.ImageIdentity(ctx, pass.policy.Image)
	if err != nil || ref == "" {
		return
	}
	pass.image = ref
	spec := pass.spec
	spec.Image = ref
	if dir, err := toolCacheDir(spec, b.sharedDir); err == nil && dir != "" {
		pass.generation = filepath.Base(dir)
	}
}

// budgetServices gives each pool's cache service the room its packages and
// tools leave. It comes after the deletion, so that bytes the daemon would not
// give up are not promised to the service as well. Even while jobs hold the
// packages and tools, their size reduces what the service may retain: it
// supports live eviction; package files do not.
func (b *DockerBackend) budgetServices(passes []*cachePass) {
	unlock := b.lockCachePeers()
	defer unlock()
	b.markStale(passes)
	for _, pass := range passes {
		st := &pass.st
		if pass.stale || pass.settled || st.MeasuredAt.IsZero() || !pass.measurable {
			continue
		}
		limit := st.SizeLimit
		if limit <= 0 {
			limit = defaultCacheServiceBytes
		} else {
			limit = max(0, limit-st.PackageBytes-st.ToolsBytes)
		}
		if err := b.cacheServiceOwner(pass.spec).applyStorageBudget(pass.spec, pass.serviceDir, limit, st.ServiceBytes); err != nil {
			st.Deferred, pass.budgetFailed = "Cache service budget could not be updated", true
		}
	}
}

// evictedPrefix begins the name of an entry that has been evicted and not yet
// deleted. Runner starts wait on the gate an eviction holds, and an entry can
// be hundreds of thousands of files, so it is renamed under the gate and
// deleted once the gate is released. The name is what a later pass finishes
// from when the agent stopped in between.
const evictedPrefix = ".zoomies-evicted-"

// inUse says whether a container that has not finished uses the pool's cache,
// and which of its tool generations may be in use.
//
// Packages are one folder every runner of the pool shares, so nothing in it can
// be told apart from what a job is reading. A tool generation belongs to one
// runner image and is mounted by its own path, so one that no container has
// mounted has no reader, however busy the pool is.
func (pass *cachePass) inUse(inventory []ContainerSummary) (used bool, held func(generation string) bool) {
	mounted := map[string]bool{}
	unmatched := false
	for _, c := range inventory {
		if phase := phaseFromState(c.State); phase == PhaseExited || phase == PhaseFailed || phase == PhaseGone {
			continue
		}
		ours := c.Labels[LabelPoolID] == pass.policy.PoolID
		used = used || ours || c.Labels[LabelCacheVolume] == pass.packageDir
		matched := false
		for _, mount := range c.Mounts {
			// A mount of a folder above the cache is not a use of it. Zoomies' own
			// container mounts the whole shared folder, and counting that left a
			// containerised host never idle.
			if _, ok := pathWithin(pass.packageDir, mount.Source); ok {
				used = true
			}
			if rest, ok := pathWithin(pass.toolsDir, mount.Source); ok {
				used = true
				if generation, _, _ := strings.Cut(rest, string(filepath.Separator)); generation != "" {
					mounted[generation], matched = true, true
				} else {
					unmatched = true
				}
			}
		}
		// Not every daemon lists a mount by the path it was asked for. A
		// container that was given a tool cache, and whose generation is not
		// recognised, may be using any of them.
		if ours && !matched && (c.Labels[LabelToolFarm] != "" || c.Labels[LabelRole] == roleToolFill) {
			unmatched = true
		}
	}
	return used, func(generation string) bool { return unmatched || mounted[generation] }
}

// pathWithin reports whether path is dir or below it, and the rest of it.
func pathWithin(dir, path string) (rest string, ok bool) {
	if dir == "" || path == "" {
		return "", false
	}
	dir, path = filepath.Clean(dir), filepath.Clean(path)
	if path == dir {
		return "", true
	}
	return strings.CutPrefix(path, dir+string(filepath.Separator))
}

// deleteEvicted deletes what the passes moved aside, holding no gate.
//
// Jobs and tool fills write as the runner's account and the agent is usually
// another, unprivileged one, which may not delete inside a folder it does not
// own. What it is refused is left to the daemon.
func (b *DockerBackend) deleteEvicted(ctx context.Context, passes []*cachePass) {
	// The agent's reconciliation waits for this, so one budget covers every
	// pool. What is cut short is partly deleted, and the next pass goes on.
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	for _, pass := range passes {
		refused := map[string][]cacheDiskEntry{}
		for _, e := range pass.evicted {
			err := ctx.Err()
			if err == nil {
				err = b.removeEntry(e.root, e.name)
			}
			if errors.Is(err, fs.ErrPermission) {
				refused[e.kind] = append(refused[e.kind], e)
			} else if err != nil {
				b.keptEvicted(pass, e, err)
			}
		}
		for kind, entries := range refused {
			dir := pass.packageDir
			if kind == "tools" {
				dir = pass.toolsDir
			}
			err := b.removeAsDaemon(ctx, pass.image, dir, entries)
			for _, e := range entries {
				// What is on the disk decides, not how the helper says it ended.
				if _, statErr := e.root.Lstat(e.name); !errors.Is(statErr, fs.ErrNotExist) {
					b.keptEvicted(pass, e, errors.Join(err, statErr))
				}
			}
		}
	}
}

// keptEvicted puts an entry that could not be deleted back into the figures:
// its bytes are still on the disk.
func (b *DockerBackend) keptEvicted(pass *cachePass, e cacheDiskEntry, err error) {
	b.log.Warn("could not delete an evicted cache entry; will retry", "pool", pass.policy.PoolID, "kind", e.kind, "entry", e.name, "error", err)
	pass.st.add(e.kind, e.size)
	pass.st.Deferred = "Evicted cache entries are still being deleted; if this stays, the agent's log on this host says why"
}

func (s *CacheStorage) add(kind string, n int64) {
	if kind == "package" {
		s.PackageBytes += n
	} else {
		s.ToolsBytes += n
	}
}

func (s *CacheStorage) overLimit() bool {
	return s.SizeLimit > 0 && s.PackageBytes+s.ToolsBytes+s.ServiceBytes > s.SizeLimit
}

// cachePathsOverlap is pathsOverlap for two cache folders as the disk has
// them, not as they are spelt. A link above a cache directory is followed, so
// a package cache whose source reaches the tool or service folder through one
// is the same folder under another name: compared as written the two never
// overlap, and maintenance would evict the service's own index as package
// entries.
func cachePathsOverlap(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return pathsOverlap(a, b) || pathsOverlap(canonicalCachePath(a), canonicalCachePath(b))
}

// canonicalCachePath resolves the links in a path as far as the path exists,
// and keeps what does not exist yet as it is written. A path that cannot be
// resolved is returned as given: the comparison as written was made already.
func canonicalCachePath(path string) string {
	path = filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	} else if !errors.Is(err, fs.ErrNotExist) {
		return path
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(canonicalCachePath(parent), filepath.Base(path))
}

func pathsOverlap(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a, b = filepath.Clean(a), filepath.Clean(b)
	return a == b || strings.HasPrefix(a, b+string(filepath.Separator)) || strings.HasPrefix(b, a+string(filepath.Separator))
}

type cacheDiskEntry struct {
	root        *os.Root
	name, kind  string
	size, mtime int64
}

// errCacheRootIsALink is a cache directory that is itself a symbolic link, or
// something that is not a folder at all.
var errCacheRootIsALink = errors.New("the cache directory is a symbolic link or an unsupported filesystem entry")

// cacheRootRefusal is the line an operator reads when a cache could not be
// opened, saying what to change where there is something to change.
func cacheRootRefusal(err error) string {
	if errors.Is(err, errCacheRootIsALink) {
		return "Cache directory is a symbolic link; point the cache at the folder it leads to"
	}
	return "Cache directory could not be safely read"
}

// OpenRoot pins the directory during eviction and contains nested symlinks.
//
// The pool's own directory may not be a link: it is the one name here that
// work on the host could have a hand in, and following it would evict from
// data the pool's configured path does not own. A link above it is the
// operator's own (a data directory kept on another disk, or /var on macOS), so
// it is followed. Refusing those too left every size limit on such a host
// unenforced, with nothing but a line in the log to say so.
func openCacheRoot(dir string) (*os.Root, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return nil, err
	}
	if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return nil, errCacheRootIsALink
	}
	// Windows can expand short names and restore drive/component casing even
	// when no link exists, and cannot resolve every path it can open. Inspect
	// the components themselves, and resolve only where one of them is a link.
	linked := false
	for component := filepath.Dir(abs); ; component = filepath.Dir(component) {
		info, err := os.Lstat(component)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeIrregular != 0 {
			return nil, errCacheRootIsALink
		}
		linked = linked || info.Mode()&os.ModeSymlink != 0
		if filepath.Dir(component) == component {
			break
		}
	}
	if linked {
		parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
		if err != nil {
			return nil, err
		}
		abs = filepath.Join(parent, filepath.Base(abs))
	}
	before, err := os.Lstat(abs)
	if err != nil {
		return nil, err
	}
	if before.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return nil, errCacheRootIsALink
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, err
	}
	after, err := root.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		_ = root.Close()
		return nil, fmt.Errorf("cache root changed during inspection")
	}
	return root, nil
}

// weigh adds one file or folder of a walk to the entry it belongs to.
//
// A job writing to the cache deletes its temporary files as it goes. One that
// went between the listing and the look at it weighs nothing; it is not a tree
// that could not be measured, which is what failing the walk made of it: the
// pool's size read as unknown and its limit went unenforced, on exactly the
// hosts busy enough to need it.
//
// A folder a job made private is the same: the agent cannot see into it, so it
// weighs what can be seen, which is less than it holds. One of them must not
// switch the pool's limit off, by accident or otherwise.
func (e *cacheDiskEntry) weigh(d fs.DirEntry, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if errors.Is(err, fs.ErrPermission) && d != nil && d.IsDir() {
		return fs.SkipDir
	}
	if err != nil {
		return err
	}
	fi, err := d.Info()
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return nil
	}
	if err != nil {
		return err
	}
	if !d.IsDir() {
		e.size += fi.Size()
	}
	e.mtime = max(e.mtime, fi.ModTime().UnixNano())
	return nil
}

func readCacheEntries(ctx context.Context, root *os.Root, kind string) ([]cacheDiskEntry, error) {
	names, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	var out []cacheDiskEntry
	for _, name := range names {
		e := cacheDiskEntry{root: root, name: name.Name(), kind: kind}
		err := fs.WalkDir(root.FS(), name.Name(), func(_ string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return e.weigh(d, err)
		})
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

func measuredCacheTree(ctx context.Context, dir string) (int64, error) {
	if dir == "" {
		return 0, nil
	}
	root, err := openCacheRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer root.Close()
	entries, err := readCacheEntries(ctx, root, "")
	var total int64
	for _, e := range entries {
		total += e.size
	}
	return total, err
}

// applyStorageBudget takes the service folder's size as the pass measured it,
// rather than walking it again while every backend's gate is held.
func (c *cacheServices) applyStorageBudget(spec Spec, dir string, remaining, physical int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	configured := spec.Cache.SizeLimit
	if configured <= 0 {
		configured = defaultCacheServiceBytes
	}
	budget := c.budgetLocked(spec.PoolID, configured)
	identity, err := cacheIdentity(spec)
	if err != nil {
		return err
	}
	owned := c.services[identity]
	if owned == nil && dir != "" {
		// Learn old entries after an agent restart without needing a new runner
		// or opening a listener. Do not create directories merely to measure them.
		root, err := openCacheRoot(dir)
		if errors.Is(err, fs.ErrNotExist) {
			budget.SetMaxBytes(remaining)
			return nil
		}
		if err != nil {
			return err
		}
		_ = root.Close()
		svc, err := cacheservice.New(cacheservice.Options{Dir: dir, Budget: budget, Log: c.log})
		if err != nil {
			return err
		}
		owned = &ownedCacheService{svc: svc, poolID: spec.PoolID}
		c.services[identity] = owned
	}
	if owned != nil {
		st := owned.svc.Stats()
		// Index files cost disk too. Leave room for the metadata already present;
		// subsequent passes remeasure it alongside pending uploads.
		remaining = max(0, remaining-max(0, physical-st.StoredBytes))
	}
	budget.SetMaxBytes(remaining)
	return nil
}

func (b *DockerBackend) cacheBackend() *DockerBackend { return b }

func (b *DockerBackend) cacheBackendPeers() []*DockerBackend {
	if len(b.cachePeers) == 0 {
		return []*DockerBackend{b}
	}
	return b.cachePeers
}

// Every backend takes the gates in the registry's stable order, including a
// backend whose current pool list is empty but whose old jobs can still run.
func (b *DockerBackend) lockCachePeers() func() {
	peers := b.cacheBackendPeers()
	for _, peer := range peers {
		peer.cacheGate.Lock()
	}
	return func() {
		for i := len(peers) - 1; i >= 0; i-- {
			peers[i].cacheGate.Unlock()
		}
	}
}

// A pool switched between daemons still has one service over its shared
// folder. Reuse its owner rather than reopening its index and sweeping a
// live upload as an abandoned reservation. Caller holds all cache gates.
func (b *DockerBackend) cacheServiceOwner(spec Spec) *cacheServices {
	identity, err := cacheIdentity(spec)
	if err != nil {
		return b.cacheSvcs
	}
	for _, peer := range b.cacheBackendPeers() {
		if peer.sharedDir != b.sharedDir || peer.cacheSvcs == nil {
			continue
		}
		c := peer.cacheSvcs
		c.mu.Lock()
		_, found := c.services[identity]
		c.mu.Unlock()
		if found {
			return c
		}
	}
	return b.cacheSvcs
}

func (b *DockerBackend) cacheServiceURL(ctx context.Context, spec Spec, network string) string {
	unlock := b.lockCachePeers()
	defer unlock()
	return b.cacheServiceOwner(spec).urlForGateway(ctx, spec, network, b.cacheSvcs.gateway)
}
