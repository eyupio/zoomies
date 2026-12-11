package backend

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eyupio/zoomies/internal/naming"
	"github.com/eyupio/zoomies/internal/store"
	"github.com/eyupio/zoomies/internal/updates"
	"github.com/eyupio/zoomies/internal/version"
)

const (
	DefaultImageHousekeepingAge  = 7 * 24 * time.Hour
	DefaultImageHousekeepingKeep = 2
)

// RunnerImageHousekeeper is an optional capability for a local Docker daemon.
type RunnerImageHousekeeper interface {
	SupportsRunnerImageHousekeeping() bool
	HousekeepRunnerImages(ctx context.Context, protect []string) (int, error)
}

func (b *DockerBackend) SupportsRunnerImageHousekeeping() bool {
	return b.Kind() == store.BackendDocker && b.api.SocketPath() != ""
}

// HousekeepRunnerImages is shared by scheduled and remotely requested work.
// The daemon must be local and the repository scope is fixed on the agent.
func (b *DockerBackend) HousekeepRunnerImages(ctx context.Context, protect []string) (int, error) {
	if !b.SupportsRunnerImageHousekeeping() || len(protect) == 0 {
		return 0, fmt.Errorf("image housekeeping needs local Docker and confirmed pool images")
	}
	if !b.cacheGate.TryLock() {
		return 0, fmt.Errorf("the runtime is preparing a runner or its cache")
	}
	defer b.cacheGate.Unlock()
	if b.cacheBusy != 0 {
		return 0, fmt.Errorf("the runtime is preparing a runner or its cache")
	}

	protect = append(slices.Clone(protect), b.dind)
	b.images.mu.Lock()
	for digest, at := range b.images.handed {
		if time.Since(at) < imageHandoff {
			protect = append(protect, digest)
		}
	}
	b.images.mu.Unlock()
	cutoff := time.Now().Add(-DefaultImageHousekeepingAge)
	removed := 0
	var failures []error
	for _, repo := range []string{naming.RunnerImageRepo, naming.RunnerDockerImageRepo, naming.RunnerFullImageRepo} {
		if ctx.Err() != nil {
			return removed, errors.Join(append(failures, ctx.Err())...)
		}
		results, err := b.api.HousekeepImages(ctx, ImageHousekeepingOptions{
			Repository: repo, Before: cutoff, Keep: DefaultImageHousekeepingKeep, Protect: protect, Apply: true,
		})
		for _, result := range results {
			if result.Action == "removed" {
				removed++
				b.log.Info("removed an old runner release image", "image", result.Reference, "id", result.ID)
			}
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", repo, err))
		}
	}
	return removed, errors.Join(failures...)
}

// ImageHousekeepingOptions describes an operator's local image retention policy.
type ImageHousekeepingOptions struct {
	Repository string
	Before     time.Time
	Keep       int
	Protect    []string
	Apply      bool
}

// ImageHousekeepingResult reports the outcome for one image ID.
type ImageHousekeepingResult struct {
	Reference string
	ID        string
	Action    string
}

// HousekeepImages previews or applies retention for one repository on Docker.
// The agent's reconciliation loop uses its own superseded image sweep.
func (c *APIClient) HousekeepImages(ctx context.Context, opts ImageHousekeepingOptions) ([]ImageHousekeepingResult, error) {
	if !naming.IsImageReference(opts.Repository) || strings.Contains(opts.Repository, "@") ||
		strings.LastIndex(opts.Repository, ":") > strings.LastIndex(opts.Repository, "/") {
		return nil, fmt.Errorf("name one Docker image repository without a tag or digest")
	}
	if opts.Keep < 2 || opts.Before.IsZero() || !opts.Before.Before(time.Now()) {
		return nil, fmt.Errorf("keep at least two releases and set an age cutoff in the past")
	}
	engine, err := c.Version(ctx)
	if err != nil {
		return nil, fmt.Errorf("checking the Docker engine: %w", err)
	}
	isDocker := false
	for _, component := range engine.Components {
		if component.Name == "Engine" {
			isDocker = true
			break
		}
	}
	if !isDocker {
		return nil, fmt.Errorf("image housekeeping requires Docker Engine")
	}
	images, err := c.ImageList(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("listing Docker images: %w", err)
	}
	candidates := oldReleaseImages(images, opts)
	if len(candidates) == 0 {
		return nil, nil
	}
	containers, err := c.ContainerList(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("checking Docker containers: %w", err)
	}
	inUse := make(map[string]bool, len(containers))
	for _, container := range containers {
		if !validImageID(container.ImageID) {
			return nil, fmt.Errorf("the Docker daemon reported no valid image ID for container %q", container.ID)
		}
		inUse[container.ImageID] = true
		inUse[canonicalImageRef(container.Image)] = true
	}

	var results []ImageHousekeepingResult
	var failures []error
	for _, image := range candidates {
		if err := ctx.Err(); err != nil {
			return results, errors.Join(append(failures, err)...)
		}
		if inUse[image.ID] || inUse[canonicalImageRef(image.RepoTags[0])] || slices.ContainsFunc(image.RepoDigests, func(digest string) bool {
			return inUse[canonicalImageRef(digest)]
		}) {
			continue
		}
		result := ImageHousekeepingResult{Reference: image.RepoTags[0], ID: image.ID, Action: "would remove"}
		if opts.Apply {
			unchanged, err := c.sameImageReferences(ctx, image)
			if err == nil && unchanged {
				err = c.ImageRemove(ctx, image.ID)
			}
			switch {
			case err == nil && unchanged:
				result.Action = "removed"
			case err == nil:
				result.Action = "skipped (references changed)"
			case StatusCode(err) == http.StatusConflict:
				result.Action = "skipped (in use or referenced)"
			case StatusCode(err) == http.StatusNotFound:
				result.Action = "already absent"
			default:
				result.Action = "failed"
				failures = append(failures, fmt.Errorf("removing %s: %w", result.Reference, err))
			}
		}
		results = append(results, result)
	}
	return results, errors.Join(failures...)
}

