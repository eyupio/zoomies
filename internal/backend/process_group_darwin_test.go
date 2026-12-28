package backend

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// inGroupOfItsOwn starts a command working outside every runner's directory.
func inGroupOfItsOwn(t *testing.T, cmd *exec.Cmd) int {
	t.Helper()
	cmd.Dir = "/"
	detachRunner(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); _ = cmd.Wait() })
	return cmd.Process.Pid
}

func TestStandIn(*testing.T) {
	if os.Getenv("ZOOMIES_TEST_STAND_IN") != "" {
		time.Sleep(5 * time.Minute)
	}
}

// A job that changes directory before it starts something leaves nothing working
// in the runner's. A program of its own still carries the name, and a script run
// by the system's shell, which does not, is still open.
func TestAGroupWorkingSomewhereElseIsStillKnown(t *testing.T) {
	program := exec.Command(os.Args[0], "-test.run=^TestStandIn$")
	program.Env = append(os.Environ(), "ZOOMIES_TEST_STAND_IN=1", EnvRunnerName+"=ended")
	pid := inGroupOfItsOwn(t, program)
	if !groupHasName(pid, "ended") {
		t.Error("a program was not known by the runner's name in its environment")
	}
	if groupHasName(pid, "ende") {
		t.Error("a program was taken to be another runner's")
	}

	dir := t.TempDir()
	script := filepath.Join(dir, "step.sh")
	if err := os.WriteFile(script, []byte("sleep 300\n:\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pid = inGroupOfItsOwn(t, exec.Command("/bin/sh", script))
	// The shell opens its script a moment after it starts.
	if !waitFor(t.Context(), func() bool { return groupHasOpen(pid, dir) }, 20*time.Second, 50*time.Millisecond) {
		t.Error("a shell was not known by the script it is running")
	}
	if groupHasOpen(pid, t.TempDir()) {
		t.Error("a shell was taken to be another runner's")
	}
}

// launchd starts the agent with no locale, and macOS opens a path in any case.
// Neither may hide that a process is working in the runner's directory.
func TestAGroupIsKnownByItsDirectoryHoweverThatIsSpelt(t *testing.T) {
	t.Setenv("LANG", "")
	t.Setenv("LC_ALL", "")
	root := t.TempDir()
	inside := filepath.Join(root, "B\u00fcro", "_work")
	if err := os.MkdirAll(inside, 0o750); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sleep", "300")
	cmd.Dir = inside
	detachRunner(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	for _, spelt := range []string{"B\u00fcro", "b\u00fcro"} {
		if !groupHasOpen(cmd.Process.Pid, filepath.Join(root, spelt)) {
			t.Errorf("a process working in %q was not found through %q", inside, spelt)
		}
	}
	if groupHasOpen(cmd.Process.Pid, t.TempDir()) {
		t.Error("a process was taken to be working in a directory it is not in")
	}
}
