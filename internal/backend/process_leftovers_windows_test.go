package backend

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const standInEnv = "ZOOMIES_TEST_STAND_IN"

// TestStandIn is not a test of its own: it is what the tests below start, there
// being no sleep to borrow on Windows. "left" is a process a job left running,
// and "runner" is a runner that starts one, says which, and ends.
func TestStandIn(t *testing.T) {
	switch os.Getenv(standInEnv) {
	case "left":
		time.Sleep(5 * time.Minute)
	case "runner":
		// Not before it has been put in its job object.
		_, _ = io.ReadAll(os.Stdin)
		cmd := standIn("left", os.Getenv(EnvRunnerName))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("left", []byte(strconv.Itoa(cmd.Process.Pid)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func standIn(role, name string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestStandIn$")
	cmd.Env = append(os.Environ(), standInEnv+"="+role, EnvRunnerName+"="+name)
	return cmd
}

// leftRunning starts a process as the named runner's job would have.
func leftRunning(t *testing.T, name string) int {
	t.Helper()
	cmd := standIn("left", name)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return cmd.Process.Pid
}

// The job object went with the agent that made it, so after a restart what a
// runner left behind is found by the name it was started with. A name that only
// begins the same is another runner's.
func TestRemovingAnAdoptedRunnerThatEndedStopsWhatItLeftBehind(t *testing.T) {
	ended := exec.Command(os.Args[0], "-test.run=^TestStandIn$")
	if err := ended.Start(); err != nil {
		t.Fatal(err)
	}
	// Its handle is still open, so its number is not handed out again meanwhile.
	if !waitFor(context.Background(), func() bool { return !processAlive(ended.Process.Pid) }, 30*time.Second, 10*time.Millisecond) {
		t.Fatal("the stand-in runner never ended")
	}
	t.Cleanup(func() { _ = ended.Wait() })
	alive := leftRunning(t, "alive")
	identity, err := processIdentity(alive)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name     string
		pid      int
		identity string
	}{
		{"ended", ended.Process.Pid, "an earlier process"},
		// Still running, with something of its own that is not its child any
		// more, so walking its tree does not come to it.
		{"alive", alive, identity},
		// Windows hands numbers out again at once, here to this very test.
		{"reused", os.Getpid(), "an earlier process"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, _ := newStubProcessBackend(t)
			dir := b.runnerDir(tc.name)
			if err := os.MkdirAll(dir, 0o750); err != nil {
				t.Fatal(err)
			}
			if err := writeMeta(dir, processMeta{Name: tc.name, RunnerID: "run_" + tc.name, PID: tc.pid, ProcessIdentity: tc.identity, StartedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, runnerPIDFile), []byte(strconv.Itoa(tc.pid)), 0o600); err != nil {
				t.Fatal(err)
			}
			ours, theirs := leftRunning(t, tc.name), leftRunning(t, tc.name+"-2")

			if err := b.Remove(context.Background(), Handle(dir)); err != nil {
				t.Fatalf("remove: %v", err)
			}
			if processAlive(ours) {
				t.Errorf("process %d, left behind by the runner, is still running", ours)
			}
			if !processAlive(theirs) {
				t.Errorf("process %d belongs to another runner and was killed", theirs)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Errorf("the directory survived Remove: %v", err)
			}
		})
	}
}

// A runner that ends by itself takes what its job left running with it, as it
// does on Linux. Its job object used to be closed and nothing in it ended.
func TestWhateverAFinishedRunnerLeftBehindIsStopped(t *testing.T) {
	cmd := standIn("runner", "finished")
	cmd.Dir = t.TempDir()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	adoptRunner(cmd)
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(cmd.Dir, "left"))
	if err != nil {
		t.Fatal(err)
	}
	left, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || !processAlive(left) {
		t.Fatalf("process %q was not left running: %v", raw, err)
	}
	t.Cleanup(func() {
		if p, err := os.FindProcess(left); err == nil {
			_ = p.Kill()
		}
	})

	// Reaped, and its number must still be its own, or releaseRunner could end
	// a new runner that had been given it.
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(cmd.Process.Pid))
	if err != nil {
		t.Fatalf("the reaped runner's number was free to be handed out again: %v", err)
	}
	_ = windows.CloseHandle(h)

	releaseRunner(cmd.Process.Pid)
	if !waitFor(context.Background(), func() bool { return !processAlive(left) }, 10*time.Second, 10*time.Millisecond) {
		t.Fatalf("process %d, left behind by a finished runner, is still running", left)
	}
}
