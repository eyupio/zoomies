//go:build windows

package backend

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Windows half of the process backend. It exists so that a Windows host
// can join a fleet and run actions/runner's win-x64 build as a process, which
// is the shape decision 26 in the roadmap chose: no Windows containers, and so
// no ephemeral container -- a job gets a fresh work directory and a single-use
// registration on a machine that keeps its state, exactly what the process
// backend already means on Linux. The docs say so where the guarantee is
// claimed.
//
// CI runs this package's tests on Windows, which covers stopping what a runner
// left behind but no real runner or job; the beta is where that is earned.
const (
	// exeSuffix is what a runner binary's name ends in: bin/Runner.Listener
	// is bin/Runner.Listener.exe in the win-x64 archive.
	exeSuffix = ".exe"
	// configScript is the registration script a non-ephemeral pool runs.
	configScript = "config.cmd"
	// removeGrace is how long a directory removal keeps trying after it first
	// fails. Windows refuses to delete a file another process holds open, and
	// a runner that has just been terminated can leave a handle on its own
	// log or its work tree for a moment after the process is gone. One
	// RemoveAll would turn that moment into runners.cleanup_failed; a retry
	// with backoff turns it into a removal that converges.
	removeGrace = 30 * time.Second
)

// noShellDetail is why the process backend is unavailable on a Windows host
// with no command interpreter, which is a host so unusual it is worth naming.
const noShellDetail = "cmd.exe is not on PATH, so nothing actions/runner starts could run here; " +
	"the process backend on Windows needs the command interpreter and PowerShell that every Windows installation ships, " +
	"so check the service's PATH and the ComSpec variable"

// HasShell reports whether this host has a command interpreter, which the
// runner's config.cmd and every `run:` step need.
func HasShell() bool {
	_, err := exec.LookPath("cmd")
	return err == nil
}

// jobs tracks the job object each runner this agent started was put in, by
// pid. A job object is Windows' answer to a process group: terminating it
// terminates every process that was ever assigned to it, including the
// Runner.Worker the listener spawns per job and whatever msbuild that worker
// started, so killing a runner does not leave its children behind on a
// machine whose state persists.
//
// The process handle is kept beside the job's because Windows hands a number out
// again as soon as nothing holds the process that had it. Between a runner being
// reaped and releaseRunner, the next runner could otherwise have been given its
// number, taken its place in the map, and been killed for it.
var jobs = struct {
	sync.Mutex
	byPID map[int]runnerJob
}{byPID: map[int]runnerJob{}}

type runnerJob struct{ job, proc windows.Handle }

// detachRunner starts the runner in a console process group of its own, so a
// Ctrl-C at the agent's console does not reach it. The job object is added
// after the start, because a process is assigned to a job by handle and the
// handle does not exist before then.
func detachRunner(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

// adoptRunner puts a started runner into a job object of its own.
//
// The job deliberately has no kill-on-close limit: when the agent exits, its
// handle closes and the job object simply stops being tracked, so an agent
// restart leaves the runner running exactly as it does on Linux. What the job
// is for is the other direction -- a runner this agent decides to kill takes
// its whole tree with it.
//
// Every failure here is swallowed. A runner that could not be put in a job is
// still a runner; killing it later falls back to taskkill, which walks the
// tree by parentage instead, and a start that succeeded must not be reported
// as a failure over an accounting detail.
func adoptRunner(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return
	}
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return
	}
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		_ = windows.CloseHandle(proc)
		_ = windows.CloseHandle(job)
		return
	}
	jobs.Lock()
	jobs.byPID[cmd.Process.Pid] = runnerJob{job: job, proc: proc}
	jobs.Unlock()
}

// releaseRunner ends whatever the job of a runner that has been reaped left
// running, as it does on Linux, and closes its handles. Closing them alone lost
// the only hold on those processes while they went on running on the host.
func releaseRunner(pid int) {
	jobs.Lock()
	defer jobs.Unlock()
	if r, ok := jobs.byPID[pid]; ok {
		_ = windows.TerminateJobObject(r.job, 137)
		_ = windows.CloseHandle(r.job)
		_ = windows.CloseHandle(r.proc)
		delete(jobs.byPID, pid)
	}
}

// signalRunner can only kill on Windows. There is no interrupt to deliver to
// a process that has no console of ours to receive it on -- a service has no
// console at all -- so a drain is a kill here, and the docs say so.
//
// A runner this agent started is killed through its job object, tree and all.
// One adopted after an agent restart has no job handle here, so taskkill /T
// walks its tree by parent pid instead; that misses a child whose parent has
// already exited, which Stop has killLeftovers find by name.
func signalRunner(proc *os.Process, sig syscall.Signal) error {
	if sig != syscall.SIGKILL {
		return syscall.EWINDOWS
	}
	// Held until it is done: once releaseRunner has closed the handle, its value
	// can be another runner's job.
	jobs.Lock()
	r, ok := jobs.byPID[proc.Pid]
	killed := ok && windows.TerminateJobObject(r.job, 137) == nil
	jobs.Unlock()
	if killed {
		return nil
	}
	killCtx, cancel := context.WithTimeout(context.Background(), killGrace)
	defer cancel()
	out, err := exec.CommandContext(killCtx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(proc.Pid)).CombinedOutput()
	if err != nil {
		if !processAlive(proc.Pid) {
			return os.ErrProcessDone
		}
		return fmt.Errorf("taskkill: %w: %s", err, lastLine(out))
	}
	return nil
}

