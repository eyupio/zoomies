//go:build !windows

package backend

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// recordEnded writes what an earlier agent would have recorded of a runner.
func recordEnded(t *testing.T, dir, name string, pid int) {
	t.Helper()
	if err := writeMeta(dir, processMeta{Name: name, RunnerID: "run_" + name, PID: pid, ProcessIdentity: "boot:start", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, runnerPIDFile), []byte(strconv.Itoa(pid)), 0o600); err != nil {
		t.Fatal(err)
	}
}

// endedLeaving lays down an adopted runner whose listener has already finished,
// leaving two processes in its group: one with the environment it was given and
// one whose job cleared it. startedAs is the runner whose name that environment
// holds and whose directory they were started in.
func endedLeaving(t *testing.T, b *ProcessBackend, name, startedAs string) (dir string, left []int) {
	t.Helper()
	dir = b.runnerDir(name)
	startedIn := b.runnerDir(startedAs)
	for _, d := range []string{dir, startedIn} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", "-c", `sleep 300 & echo $! > left; env -i sleep 300 & echo $! >> left`)
	cmd.Dir = startedIn
	cmd.Env = append(os.Environ(), EnvRunnerName+"="+startedAs)
	detachRunner(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	// Whatever the outcome, do not leave a five minute sleep on the machine.
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
	// Reaped as init would reap it, and with no releaseRunner to tidy the group.
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	recordEnded(t, dir, name, pid)
	raw, err := os.ReadFile(filepath.Join(startedIn, "left"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range strings.Fields(string(raw)) {
		p, err := strconv.Atoi(f)
		if err != nil || !stillRuns(p) {
			t.Fatalf("process %q was not left running: %v", f, err)
		}
		left = append(left, p)
	}
	if len(left) != 2 {
		t.Fatalf("left = %v, want two processes", left)
	}
	// The shell can be gone before either has finished becoming a sleep, and a
	// process in the middle of that has no environment to read yet.
	if runtime.GOOS == "linux" && !waitFor(context.Background(), func() bool {
		for _, pid := range left {
			cmdline, _ := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
			if !strings.HasPrefix(string(cmdline), "sleep") {
				return false
			}
		}
		env, _ := os.ReadFile(filepath.Join("/proc", strconv.Itoa(left[0]), "environ"))
		return strings.Contains(string(env), EnvRunnerName+"="+startedAs+"\x00")
	}, 10*time.Second, 5*time.Millisecond) {
		t.Fatal("what the runner left behind never got going")
	}
	return dir, left
}

// A job can start the agent by hand, which leaves the agent in that runner's
// group, carrying its name and working in its directory. Tidying up after the
// runner must not take the host's agent with it. The agent here is this test
// started again, by a shell that then ends as the runner would.
func TestAnAgentStartedByTheEndedRunnerSurvivesRemovingIt(t *testing.T) {
	const name, rootEnv = "started-the-agent", "ZOOMIES_TEST_AGENT_ROOT"
	if root := os.Getenv(rootEnv); root != "" {
		b, err := NewProcess(ProcessOptions{WorkDir: root, RunnerVersion: stubVersion, Logger: quietLogger()})
		if err != nil {
			t.Fatal(err)
		}
		dir := b.runnerDir(name)
		if !waitFor(context.Background(), func() bool { return readPID(dir) > 0 && !processAlive(readPID(dir)) }, 10*time.Second, 5*time.Millisecond) {
			t.Fatal("the runner never ended")
		}
		if err := b.Remove(context.Background(), Handle(dir)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "survived"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Parallel()
	b, root := newStubProcessBackend(t)
	dir := b.runnerDir(name)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", `"$0" "-test.run=^$1\$" > "$2/agent.log" 2>&1 &`, os.Args[0], t.Name(), root)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), EnvRunnerName+"="+name, rootEnv+"="+root)
	detachRunner(cmd)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
	recordEnded(t, dir, name, pid)
	if !waitFor(context.Background(), func() bool {
		_, err := os.Stat(filepath.Join(root, "survived"))
		return err == nil
	}, 20*time.Second, 10*time.Millisecond) {
		out, _ := os.ReadFile(filepath.Join(root, "agent.log"))
		t.Fatalf("the agent did not outlive removing the runner that started it: %s", out)
	}
}

// A runner this agent started has its group killed as it is reaped. One adopted
// after an agent restart is reaped by nobody here, so what its job left in the
// background went on running on the host after its directory was deleted.
func TestRemovingAnAdoptedRunnerThatEndedStopsWhatItLeftBehind(t *testing.T) {
	t.Parallel()
	b, _ := newStubProcessBackend(t)
	dir, left := endedLeaving(t, b, "ended", "ended")

	if err := b.Remove(context.Background(), Handle(dir)); err != nil {
		t.Fatalf("remove: %v", err)
	}
	for _, pid := range left {
		if stillRuns(pid) {
			t.Errorf("process %d, left behind by the runner, is still running", pid)
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the directory survived Remove: %v", err)
	}
}

// The number of an emptied group can be handed out again, quite possibly to
// another runner. A group nothing proves is this runner's is left running, and
// a name or a directory that only begins the same is not proof.
func TestAGroupThatIsNotTheEndedRunnersIsLeftAlone(t *testing.T) {
	t.Parallel()
	b, _ := newStubProcessBackend(t)
	dir, left := endedLeaving(t, b, "ended", "ended-2")

	if err := b.Remove(context.Background(), Handle(dir)); err != nil {
		t.Fatalf("somebody else's processes must not keep the directory: %v", err)
	}
	for _, pid := range left {
		if !stillRuns(pid) {
			t.Errorf("process %d belongs to another runner and was killed", pid)
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the directory survived Remove: %v", err)
	}
}
