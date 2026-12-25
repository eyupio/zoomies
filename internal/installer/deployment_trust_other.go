//go:build !unix

package installer

import "os"

// readRecordFile reads the deployment record. Off unix there is no root that
// acts on what another account wrote.
func readRecordFile(configDir string) ([]byte, error) {
	return os.ReadFile(DeploymentRecordPath(configDir))
}
