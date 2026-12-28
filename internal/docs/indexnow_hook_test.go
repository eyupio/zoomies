package docs

import (
	"os/exec"
	"testing"
)

// The deploy tells search engines which pages changed only if it can read the
// sitemap that is live, and the site's edge refuses Python's default
// User-Agent. hooks/indexnow_test.py serves a sitemap that behaves the same way,
// so a request that names itself badly fails here and not silently in a deploy.
func TestIndexNowHookReadsTheLiveSitemap(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python is required to exercise the IndexNow hook")
	}
	cmd := exec.Command(python, "-I", "indexnow_test.py")
	cmd.Dir = "../../hooks"
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("IndexNow hook tests: %v\n%s", err, output)
	}
}

// The price on the Cloud pages is whatever the Cloud site states, read when the
// site is built. hooks/cloud_test.py holds the reader to one monthly
// per-controller price and to leaving the figure out otherwise, because a wrong
// price on a marketing page is worse than none.
func TestCloudPriceHookReadsOnePriceOrNone(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python is required to exercise the Cloud price hook")
	}
	cmd := exec.Command(python, "-I", "cloud_test.py")
	cmd.Dir = "../../hooks"
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Cloud price hook tests: %v\n%s", err, output)
	}
}

// A deploy reaches the site's edge a few seconds after it is reported done, and
// the check that follows it failed seven good deploys for that. The test serves
// an edge that is late, caches what it answered, or never changes at all.
func TestTheLiveSiteCheckWaitsForTheEdgeToTakeADeploy(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python is required to exercise the live site check")
	}
	cmd := exec.Command(python, "-I", "check_live_test.py")
	cmd.Dir = "../../hooks/tests"
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("live site check tests: %v\n%s", err, output)
	}
}
