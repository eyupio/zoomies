package backend

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// groupStartedByRunner reports whether a process in the group was started with
// this runner's name in its environment, or has something open in its directory:
// its working directory, the script it is running, a log. macOS tells the first of
// most programs but not of those it ships, a shell or a sleep, which is what the
// second is for. One is enough: a group with a member in it keeps its number, so
// the rest is the same runner's. One of macOS's own programs left alone with
// nothing open there is not proved, and is left running.
func groupStartedByRunner(pgid int, name, dir string) bool {
	return groupHasName(pgid, name) || groupHasOpen(pgid, dir)
}

func groupHasName(pgid int, name string) bool {
	if name == "" {
		return false
	}
	members, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", pgid)
	if err != nil {
		return false
	}
	for _, m := range members {
		// The arguments, then the environment, each ended by a NUL.
		args, err := unix.SysctlRaw("kern.procargs2", int(m.Proc.P_pid))
		if err == nil && slices.Contains(strings.Split(string(args), "\x00"), EnvRunnerName+"="+name) {
			return true
		}
	}
	return false
}

func groupHasOpen(pgid int, dir string) bool {
	want, err := os.Stat(dir)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// By full path, because a launchd service's PATH may leave it out, and with a
	// locale, because launchd gives none and lsof then escapes an accented path.
	// Without -b and -n it asks every mount and name server first, and one that
	// does not answer uses up the time there is.
	cmd := exec.CommandContext(ctx, "/usr/sbin/lsof", "-b", "-n", "-P", "-w", "-a", "-g", strconv.Itoa(pgid), "-Fn")
	cmd.Env = append(os.Environ(), "LC_ALL=en_US.UTF-8")
	// Its exit status is not read: it is 1 when any part of the question had no answer.
	out, _ := cmd.Output()
	for line := range strings.Lines(string(out)) {
		path, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "n/")
		if !ok {
			continue
		}
		// Compared as files and not as text: lsof spells a path as the disk does,
		// and macOS opens the configured one in any case and through any link.
		for at := "/" + path; at != "/"; at = filepath.Dir(at) {
			if info, err := os.Stat(at); err == nil && os.SameFile(info, want) {
				return true
			}
		}
	}
	return false
}
