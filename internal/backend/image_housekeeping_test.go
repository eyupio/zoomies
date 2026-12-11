package backend

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestHousekeepingPreviewsAndRemovesOnlyEligibleDockerReleaseImages(t *testing.T) {
	now := time.Now()
	ref := func(tag string) string { return runnerRepo + ":" + tag }
	image := func(id int, tag string) ImageSummary {
		return ImageSummary{
			ID:          fmt.Sprintf("sha256:%064x", id),
			Created:     now.Add(-30 * 24 * time.Hour).Unix(),
			RepoTags:    []string{ref(tag)},
			RepoDigests: []string{fmt.Sprintf("%s@sha256:%064x", runnerRepo, id+100)},
		}
	}
	eligible := image(1, "v1.2.0")
	stopped := image(2, "v1.2.1")
	pinned := image(3, "v1.2.2")
	taggedPin := image(16, "v1.2.10")
	moving := image(4, "v1.2.3")
	moving.RepoTags = append(moving.RepoTags, ref("latest"))
	changed := image(5, "v1.2.4")
	raced := image(6, "v1.2.5")
	recent := image(7, "v1.2.6")
	recent.Created = now.Add(-time.Hour).Unix()
	unrelated := image(8, "v1.2.7")
	unrelated.RepoTags[0] = "ghcr.io/another/runner:v1.2.7"
	local := image(9, "v1.2.8")
	local.RepoDigests = nil
	rollback := image(10, "v1.9.0")
	current := image(11, "v1.10.0")
	// The only copy of a platform release survives newer default images.
	variant := image(12, "ubuntu-2404-v1.1.0")
	variantOld := image(13, "ubuntu-2604-v1.1.0")
	variantRollback := image(14, "ubuntu-2604-v1.2.0")
	variantCurrent := image(15, "ubuntu-2604-v1.3.0")
	images := []ImageSummary{local, rollback, current, eligible, stopped, pinned, taggedPin, moving, changed, raced, recent, unrelated, variant, variantOld, variantRollback, variantCurrent}
	var deletions []string
	f := newFakeEngine(t, map[string]http.HandlerFunc{
		"GET " + v + "/version": func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, map[string]any{"Components": []map[string]string{{"Name": "Engine"}}})
		},
		"GET " + v + "/images/json": func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, images)
		},
		"GET " + v + "/containers/json": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("all") != "1" {
				t.Error("housekeeping must also inspect stopped containers")
			}
			writeJSON(w, http.StatusOK, []ContainerSummary{{ID: "stopped", ImageID: stopped.ID, State: "exited"}})
		},
		"GET " + v + "/images/{id}/json": func(w http.ResponseWriter, r *http.Request) {
			i := slices.IndexFunc(images, func(img ImageSummary) bool { return img.ID == r.PathValue("id") })
			img := images[i]
			if img.ID == changed.ID {
				img.RepoTags = []string{ref("latest")}
			}
			writeJSON(w, http.StatusOK, img)
		},
		"DELETE " + v + "/images/{id}": func(w http.ResponseWriter, r *http.Request) {
			if q := r.URL.Query(); q.Get("noprune") != "true" || q.Has("force") {
				t.Errorf("unsafe image delete parameters %v", q)
			}
			deletions = append(deletions, r.PathValue("id"))
			if r.PathValue("id") == raced.ID {
				writeJSON(w, http.StatusConflict, map[string]string{"message": "the image is in use"})
				return
			}
			writeJSON(w, http.StatusOK, nil)
		},
	})
	b := dockerBackendFor(t, f, DockerOptions{})
	ctx := context.Background()
	opts := ImageHousekeepingOptions{Repository: runnerRepo, Keep: 2, Before: now.Add(-7 * 24 * time.Hour), Protect: []string{pinned.RepoDigests[0], strings.Replace(taggedPin.RepoDigests[0], "@", ":retired@", 1)}}
	preview, err := b.api.HousekeepImages(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	wantTags := []string{variantOld.RepoTags[0], eligible.RepoTags[0], changed.RepoTags[0], raced.RepoTags[0]}
	var tags []string
	for _, result := range preview {
		tags = append(tags, result.Reference)
		if result.Action != "would remove" {
			t.Errorf("preview action = %q", result.Action)
		}
	}
	if !slices.Equal(tags, wantTags) || len(deletions) != 0 {
		t.Fatalf("preview = %v, want %v, delete requests = %v", tags, wantTags, deletions)
	}

	opts.Apply = true
	results, err := b.api.HousekeepImages(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	want := []ImageHousekeepingResult{
		{Reference: wantTags[0], ID: variantOld.ID, Action: "removed"},
		{Reference: wantTags[1], ID: eligible.ID, Action: "removed"},
		{Reference: wantTags[2], ID: changed.ID, Action: "skipped (references changed)"},
		{Reference: wantTags[3], ID: raced.ID, Action: "skipped (in use or referenced)"},
	}
	if !slices.Equal(results, want) || !slices.Equal(deletions, []string{variantOld.ID, eligible.ID, raced.ID}) {
		t.Fatalf("apply = %v, want %v, delete requests = %v", results, want, deletions)
	}
}

func TestHousekeepingRefusesACompatibilityDaemonBeforeListingImages(t *testing.T) {
	f := newFakeEngine(t, map[string]http.HandlerFunc{
		"GET " + v + "/version": func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, map[string]any{"Components": []map[string]string{{"Name": "Podman Engine"}}})
		},
	})
	b := dockerBackendFor(t, f, DockerOptions{})
	f.seen = nil
	_, err := b.api.HousekeepImages(context.Background(), ImageHousekeepingOptions{
		Repository: runnerRepo, Before: time.Now().Add(-time.Hour), Keep: 2, Apply: true,
	})
	if err == nil || len(f.seen) != 1 {
		t.Fatalf("daemon response = %v, requests = %v", err, f.seen)
	}
}

// docker images prints a short ID with no sha256: prefix, which is what an
// operator copies into --protect. Read as a repository name it protected
// nothing, and --apply removed the image the operator had asked to keep.
func TestHousekeepingProtectsAnImageNamedByItsShortOrBareID(t *testing.T) {
	now := time.Now()
	image := func(id int, tag string) ImageSummary {
		return ImageSummary{
			ID:          fmt.Sprintf("sha256:%064x", id),
			Created:     now.Add(-30 * 24 * time.Hour).Unix(),
			RepoTags:    []string{runnerRepo + ":" + tag},
			RepoDigests: []string{fmt.Sprintf("%s@sha256:%064x", runnerRepo, id+100)},
		}
	}
	short := image(0, "v1.0.0")
	short.ID = fmt.Sprintf("sha256:abc123456789%052x", 0)
	bare := image(0xdef, "v1.1.0")
	eligible := image(1, "v1.2.0")
	images := []ImageSummary{short, bare, eligible, image(2, "v1.8.0"), image(3, "v1.9.0")}
	got := oldReleaseImages(images, ImageHousekeepingOptions{
		Repository: runnerRepo, Keep: 2, Before: now.Add(-7 * 24 * time.Hour),
		Protect: []string{strings.TrimPrefix(short.ID, "sha256:")[:12], strings.TrimPrefix(bare.ID, "sha256:")},
	})
	if len(got) != 1 || got[0].ID != eligible.ID {
		t.Fatalf("candidates = %v, want only %s", got, eligible.RepoTags[0])
	}
}
