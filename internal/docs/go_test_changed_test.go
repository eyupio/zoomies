package docs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A pull request's shards run go-test-changed.sh, which lets Go replay a pass
// for a package nothing has changed for. Getting that wrong is not slow, it is a
// green check on a broken change, so each way a pass can go stale is tried: an
// edit that keeps a file's size, and a script a test runs, which Go cannot see.
func TestAPullRequestReplaysAPassOnlyWhileNothingTheTestReadsHasChanged(t *testing.T) {
	script, err := filepath.Abs("../../.github/scripts/go-test-changed.sh")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	reads := func(pkg string) string {
		return "package " + pkg + "\nimport (\"os\"; \"testing\")\nfunc TestIt(t *testing.T) {\n" +
			"b, err := os.ReadFile(\"testdata/in.txt\")\nif err != nil || string(b) != \"good\" { t.Fatal(string(b), err) }\n}\n"
	}
	write("go.mod", "module example.com/m\n\ngo 1.27\n")
	write("reads/a_test.go", reads("reads"))
	write("runs/a_test.go", "package runs\nimport (\"os/exec\"; \"testing\")\nfunc TestIt(t *testing.T) {\n"+
		"if out, err := exec.Command(\"sh\", \"../it.sh\").CombinedOutput(); err != nil { t.Fatal(string(out), err) }\n}\n")
	write("it.sh", "exit 0\n")
	write("scripted/a_test.go", reads("scripted"))
	write("scripted/testdata/in.txt", "good")
	write("scripted/testdata/fake.sh", "exit 0\n")

	run := func() (string, error) {
		t.Helper()
		// Written afresh each time, as a checkout does.
		if _, err := os.Stat(filepath.Join(dir, "reads/testdata/in.txt")); err != nil {
			write("reads/testdata/in.txt", "good")
		}
		cmd := exec.Command("sh", script, "-timeout=5m", "-gcflags=example.com/m/...=-e -l", "./...")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "CI=true", "GOFLAGS=")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	line := func(out, pkg string) string {
		for l := range strings.SplitSeq(out, "\n") {
			if strings.Contains(l, "example.com/m/"+pkg+"\t") {
				return l
			}
		}
		return ""
	}

	write("reads/testdata/in.txt", "good")
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if out, err := run(); err != nil {
		t.Fatalf("the first run failed: %v\n%s", err, out)
	}

	// A new checkout of the same content: the files are new, what they say is not.
	write("reads/testdata/in.txt", "good")
	out, err := run()
	if err != nil {
		t.Fatalf("the second run failed: %v\n%s", err, out)
	}
	if !strings.Contains(line(out, "reads"), "(cached)") {
		t.Errorf("a package nothing had changed for was run again:\n%s", out)
	}
	for _, pkg := range []string{"runs", "scripted"} {
		if l := line(out, pkg); l == "" || strings.Contains(l, "(cached)") {
			t.Errorf("%s runs a script, which Go cannot see it read, and its old pass was replayed (or it was not run):\n%s", pkg, out)
		}
	}

	write("reads/testdata/in.txt", "evil") // the same size
	if out, err := run(); err == nil {
		t.Errorf("a file a test reads was edited and its old pass was replayed:\n%s", out)
	}
	write("reads/testdata/in.txt", "good")
	write("it.sh", "exit 1\n")
	if out, err := run(); err == nil {
		t.Errorf("a script a test runs was broken and its old pass was replayed:\n%s", out)
	}
}

// The script is for a pull request. Main's run is the record of every test, so
// it never replays one.
func TestOnlyAPullRequestSkipsTheTestsAChangeCannotReach(t *testing.T) {
	raw, err := os.ReadFile("../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	_, step, ok := strings.Cut(string(raw), "- name: Test what the change can affect\n")
	if !ok {
		t.Fatal("ci.yml has no step for a pull request's tests")
	}
	if !strings.HasPrefix(step, "        if: github.event_name == 'pull_request'\n") {
		t.Error("the step that replays old passes is not held to pull requests")
	}
	if strings.Count(string(raw), "make test-changed") != 1 {
		t.Error("make test-changed runs somewhere other than a pull request's Go shards")
	}
	mk, err := os.ReadFile("../../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	for l := range strings.SplitSeq(string(mk), "\n") {
		if strings.Contains(l, "$(GO) test $(RACE_FLAGS)") && !strings.Contains(l, "-count=1") {
			t.Errorf("a Makefile target may replay an old pass: %s", strings.TrimSpace(l))
		}
	}
}
