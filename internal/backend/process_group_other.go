//go:build !linux && !darwin && !windows

package backend

// groupStartedByRunner has no proof to offer on a system Zoomies does not ship
// for, so nothing is killed on it.
func groupStartedByRunner(int, string, string) bool { return false }
