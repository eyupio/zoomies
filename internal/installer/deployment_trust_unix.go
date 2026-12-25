//go:build unix

package installer

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
)

// readRecordFile reads the deployment record. For root, it reads only one that
// nobody else could have written.
//
// The record names the command an upgrade runs, and the update helper runs the
// upgrade as root whenever the service asks. A native install's configuration
// directory belongs to the service's account, which could leave a record there
// that no installer wrote. The person who ran sudo is the exception: a
// deployment in a directory of their own is one they set up.
func readRecordFile(configDir string) ([]byte, error) {
	path := DeploymentRecordPath(configDir)
	if os.Geteuid() != 0 {
		return os.ReadFile(path)
	}
	refuse := func(why string) error {
		return fmt.Errorf("installer: %s %w, so root does not act on it. If Zoomies runs here as a system service, it has no deployment record and this one is not its own: remove it with sudo rm %s. "+
			"If it runs in a container, check that the record says what it should, then give it to root: sudo chown root %s %s && sudo chmod go-w %s %s",
			why, errRecordNotRoots, path, configDir, path, configDir, path)
	}
	dir, err := os.OpenRoot(configDir)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	named, err := dir.Lstat(deploymentRecordFile)
	if err != nil {
		return nil, err
	}
	if !named.Mode().IsRegular() {
		return nil, refuse(path + " is a " + fileKind(named.Mode()) + " and not a plain file: it")
	}
	f, file, err := openPlainFile(dir, deploymentRecordFile)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	defer f.Close()
	folder, err := dir.Stat(".")
	if err != nil {
		return nil, err
	}
	sudoer, err := strconv.Atoi(os.Getenv("SUDO_UID"))
	if err != nil {
		sudoer = 0
	}
	for _, it := range []struct {
		path string
		info fs.FileInfo
	}{{filepath.Clean(configDir), folder}, {path, file}} {
		uid, gid, ok := fileOwner(it.info)
		mode := it.info.Mode().Perm()
		switch {
		case !ok || (uid != 0 && uid != sudoer):
			return nil, refuse(fmt.Sprintf("%s belongs to uid %d: the deployment record", it.path, uid))
		case mode&0o002 != 0 || (mode&0o020 != 0 && gid != 0):
			return nil, refuse(fmt.Sprintf("%s can be written by its group or by anybody (mode %o): the deployment record", it.path, mode))
		}
	}
	return io.ReadAll(f)
}
