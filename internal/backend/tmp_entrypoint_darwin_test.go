package backend

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Temporary: says how far the entrypoint gets on macOS when a test starts it.
func TestTmpEntrypointTrace(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile("../../deploy/runner-entrypoint.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ toFile, trace, timeout bool }{
		{false, false, true}, {false, true, true}, {true, true, true}, {true, true, false}, {false, false, true},
	} {
		dir := t.TempDir()
		write := func(name, body string) {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		script := strings.Replace(string(source), "cd /home/runner", "cd \"$TEST_RUNNER_HOME\"", 1)
		if tc.trace {
			script = strings.Replace(script, "\n", "\ntrap 'echo \"$$ $LINENO $BASH_COMMAND\" >> \"$TEST_RUNNER_HOME/trace\"' DEBUG\n", 1)
		}
		write("entrypoint.sh", script)
		write("docker", "#!/usr/bin/env bash\nexit 0\n")
		if tc.timeout {
			write("timeout", "#!/usr/bin/env bash\nexit 0\n")
		}
		write("run.sh", "#!/usr/bin/env bash\ntouch listener-started\nsleep 1\n")
		cmd := exec.Command(bash, filepath.Join(dir, "entrypoint.sh"))
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"),
			"TEST_RUNNER_HOME="+dir, "DOCKER_HOST=tcp://127.0.0.1:2375", "ZOOMIES_JITCONFIG=test-only")
		if tc.toFile {
			said, err := os.Create(filepath.Join(dir, "said"))
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stdout, cmd.Stderr = said, said
		}
		began := time.Now()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		started := false
		for !started && time.Since(began) < 8*time.Second {
			_, err := os.Stat(filepath.Join(dir, "listener-started"))
			started = err == nil
			time.Sleep(20 * time.Millisecond)
		}
		took := time.Since(began)
		ps, _ := exec.Command("ps", "-o", "pid,ppid,pgid,stat,wchan,command", "-g", strconv.Itoa(cmd.Process.Pid)).CombinedOutput()
		tree, _ := exec.Command("ps", "-axo", "pid,ppid,pgid,stat,command").Output()
		var ours []string
		for line := range strings.Lines(string(tree)) {
			if strings.Contains(line, dir) {
				ours = append(ours, line)
			}
		}
		_ = cmd.Process.Signal(os.Kill)
		waited := cmd.Wait()
		said, _ := os.ReadFile(filepath.Join(dir, "said"))
		trace, _ := os.ReadFile(filepath.Join(dir, "trace"))
		if len(trace) > 1800 {
			trace = trace[len(trace)-1800:]
		}
		t.Logf("%+v: started %v after %v, ended with %v\nps:\n%s\nours:\n%s\nsaid:\n%s\ntrace:\n%s", tc, started, took, waited, ps, strings.Join(ours, ""), said, trace)
	}
}
