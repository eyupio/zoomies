package backend

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A drain stops a runner's container with SIGINT, which the container's
// runtime sends to the entrypoint alone, and the entrypoint forwards it to the
// runner. A non-interactive shell starts a background command with SIGINT
// ignored, and a signal ignored on entry cannot be trapped again, so the
// runner never heard it: a drained runner went on taking jobs until the stop
// timeout ran out and its container was killed with the job it then had.
func TestTheEntrypointPassesTheStopSignalToTheRunner(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX signals")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	source, err := os.ReadFile("../../deploy/runner-entrypoint.sh")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write("entrypoint.sh", strings.Replace(string(source), "cd /home/runner", "cd \"$TEST_RUNNER_HOME\"", 1))
	write("docker", "#!/usr/bin/env bash\nexit 0\n")
	// The entrypoint asks the daemon through timeout, which macOS does not have.
	write("timeout", "#!/usr/bin/env bash\nexit 0\n")
	// The stub listener stands in for the runner: it says it has started, and
	// exits as soon as SIGINT reaches it. An ignored SIGINT leaves it sleeping.
	write("run.sh", "#!/usr/bin/env bash\ntrap 'touch got-int; exit 0' INT\ntouch listener-started\nwhile :; do sleep 0.1; done\n")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bash, filepath.Join(dir, "entrypoint.sh"))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"TEST_RUNNER_HOME="+dir, "DOCKER_HOST=tcp://127.0.0.1:2375", "ZOOMIES_JITCONFIG=test-only")
	// A file and not a buffer: Wait would stay for whatever still held the pipe.
	said, err := os.Create(filepath.Join(dir, "said"))
	if err != nil {
		t.Fatal(err)
	}
	defer said.Close()
	cmd.Stdout, cmd.Stderr = said, said
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	started := filepath.Join(dir, "listener-started")
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			out, _ := os.ReadFile(said.Name())
			t.Fatalf("the stub listener never started; the entrypoint said:\n%s", out)
		}
	}
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Fatal("the entrypoint did not stop after SIGINT: the runner never received it")
	}
	if _, err := os.Stat(filepath.Join(dir, "got-int")); err != nil {
		t.Fatal("the runner did not receive the SIGINT the entrypoint was sent")
	}
}
