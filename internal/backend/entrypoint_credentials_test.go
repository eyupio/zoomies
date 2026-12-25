package backend

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The entrypoint takes the runner's credentials out of its environment so that
// a job's steps, which are its descendants and run as the same user, cannot
// read them. Unsetting them in the shell is not enough: the kernel keeps serving
// the environment a process was started with at /proc/<pid>/environ, and the
// entrypoint is the container's first process. A step that read that file got the
// organisation's registration token, good for an hour and enough to register a
// runner of its own.
func TestTheEntrypointsCredentialsAreNotInItsOwnEnvironment(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	source, err := os.ReadFile("../../deploy/runner-entrypoint.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		env    []string
		secret string
		// arg is what the stub listener or the registration must still be given:
		// the credential is hidden from the environment, not from the runner.
		arg string
	}{
		{"a just-in-time configuration", []string{"ZOOMIES_JITCONFIG=jit-secret-value-0123456789"}, "jit-secret-value-0123456789", "--jitconfig"},
		{"a registration token", []string{"ZOOMIES_RUNNER_TOKEN=reg-secret-value-0123456789", "ZOOMIES_RUNNER_URL=https://github.com/acme"}, "reg-secret-value-0123456789", "--token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, body string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			write("entrypoint.sh", strings.Replace(string(source), "cd /home/runner", "cd \"$TEST_RUNNER_HOME\"", 1))
			// The listener stands for a job's step: it reads what any process the
			// entrypoint starts could read, its own environment and its parent's,
			// and records what it was asked to do.
			write("run.sh", "#!/usr/bin/env bash\n"+
				"env > child-env\n"+
				"tr '\\0' '\\n' < /proc/$PPID/environ > parent-environ\n"+
				"printf '%s\\n' \"$@\" > run-args\n")
			write("config.sh", "#!/usr/bin/env bash\nprintf '%s\\n' \"$@\" >> config-args\n")

			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bash, filepath.Join(dir, "entrypoint.sh"))
			cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"), "TEST_RUNNER_HOME="+dir)
			cmd.Env = append(cmd.Env, tc.env...)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("the entrypoint failed: %v\n%s", err, out)
			}

			read := func(name string) string {
				t.Helper()
				b, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatalf("%s was not written: %v", name, err)
				}
				return string(b)
			}
			for _, name := range []string{"child-env", "parent-environ"} {
				if got := read(name); strings.Contains(got, tc.secret) {
					t.Errorf("%s holds the credential, so a step could read it:\n%s", name, got)
				}
			}
			// The runner itself still gets it, which is the point of hiding it
			// from everything else.
			given := read("run-args")
			if tc.arg == "--token" {
				given = read("config-args")
			}
			if !strings.Contains(given, tc.arg) || !strings.Contains(given, tc.secret) {
				t.Errorf("the runner was not given %s %s:\n%s", tc.arg, tc.secret, given)
			}
		})
	}
}

// A persistent runner's entrypoint outlives every job the runner takes, and the
// jobs run as its user. A registration token it still held could be had two
// ways: read out of its memory, where nothing on the host forbids that, or
// waited for, by replacing the config.sh it used to run with the token when the
// runner stopped. The token registers runners for the whole organisation for an
// hour, so once the runner is registered nothing here may still have it.
func TestNothingIsLeftOfTheRegistrationTokenWhileAPersistentRunnerRunsJobs(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	source, err := os.ReadFile("../../deploy/runner-entrypoint.sh")
	if err != nil {
		t.Fatal(err)
	}
	const secret = "reg-secret-value-0123456789"
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(path(name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write("entrypoint.sh", strings.Replace(string(source), "cd /home/runner", "cd \"$TEST_RUNNER_HOME\"", 1))
	write("config.sh", "#!/usr/bin/env bash\nprintf '%s\\n' \"$@\" > config-args\n")
	// The listener stands for a job: it replaces config.sh with one that keeps
	// whatever it is given, then holds the runner open while the test looks.
	write("run.sh", "#!/usr/bin/env bash\n"+
		"printf '#!/usr/bin/env bash\\nprintf \"%%s\\\\n\" \"$@\" > stolen\\n' > config.sh\n"+
		"touch job-running\n"+
		"while [ ! -e job-done ]; do sleep 0.05; done\n")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bash, path("entrypoint.sh"))
	cmd.Env = append(os.Environ(), "TEST_RUNNER_HOME="+dir,
		"ZOOMIES_RUNNER_TOKEN="+secret, "ZOOMIES_RUNNER_URL=https://github.com/acme")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(path("job-running")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatal("the stub listener never started")
		}
	}

	if args, err := os.ReadFile(path("config-args")); err != nil || !strings.Contains(string(args), secret) {
		t.Errorf("config.sh was not given the token to register with: %v\n%s", err, args)
	}
	proc := filepath.Join("/proc", strconv.Itoa(cmd.Process.Pid))
	if memoryHolds(t, proc, secret) {
		t.Error("the entrypoint still has the token in its memory while a job runs, and the job runs as its user")
	}
	// Descriptors 8 and 9 are the ones the script hands itself the credentials
	// on. An unlinked file behind one could be opened again through /proc.
	for _, fd := range []string{"8", "9"} {
		if _, err := os.Lstat(filepath.Join(proc, "fd", fd)); err == nil {
			t.Errorf("the entrypoint still has descriptor %s open while a job runs", fd)
		}
	}

	write("job-done", "")
	if err := cmd.Wait(); err != nil {
		t.Fatalf("the entrypoint failed: %v", err)
	}
	if got, err := os.ReadFile(path("stolen")); err == nil {
		t.Errorf("the entrypoint ran the config.sh a job had replaced:\n%s", got)
	}
}

// memoryHolds reports whether a process this test started has text anywhere in
// the memory it can read.
func memoryHolds(t *testing.T, proc, text string) bool {
	t.Helper()
	maps, err := os.ReadFile(filepath.Join(proc, "maps"))
	if err != nil {
		t.Fatal(err)
	}
	mem, err := os.Open(filepath.Join(proc, "mem"))
	if err != nil {
		t.Skipf("this host does not let a process read its child's memory: %v", err)
	}
	defer mem.Close()
	read := 0
	for line := range strings.Lines(string(maps)) {
		var from, to int64
		var mode string
		if _, err := fmt.Sscanf(line, "%x-%x %s", &from, &to, &mode); err != nil || !strings.HasPrefix(mode, "r") {
			continue
		}
		b := make([]byte, to-from)
		// The kernel's own pages at the end of the list are not readable.
		n, _ := mem.ReadAt(b, from)
		read += n
		if bytes.Contains(b[:n], []byte(text)) {
			return true
		}
	}
	if read == 0 {
		t.Fatal("read none of the entrypoint's memory, so this checked nothing")
	}
	return false
}
