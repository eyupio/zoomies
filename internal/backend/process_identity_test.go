package backend

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestProcessBirthIdentityRejectsReusedPID(t *testing.T) {
	id, err := processIdentity(os.Getpid())
	if err != nil {
		if os.IsNotExist(err) {
			t.Skip("process birth identity needs matching PID namespace and proc mount")
		}
		t.Fatal(err)
	}

	if id == "" {
		t.Fatal("empty process identity")
	}
	meta := processMeta{PID: os.Getpid(), ProcessIdentity: id}
	if err := verifyProcessIdentity(meta, meta.PID); err != nil {
		t.Fatal(err)
	}
	meta.ProcessIdentity = "old-process"
	if err := verifyProcessIdentity(meta, meta.PID); err == nil {
		t.Fatal("reused PID trusted")
	}
}

// staleRunnerDir lays down a runner directory whose recorded PID is now held by
// the test process, as it would be after a reboot handed the old PID to an
// unrelated daemon of the same user.
func staleRunnerDir(t *testing.T, b *ProcessBackend, name, identity string) string {
	t.Helper()
	dir := b.runnerDir(name)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	meta := processMeta{Name: name, RunnerID: "run_" + name, PID: os.Getpid(), ProcessIdentity: identity, StartedAt: time.Now()}
	if err := writeMeta(dir, meta); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, runnerPIDFile), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A PID whose birth identity differs from the recorded one is proof the runner
// is gone, not doubt about it. Treating it as doubt made List fail for the whole
// backend, so one stale directory hid every other process runner from the
// reconciler and could not itself be removed.
func TestAReusedPIDReadsAsAGoneRunnerRatherThanFreezingTheBackend(t *testing.T) {
	requireUnix(t)
	if _, err := processIdentity(os.Getpid()); err != nil {
		t.Skipf("process birth identity is unavailable here: %v", err)
	}
	b, _ := newStubProcessBackend(t)
	ctx := context.Background()
	dir := staleRunnerDir(t, b, "stale", "old-boot:old-start")

	st, err := b.Status(ctx, Handle(dir))
	if err != nil {
		t.Fatalf("status of a reused PID must not be an error: %v", err)
	}
	if st.Phase != PhaseExitUnknown {
		t.Fatalf("phase = %q, want exit_unknown", st.Phase)
	}

	ws, err := b.List(ctx)
	if err != nil {
		t.Fatalf("one stale directory must not fail the listing: %v", err)
	}
	if len(ws) != 1 || ws[0].Status.Phase != PhaseExitUnknown {
		t.Fatalf("list = %+v, want the stale runner reported as exit_unknown", ws)
	}

	// Reaching the next line at all shows nothing signalled the test process.
	if err := b.Stop(ctx, Handle(dir), time.Second); err != nil {
		t.Fatalf("there is nothing of ours to stop: %v", err)
	}
	if err := b.Remove(ctx, Handle(dir)); err != nil {
		t.Fatalf("a stale directory must be removable through Zoomies: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the directory survived Remove: %v", err)
	}
}

// Only a proven mismatch reads as gone. A runner recorded without an identity
// might still be ours, so it keeps failing closed rather than being adopted or
// signalled on the strength of a PID alone.
func TestARunnerWithNoRecordedIdentityStillFailsClosed(t *testing.T) {
	requireUnix(t)
	b, _ := newStubProcessBackend(t)
	dir := staleRunnerDir(t, b, "legacy", "")

	if _, err := b.Status(context.Background(), Handle(dir)); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("status err = %v, want ErrUnavailable", err)
	}
	if err := b.Stop(context.Background(), Handle(dir), time.Second); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("stop err = %v, want ErrUnavailable", err)
	}
}

// endsAsItsIdentityIsRead lays down a runner whose process ends between being
// found alive and having its birth identity read, which is where a poll landing
// on a runner's last moment finds it.
func endsAsItsIdentityIsRead(t *testing.T, b *ProcessBackend, name string) string {
	t.Helper()
	dir := staleRunnerDir(t, b, name, "boot:start")
	cmd := exec.Command("sleep", "300")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	if err := writeMeta(dir, processMeta{Name: name, RunnerID: "run_" + name, PID: pid, ProcessIdentity: "boot:start", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, runnerPIDFile), []byte(strconv.Itoa(pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	was := readProcessIdentity
	t.Cleanup(func() { readProcessIdentity = was })
	readProcessIdentity = func(pid int) (string, error) {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return was(pid)
	}
	return dir
}

// A process that is gone by the time its identity is read is gone, not
// unidentifiable. Read as doubt, one runner finishing at the wrong moment failed
// the listing, and with it that pass over every process runner on the host.
//
// Not parallel: it replaces how an identity is read for the whole package.
func TestARunnerThatEndsWhileItIsIdentifiedReadsAsGone(t *testing.T) {
	requireUnix(t)
	b, _ := newStubProcessBackend(t)
	ctx := context.Background()

	dir := endsAsItsIdentityIsRead(t, b, "ending")
	ws, err := b.List(ctx)
	if err != nil {
		t.Fatalf("a runner that has just ended must not fail the listing: %v", err)
	}
	if len(ws) != 1 || ws[0].Status.Phase != PhaseExitUnknown {
		t.Fatalf("list = %+v, want the ended runner reported as exit_unknown", ws)
	}

	// While its waiter is still writing the exit code down, it is not unknown.
	owned := endsAsItsIdentityIsRead(t, b, "owned")
	b.mu.Lock()
	b.running[owned] = &child{}
	b.mu.Unlock()
	st, err := b.Status(ctx, Handle(owned))
	if err != nil || st.Phase != PhaseRunning {
		t.Fatalf("status = %q, %v, want running until its exit is recorded", st.Phase, err)
	}

	// And once the waiter has written it down, that code is the answer: the agent
	// keeps the first outcome it hears, so an unknown here would lose the failure.
	recorded := endsAsItsIdentityIsRead(t, b, "recorded")
	end := readProcessIdentity
	readProcessIdentity = func(pid int) (string, error) {
		writeExit(recorded, 23)
		return end(pid)
	}
	st, err = b.Status(ctx, Handle(recorded))
	if err != nil || st.Phase != PhaseFailed || st.ExitCode != 23 {
		t.Fatalf("status = %q code %d, %v, want the recorded failure, code 23", st.Phase, st.ExitCode, err)
	}

	stopped := endsAsItsIdentityIsRead(t, b, "stopped")
	if err := b.Stop(ctx, Handle(stopped), time.Second); err != nil {
		t.Fatalf("a runner that ended by itself is already stopped: %v", err)
	}

	killed := endsAsItsIdentityIsRead(t, b, "killed")
	proc, err := os.FindProcess(readPID(killed))
	if err != nil {
		t.Fatal(err)
	}
	if err := b.kill(ctx, proc, killed); err != nil {
		t.Fatalf("a runner that ended by itself needs no killing: %v", err)
	}
	if err := b.Remove(ctx, Handle(dir)); err != nil {
		t.Fatalf("remove: %v", err)
	}
}
