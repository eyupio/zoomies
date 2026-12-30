package docs

import (
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// GitHub can evict a layer while its cache still lists it, and BuildKit fails a
// build that then asks for that layer rather than building it again. That left
// main red on two days running with nothing wrong in either commit, once in the
// first build and once in a later step that read the cache for layers the job
// had already built. So one step reads the cache, its failure is not the job's,
// and the step after it builds the same image without one.
func TestALayerMissingFromTheCacheDoesNotFailARunnerImage(t *testing.T) {
	var wf struct {
		Jobs map[string]struct {
			Steps []struct {
				ID              string            `yaml:"id"`
				Name            string            `yaml:"name"`
				If              string            `yaml:"if"`
				Uses            string            `yaml:"uses"`
				ContinueOnError any               `yaml:"continue-on-error"` // a bool or an expression
				With            map[string]string `yaml:"with"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(workflowFiles(t)["ci.yml"]), &wf); err != nil {
		t.Fatal(err)
	}
	builds := wf.Jobs["runner-images"].Steps[:0:0]
	for _, s := range wf.Jobs["runner-images"].Steps {
		if strings.HasPrefix(s.Uses, "docker/build-push-action@") {
			builds = append(builds, s)
		}
	}
	if len(builds) < 3 {
		t.Fatalf("found %d image builds in ci.yml's runner-images job, want the cached one, the one without the cache and the rest", len(builds))
	}
	for _, s := range builds[1:] {
		if strings.Contains(s.With["cache-from"], "type=gha") {
			t.Errorf("%q reads the layer cache, so a layer GitHub has evicted fails the job; the first build already holds every layer it needs", s.Name+s.ID)
		}
	}

	cached, plain := builds[0], builds[1]
	if cached.With["cache-from"] == "" || cached.ContinueOnError != true {
		t.Error("the first build must be the one that reads the layer cache, and must continue on error, or a layer GitHub has evicted fails the job")
	}
	if want := "steps." + cached.ID + ".outcome == 'failure'"; cached.ID == "" || plain.If != want || plain.ContinueOnError != nil {
		t.Errorf("the second build must run on %q and fail the job when it fails, or nothing builds the image the cache could not", want)
	}
	var writes []string
	for _, s := range builds {
		if to := s.With["cache-to"]; strings.Contains(to, "type=gha") {
			writes = append(writes, to)
		}
	}
	if len(writes) != 1 || !strings.HasPrefix(writes[0], cached.With["cache-from"]+",") {
		t.Errorf("the job writes the layer caches %q and reads %q, want the one it reads written once, or every run builds from nothing", writes, cached.With["cache-from"])
	}
	delete(cached.With, "cache-from")
	for k, v := range cached.With {
		if plain.With[k] != v {
			t.Errorf("the build without the cache has %s %q, want the same as the cached one: %q", k, plain.With[k], v)
		}
	}
	// loading is what brings every layer into the builder for the later steps
	if cached.With["load"] != "true" || cached.With["target"] != "runner-docker" {
		t.Error("the first build must load runner-docker, the image that has every layer the others share, or the later builds have to make them again")
	}
}

// runner-full is two gigabytes of toolchains that change when the lock does. Its
// build reuses the layers of the image main last published, and that takes two
// things: the workflow has to read and write that cache, and no step may see the
// commit or the date, which are new on every build. A stage sees every argument
// declared in the stages it is built from, so all of them are read here.
func TestAPushThatChangesNoToolchainReusesThePublishedOnes(t *testing.T) {
	ci := workflowFiles(t)["ci.yml"]
	_, step, _ := strings.Cut(ci, "- id: runner-full\n")
	step, _, _ = strings.Cut(step, "\n\n")
	for _, want := range []string{
		"cache-from: type=registry,ref=${{ env.RUNNER_FULL_IMAGE }}:${{ matrix.tag }}-dev\n",
		"cache-to: ${{ env.PUBLISH == 'true' && 'type=inline' || '' }}\n",
	} {
		if !strings.Contains(step, want) {
			t.Errorf("ci.yml's runner-full build lacks %q, so every push to main uploads the toolchains again", strings.TrimSpace(want))
		}
	}

	parent, body := map[string]string{}, map[string]string{}
	stages := regexp.MustCompile(`(?m)^FROM (?:--\S+ )?(\S+) AS (\S+)$`)
	dockerfile := readDeployFile(t, "Dockerfile.runner")
	found := stages.FindAllStringSubmatchIndex(dockerfile, -1)
	for i, m := range found {
		end := len(dockerfile)
		if i+1 < len(found) {
			end = found[i+1][0]
		}
		name := dockerfile[m[4]:m[5]]
		parent[name], body[name] = dockerfile[m[2]:m[3]], dockerfile[m[1]:end]
	}
	stamp := regexp.MustCompile(`(?m)^ARG (VERSION|COMMIT|DATE)\b`)
	for _, target := range []string{"runner", "runner-docker", "runner-full"} {
		if body[target] == "" {
			t.Fatalf("deploy/Dockerfile.runner has no %s stage; this test needs to follow it", target)
		}
		chain := ""
		for stage := target; body[stage] != ""; stage = parent[stage] {
			chain = body[stage] + chain
		}
		at := stamp.FindStringIndex(chain)
		if at == nil {
			t.Errorf("%s is not stamped with its build", target)
		} else if strings.Contains(chain[at[0]:], "\nRUN ") {
			t.Errorf("a RUN step of %s comes after %q, so it is rebuilt and uploaded again on every push", target, chain[at[0]:at[1]])
		}
	}
}
