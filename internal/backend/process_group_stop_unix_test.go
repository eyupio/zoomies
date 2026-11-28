//go:build !windows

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

// stubListenerLeavesADeafWorker stands in for a listener that exits on the
// interrupt while the worker running its job ignores it and carries on.
const stubListenerLeavesADeafWorker = `#!/bin/sh
(trap '' INT; exec sleep 300) &
echo $! > straggler.pid
trap 'exit 0' INT
echo started > started
while :; do sleep 0.05; done
`

// Stop used to wait for the listener alone. A runner this agent started has its
// group killed when the listener is reaped, but one adopted after an agent
// restart is reaped by nobody here, so a worker that outlived the listener kept
// running the job while Remove deleted the directory under it. The runner is
// started by the test, not the backend, because that is what adopted means:
// the backend has only the directory's records to go on.
func TestStoppingAnAdoptedRunnerWaitsForItsWholeGroupNotOnlyTheListener(t *testing.T) {
	t.Parallel()
	requireUnix(t)
	b, _ := newStubProcessBackend(t)
	dir := b.runnerDir("adopted")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("sh", "-c", stubListenerLeavesADeafWorker)
	cmd.Dir = dir
	detachRunner(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting the stand-in runner: %v", err)
	}
	pid := cmd.Process.Pid
	// Whatever the outcome, do not leave a five minute sleep on the machine.
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
	// Reaped as init would reap it, and with no releaseRunner to tidy the group.
	go func() { _ = cmd.Wait() }()

	identity, err := processIdentity(pid)
	if err != nil {
		t.Skipf("process birth identity is unavailable here: %v", err)
	}
	if err := writeMeta(dir, processMeta{Name: "adopted", RunnerID: "run_adopted", PID: pid, ProcessIdentity: identity, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, runnerPIDFile), []byte(strconv.Itoa(pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	// The stub writes this only once both traps are set.
	if !waitFor(context.Background(), func() bool {
		_, err := os.Stat(filepath.Join(dir, "started"))
		return err == nil
	}, 5*time.Second, 10*time.Millisecond) {
		t.Fatal("the stand-in runner never got going")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "straggler.pid"))
	if err != nil {
		t.Fatal(err)
	}
	straggler, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || straggler <= 0 {
		t.Fatalf("straggler.pid holds %q", raw)
	}

	// A short interrupt timeout, so the kill is reached quickly: the worker
	// ignores the interrupt, so the kill is the only thing that ends it.
	if err := b.Stop(context.Background(), Handle(dir), 300*time.Millisecond); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if stillRuns(straggler) {
		t.Fatalf("Stop returned while process %d, left in the runner's group, was still running", straggler)
	}
}
