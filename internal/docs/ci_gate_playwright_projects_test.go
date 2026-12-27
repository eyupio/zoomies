package docs

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The Playwright config declares its projects and CI chooses which of them to
// run, in two places that nothing connected. The `transfer` and
// `transfer-mobile` projects were excluded from the two groups that run the
// ordinary specs, by the config's own testIgnore, and were never added to the
// third, so the spec behind them ran in no job. It passes; it simply was not
// asked. This compares the two lists so a project that nobody runs is a failed
// test instead of a silence.
func TestCIRunsEveryPlaywrightProject(t *testing.T) {
	config, err := os.ReadFile("../../web/playwright.config.ts")
	if err != nil {
		t.Fatalf("reading playwright.config.ts: %v", err)
	}
	projects := between(string(config), "projects: [", "webServer:")
	declared := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s{6}name:\s*'([a-z0-9-]+)'`).FindAllStringSubmatch(projects, -1) {
		declared[m[1]] = true
	}
	if len(declared) < 5 {
		t.Fatalf("found %d Playwright projects in the config; the test is not reading it as it was written (%v)", len(declared), keys(declared))
	}

	ci, err := os.ReadFile("../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatalf("reading ci.yml: %v", err)
	}
	body := string(ci)
	run := map[string]bool{}
	// The two groups that run one project each, by name, from the matrix.
	if m := regexp.MustCompile(`projects: \[([a-z, -]+)\]`).FindStringSubmatch(body); m != nil {
		for _, name := range strings.Split(m[1], ",") {
			if name = strings.TrimSpace(name); name != "other" {
				run[name] = true
			}
		}
	}
	// The others, which list their projects as flags.
	for _, m := range regexp.MustCompile(`--project=([a-z0-9-]+)`).FindAllStringSubmatch(body, -1) {
		run[m[1]] = true
	}

	var neverRun, unknown []string
	for name := range declared {
		if !run[name] {
			neverRun = append(neverRun, name)
		}
	}
	for name := range run {
		if !declared[name] {
			unknown = append(unknown, name)
		}
	}
	sort.Strings(neverRun)
	sort.Strings(unknown)
	if len(neverRun) > 0 {
		t.Errorf("these Playwright projects are declared in web/playwright.config.ts and run by no CI job; add each to a group's flags in ci.yml, such as `other`:\n  %s",
			strings.Join(neverRun, "\n  "))
	}
	if len(unknown) > 0 {
		t.Errorf("ci.yml runs Playwright projects the config does not declare, which would fail the job:\n  %s", strings.Join(unknown, "\n  "))
	}
}

// A leg asked for shard 2/3 runs a third of its project and says nothing about
// the other two, so a list that lost one would run two thirds of the suite and
// stay green.
func TestThePlaywrightShardsAddUpToTheWholeSuite(t *testing.T) {
	ci := workflowFiles(t)["ci.yml"]
	m := regexp.MustCompile(`(?m)^        shard: \[([0-9/, ]+)\]$`).FindStringSubmatch(ci)
	if m == nil {
		t.Fatal("ci.yml has no shard list for the Playwright matrix that this test can read")
	}
	shards := strings.Split(m[1], ", ")
	for i, got := range shards {
		if want := fmt.Sprintf("%d/%d", i+1, len(shards)); got != want {
			t.Errorf("shard %d is %s, want %s: some of the suite runs twice or not at all", i+1, got, want)
		}
	}
	if !strings.Contains(ci, `$flags --shard="$SHARD"`) {
		t.Error("the Playwright legs are not handed their shard, so each runs its whole project")
	}
}

// A group is a leg in the matrix and a case in the script. A case with no leg
// runs nowhere, and its projects still look as if CI ran them.
func TestEveryPlaywrightGroupHasALeg(t *testing.T) {
	ci := workflowFiles(t)["ci.yml"]
	legs, groups := map[string]bool{}, map[string]bool{}
	for _, m := range regexp.MustCompile(`- \{ projects: ([a-z-]+), shard: 1/1 \}`).FindAllStringSubmatch(ci, -1) {
		legs[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`(?m)^\s+([a-z-]+)\) flags="--project=[a-z]`).FindAllStringSubmatch(ci, -1) {
		groups[m[1]] = true
	}
	if len(groups) == 0 || strings.Join(keys(legs), " ") != strings.Join(keys(groups), " ") {
		t.Errorf("the Playwright matrix has legs %v and its script has groups %v; they have to be the same", keys(legs), keys(groups))
	}
}

// between returns the text from the first start to the next end after it.
func between(text, start, end string) string {
	i := strings.Index(text, start)
	if i < 0 {
		return ""
	}
	rest := text[i+len(start):]
	if j := strings.Index(rest, end); j >= 0 {
		return rest[:j]
	}
	return rest
}

func keys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