// killLeftovers ends what a runner that has already finished left running. The
// job object went with the agent that made it, and a pid says nothing once its
// process is gone, so each process is asked for itself whether it was started
// with this runner's name in its environment, which everything a runner starts
// inherits. It is killed through the handle it was asked through, so a number
// handed out again in between cannot redirect the kill.
func (b *ProcessBackend) killLeftovers(_ context.Context, dir string, _ int) error {
	meta, err := readMeta(dir)
	if err != nil || meta.Name == "" {
		return nil
	}
	// Again until nothing is found, because a build that is still going starts
	// processes the list was too early to have. Bounded, so that a job which
	// starts them faster than this ends them cannot hold a removal for ever.
	for range 5 {
		if !b.killStartedBy(meta.Name, dir) {
			break
		}
	}
	return nil
}

// killStartedBy kills every process started by the runner that is running now,
// and reports whether there were any.
func (b *ProcessBackend) killStartedBy(name, dir string) (found bool) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		// A job can have started this agent, which would then carry the name. And
		// reading lsass.exe is what stealing credentials looks like, so asking it
		// would set off a host's security tooling after every runner.
		if int(entry.ProcessID) == os.Getpid() || strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), "lsass.exe") {
			continue
		}
		found = b.killIfStartedBy(name, dir, entry.ProcessID) || found
	}
	return found
}

func (b *ProcessBackend) killIfStartedBy(name, dir string, pid uint32) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	env, err := processEnviron(h)
	if err != nil || !slices.Contains(env, EnvRunnerName+"="+name) {
		return false
	}
	b.log.Info("stopping what a finished runner left running", "runner", name, "dir", dir, "pid", pid)
	if err := windows.TerminateProcess(h, 137); err != nil {
		b.log.Warn("could not stop what a finished runner left running", "runner", name, "dir", dir, "pid", pid, "error", err)
		return false
	}
	// Terminated is not gone, and the directory it may hold files open in is
	// about to be deleted.
	_, _ = windows.WaitForSingleObject(h, uint32(killGrace.Milliseconds()))
	return true
}

// maxEnviron bounds what is read from another process on its own word.
const maxEnviron = 1 << 20

// processEnviron reads another process's environment out of its memory, which is
// the only place Windows keeps it. The addresses belong to that process, so they
// are held as numbers: as Go pointers they would mislead the garbage collector.
func processEnviron(h windows.Handle) ([]string, error) {
	// PROCESS_BASIC_INFORMATION is six words, and the second is the PEB.
	var info [6]uintptr
	if err := windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil); err != nil {
		return nil, err
	}
	word := func(at uintptr) (v uintptr, err error) {
		err = windows.ReadProcessMemory(h, at, (*byte)(unsafe.Pointer(&v)), unsafe.Sizeof(v), nil)
		return v, err
	}
	params, err := word(info[1] + unsafe.Offsetof(windows.PEB{}.ProcessParameters))
	if err != nil {
		return nil, err
	}
	at, err := word(params + unsafe.Offsetof(windows.RTL_USER_PROCESS_PARAMETERS{}.Environment))
	if err != nil {
		return nil, err
	}
	size, err := word(params + unsafe.Offsetof(windows.RTL_USER_PROCESS_PARAMETERS{}.EnvironmentSize))
	if err != nil {
		return nil, err
	}
	if size < 2 || size > maxEnviron {
		return nil, fmt.Errorf("an environment of %d bytes", size)
	}
	block := make([]uint16, size/2)
	if err := windows.ReadProcessMemory(h, at, (*byte)(unsafe.Pointer(&block[0])), uintptr(len(block)*2), nil); err != nil {
		return nil, err
	}
	return strings.Split(string(utf16.Decode(block)), "\x00"), nil
}

// stillActive is the exit code GetExitCodeProcess reports for a process that
// has not exited (STATUS_PENDING).
const stillActive = 259

// processAlive reports whether a pid is still running. Opening the process
// for limited query is the least privilege that answers the question, and a
// pid nothing answers for is a process that is gone.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == stillActive
}

// runnerGroupAlive reports whether the runner is still there. The tree is
// tracked through the job object and not a group, so the runner's own process
// is all there is to ask about.
func runnerGroupAlive(pid int) bool { return processAlive(pid) }

// platformChildEnv is what a Windows runner needs beyond HOME and PATH. The
// .NET runtime refuses to start without SystemRoot, cmd.exe wants ComSpec and
// PATHEXT, and the runner's own home is USERPROFILE rather than HOME. These
// are passed through from the agent rather than invented, and the list is an
// allowlist for the same reason childEnv's is: a job must not inherit
// whatever else happened to be in the service's environment.
func platformChildEnv(dir string) []string {
	env := []string{"USERPROFILE=" + dir}
	for _, k := range []string{
		"SystemRoot", "SystemDrive", "windir", "ComSpec", "PATHEXT",
		"TEMP", "TMP", "ProgramData", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432",
		"ALLUSERSPROFILE", "LOCALAPPDATA", "APPDATA", "PSModulePath",
		"NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE", "USERNAME", "USERDOMAIN",
	} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}
