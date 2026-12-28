//go:build !linux && !windows

package backend

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func processIdentity(pid int) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, "ps", "-o", "lstart=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return "", err
	}
	value := strings.TrimSpace(string(data))
	if value == "" {
		return "", fmt.Errorf("process birth time unavailable")
	}
	return value, nil
}

// groupStartedByRunner needs another process's environment, which only Linux
// hands over plainly, so here nothing is proved and nothing is killed on it.
func groupStartedByRunner(int, string) bool { return false }
