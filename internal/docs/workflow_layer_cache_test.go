package docs

import (
	"strings"
	"testing"
)

// BuildKit reads the index of a layer cache kept in GitHub's Actions cache and
// takes every layer it names as built. GitHub evicts old entries one at a
// time, so an index can outlive a layer it names, and BuildKit then fails the
// build instead of building that layer. A runner image lost that way stops the
// whole dev channel publishing, and running the job again reads the same index.
func TestNoWorkflowKeepsImageLayersInTheActionsCache(t *testing.T) {
	for name, body := range workflowFiles(t) {
		for i, line := range strings.Split(body, "\n") {
			if strings.Contains(line, "type=gha") {
				t.Errorf("%s:%d keeps image layers in the Actions cache, which fails the build once GitHub evicts one of them: %s", name, i+1, strings.TrimSpace(line))
			}
		}
	}
}
