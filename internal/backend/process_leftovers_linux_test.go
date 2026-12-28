package backend

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// endedLeaving lays down an adopted runner whose listener has already finished,
// leaving two processes in its group: one with the environment it was given and
// one whose job cleared it. startedAs is the runner name that environment holds.
func endedLeaving(t *testing.T, b *ProcessBackend, name, startedAs string) (dir string, left []int) {
	t.Helper()
	dir = b.runnerDir(name)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", `sleep 300 & echo $! > left; env -i sleep 300 & echo $! >> left`)
	cmd.Dir = dir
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
	if err := writeMeta(dir, processMeta{Name: name, RunnerID: "run_" + name, PID: pid, ProcessIdentity: "boot:start", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, runnerPIDFile), []byte(strconv.Itoa(pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "left"))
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
	if !waitFor(context.Background(), func() bool {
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
// group and carrying its name. Tidying up after the runner must not take the
// host's agent with it. A process's own environment is fixed as it starts, so
// the question is asked by this test started again as that agent.
func TestTheAgentsOwnGroupIsNeverTakenForAnEndedRunners(t *testing.T) {
	const name = "started-the-agent"
	if os.Getenv(EnvRunnerName) == name {
		if groupStartedByRunner(syscall.Getpgrp(), name) {
			t.Fatal("the agent would have killed its own process group")
		}
		return
	}
	t.Parallel()
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), EnvRunnerName+"="+name)
	detachRunner(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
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
// a name that only begins the same is not proof.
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
