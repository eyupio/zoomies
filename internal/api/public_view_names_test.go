package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/eyupio/zoomies/internal/agent"
	"github.com/eyupio/zoomies/internal/auth"
	"github.com/eyupio/zoomies/internal/hosttune"
	"github.com/eyupio/zoomies/internal/store"
)

// A public view promises to say nothing about the people who run the fleet, and
// a username is also half of a sign-in. Deciding something puts a name on the
// thing decided about, so here one distinctively named person decides as much as
// one person can, and then every route a visitor reaches is read for the name.
// The same routes are read by a signed-in viewer, who is owed it, so that a
// route which stopped carrying the name for everybody would be noticed.
func TestNoRouteAVisitorReachesNamesThePeopleWhoRunTheFleet(t *testing.T) {
	s := newKennelStack(t, publicView)
	pool, host, prov := s.pool(s.inst, "linux-names"), s.host("vm-names"), s.provider("proxmox-lab")
	idle := s.runner(pool, host, store.RunnerIdle)
	failed, busy := s.failedJobOn(t, pool, host)
	ids := fixtureIDs{installation: s.inst.ID, pool: pool.ID, runner: idle.ID, host: host.ID, job: failed.ID,
		provider: prov.ID, machine: s.machine(prov, "zoomies-mach-names").ID}
	person, cookie := s.user(staffName, store.RoleAdmin)
	act := func(method, path string, body any, want int) {
		t.Helper()
		s.do(request{method: method, path: path, body: body, cookie: cookie}).mustStatus(t, want, method+" "+path)
	}

	act(http.MethodPut, "/api/v1/size-pins", map[string]any{"repo": "acme/widgets", "class": "large"}, http.StatusOK)
	s.waive(s.rebuilt, cookie, waiverBody(publicOnFleet, goodReason)).mustStatus(t, http.StatusOK, "waiving a finding")
	s.setTracking(s.quiet, request{cookie: cookie}, stop(sandboxReason)).mustStatus(t, http.StatusOK, "stopping the tracking")

	// One acceptance that holds, and one that ended because what the check
	// reads has changed since.
	accepted, ended := s.acceptanceHost("accepted"), s.acceptanceHost("ended")
	for _, host := range []*store.Host{accepted, ended} {
		act(http.MethodPut, "/api/v1/hosts/"+host.ID+"/check-acceptances", acceptBody("docker.logs"), http.StatusOK)
	}
	if _, err := s.ctrl.Heartbeat(s.ctx, ended.ID, agent.HeartbeatRequest{ProtocolVersion: agent.ProtocolVersion,
		Doctor: &hosttune.Report{CheckedAt: s.ctrl.Now(), OS: "linux", Distro: "ubuntu 24.04", Results: []hosttune.Result{
			{ID: "docker.logs", Title: "Docker log rotation", Tier: hosttune.Safe, Status: hosttune.Warn, Current: "rotation of 1 GiB", Recommended: "10m x 3"},
		}}}); err != nil {
		t.Fatal(err)
	}

	act(http.MethodPost, "/api/v1/jobs/"+failed.ID+"/acknowledge", nil, http.StatusOK)
	act(http.MethodPost, "/api/v1/runners/"+ids.runner+"/drain", nil, http.StatusAccepted)
	act(http.MethodDelete, "/api/v1/runners/"+busy.ID+"?force=true", nil, http.StatusAccepted)
	act(http.MethodPost, "/api/v1/hosts/"+ids.host+"/cordon", map[string]any{"cordoned": true}, http.StatusOK)
	act(http.MethodPost, "/api/v1/providers/"+ids.provider+"/pause", map[string]any{"reason": "costs"}, http.StatusOK)

	// Last, because it needs the fence: a host left behind by a restore.
	left := s.host("left-behind")
	if err := s.st.MarkTransferredHosts(s.ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.st.SetRecoveryFence(s.ctx, true, "restored"); err != nil {
		t.Fatal(err)
	}
	act(http.MethodPost, "/api/v1/recovery/hosts/"+left.ID+"/retire", map[string]any{"confirm_host_id": left.ID}, http.StatusOK)

	paths := []string{
		kennelRepository + s.rebuilt, kennelRepository + s.quiet,
		"/api/v1/hosts/" + accepted.ID, "/api/v1/hosts/" + ended.ID,
		"/api/v1/jobs/" + failed.ID, "/api/v1/jobs/" + failed.ID + "/events",
		"/api/v1/runners/" + busy.ID, "/api/v1/runners/" + busy.ID + "/timeline",
		"/api/v1/runners?state=removed",
	}
	reach := auth.VisitorScopes()
	for _, rt := range routeTable(ids) {
		// The live stream has no end to read to, and shares its narrowing
		// with /events/recent.
		if rt.method != http.MethodGet || rt.path == "/api/v1/events" || slices.Contains(paths, rt.path) {
			continue
		}
		if rt.public || !rt.accountOnly && !rt.visitorDenied && slices.Contains(reach, rt.action.Scope()) {
			paths = append(paths, rt.path)
		}
	}
	who := func(body []byte) int {
		return max(strings.Index(string(body), staffName), strings.Index(string(body), person.ID))
	}
	viewer := s.session(person)
	var named []string
	for _, path := range paths {
		body := s.do(request{method: http.MethodGet, path: path}).body
		if at := who(body); at >= 0 {
			t.Errorf("a visitor reading %s was told who it was: ...%s...", path, body[max(0, at-80):min(len(body), at+40)])
		}
		if who(s.do(request{method: http.MethodGet, path: path, cookie: viewer}).body) >= 0 {
			named = append(named, path)
		}
	}
	for _, path := range []string{
		"/api/v1/size-pins", "/api/v1/kennel/repositories", kennelRepository + s.rebuilt, kennelRepository + s.quiet,
		"/api/v1/hosts", "/api/v1/hosts/" + accepted.ID, "/api/v1/hosts/" + ended.ID, "/api/v1/events/recent",
		"/api/v1/runners", "/api/v1/runners/" + ids.runner, "/api/v1/runners/" + busy.ID + "/timeline", "/api/v1/recovery/hosts",
	} {
		if !slices.Contains(named, path) {
			t.Errorf("%s names nobody to somebody signed in either, so this proved nothing about it", path)
		}
	}
}