// Check again by ID before deleting. A concurrent pull or tag change could
// otherwise turn an old release into an image another service expects to keep.
func (c *APIClient) sameImageReferences(ctx context.Context, image ImageSummary) (bool, error) {
	var current struct {
		ID          string   `json:"Id"`
		RepoTags    []string `json:"RepoTags"`
		RepoDigests []string `json:"RepoDigests"`
	}
	if err := c.do(ctx, http.MethodGet, "/images/"+image.ID+"/json", nil, nil, &current); err != nil {
		return false, err
	}
	slices.Sort(current.RepoDigests)
	digests := slices.Clone(image.RepoDigests)
	slices.Sort(digests)
	return current.ID == image.ID && slices.Equal(current.RepoTags, image.RepoTags) && slices.Equal(current.RepoDigests, digests), nil
}

type releaseImage struct {
	tag string
	id  string
}

func oldReleaseImages(images []ImageSummary, opts ImageHousekeepingOptions) []ImageSummary {
	repo := canonicalRepository(opts.Repository)
	tracks := map[string][]releaseImage{}
	protected := map[string]bool{}
	for _, img := range images {
		for _, ref := range img.RepoTags {
			name, tag := splitImageRef(ref)
			if canonicalRepository(name) != repo {
				continue
			}
			track, release, ok := imageRelease(tag)
			if ok {
				tracks[track] = append(tracks[track], releaseImage{tag: release, id: img.ID})
			}
		}
	}
	for _, track := range tracks {
		slices.SortStableFunc(track, func(a, b releaseImage) int {
			switch version.CompareBuilds(a.tag, b.tag) {
			case version.SkewAhead:
				return -1
			case version.SkewBehind:
				return 1
			default:
				return 0
			}
		})
		// A rebuilt release can have several IDs. Protect all copies of the
		// retained releases, including those that also carry a moving tag.
		kept, prior := 0, ""
		for _, image := range track {
			if image.tag != prior {
				kept++
				prior = image.tag
			}
			if kept > opts.Keep {
				break
			}
			protected[image.id] = true
		}
	}
	var idPrefixes []string
	for _, ref := range opts.Protect {
		protected[canonicalImageRef(ref)] = true
		// docker images prints an ID shortened and without its sha256: prefix,
		// which read as a repository name would protect nothing.
		if id := strings.TrimPrefix(ref, "sha256:"); id != "" && len(id) <= 64 && strings.Trim(id, "0123456789abcdef") == "" {
			idPrefixes = append(idPrefixes, "sha256:"+id)
		}
	}
	var candidates []ImageSummary
	for _, img := range images {
		if protected[img.ID] || slices.ContainsFunc(idPrefixes, func(p string) bool { return strings.HasPrefix(img.ID, p) }) || !validImageID(img.ID) || img.Created <= 0 ||
			!time.Unix(img.Created, 0).Before(opts.Before) || len(img.RepoTags) != 1 ||
			!onlyRepositoryDigests(img, repo) {
			continue
		}
		name, tag := splitImageRef(img.RepoTags[0])
		if _, _, ok := imageRelease(tag); canonicalRepository(name) != repo || !ok ||
			protected[canonicalImageRef(img.RepoTags[0])] || slices.ContainsFunc(img.RepoDigests, func(digest string) bool {
			_, id, _ := strings.Cut(digest, "@")
			return protected[canonicalImageRef(digest)] || protected[id]
		}) {
			continue
		}
		candidates = append(candidates, img)
	}
	slices.SortFunc(candidates, func(a, b ImageSummary) int { return strings.Compare(a.RepoTags[0], b.RepoTags[0]) })
	return candidates
}

// imageRelease understands the release and variant tags the registry publishes.
func imageRelease(tag string) (track, release string, ok bool) {
	if i := strings.LastIndex(tag, "-v"); i >= 0 {
		track, tag = tag[:i], tag[i+1:]
	}
	if !updates.ValidTag(tag) {
		return "", "", false
	}
	for _, part := range strings.Split(tag[1:], ".") {
		number, err := strconv.Atoi(part)
		if err != nil || strconv.Itoa(number) != part {
			return "", "", false
		}
	}
	return track, tag, true
}

func onlyRepositoryDigests(img ImageSummary, repo string) bool {
	return len(img.RepoDigests) > 0 && !slices.ContainsFunc(img.RepoDigests, func(ref string) bool {
		name, digest, ok := strings.Cut(ref, "@")
		return !ok || canonicalRepository(name) != repo || !validImageID(digest)
	})
}

func canonicalImageRef(ref string) string {
	if name, digest, ok := strings.Cut(ref, "@"); ok {
		// Docker stores repository digests without the optional tag.
		name, _ = splitImageRef(name)
		return canonicalRepository(name) + "@" + digest
	}
	name, tag := splitImageRef(ref)
	return canonicalRepository(name) + ":" + tag
}

func validImageID(id string) bool {
	digest, ok := strings.CutPrefix(id, "sha256:")
	if !ok || len(digest) != 64 {
		return false
	}
	var decoded [32]byte
	_, err := hex.Decode(decoded[:], []byte(digest))
	return err == nil
}
