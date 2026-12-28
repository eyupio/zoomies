//go:build windows

package backend

import (
	"fmt"
	"golang.org/x/sys/windows"
)

func processIdentity(pid int) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return "", err
	}
	return fmt.Sprintf("%08x%08x", created.HighDateTime, created.LowDateTime), nil
}

// groupStartedByRunner needs another process's environment, which only Linux
// hands over plainly, so here nothing is proved and nothing is killed on it.
func groupStartedByRunner(int, string) bool { return false }
