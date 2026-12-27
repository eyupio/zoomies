package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/store"
)

// The capacity map links a moment on a host's chart to the jobs that ran there
// then. Every route that takes the listing's filters takes the window, or a run
// list or a count would answer a wider question than the list beside it.
func TestJobsListTakesAWindowOnWhenJobsWereRunning(t *testing.T) {
	h := newHarness(t)
	pool := h.pool(h.installation(), "linux-x64")
	_, cookie := h.user("viewer", store.RoleViewer)
	now := time.Now().UTC().Truncate(time.Second)
	at := func(d time.Duration) string { return url.QueryEscape(now.Add(-d).Format(time.RFC3339)) }

	h.job(pool, store.JobQueued) // never started
	run := int64(500)
	ran := func(from, to time.Duration) {
		j := h.job(pool, store.JobCompleted)
		run++
		j.GitHubRunID = run
		started, done := now.Add(-from), now.Add(-to)
		j.Conclusion, j.RunnerName, j.QueuedAt, j.StartedAt, j.CompletedAt = "success", "runner", started, &started, &done
		if _, err := h.st.UpsertJob(h.ctx, j); err != nil {
			t.Fatalf("UpsertJob: %v", err)
		}
	}
	ran(3*time.Hour, 30*time.Minute) // began before the window and outlasted it
	ran(50*time.Minute, time.Minute) // began after it closed

	window := "running_since=" + at(2*time.Hour) + "&running_until=" + at(time.Hour)
	for _, path := range []string{"/api/v1/jobs?", "/api/v1/workflow-runs?"} {
		var got page[map[string]any]
		resp := h.do(request{method: http.MethodGet, cookie: cookie, path: path + window})
		resp.mustStatus(t, http.StatusOK, path)
		resp.into(t, &got)
		if got.Total != 1 || len(got.Items) != 1 {
			t.Errorf("%s%s holds %d of %d, want the one job that was running", path, window, len(got.Items), got.Total)
		}
	}
	var stats jobStatsResponse
	resp := h.do(request{method: http.MethodGet, cookie: cookie, path: "/api/v1/jobs/stats?" + window})
	resp.mustStatus(t, http.StatusOK, "statistics of a running window")
	resp.into(t, &stats)
	if len(stats.Groups) != 1 || stats.Groups[0].Count != 1 {
		t.Errorf("statistics counted %+v, want the one job that was running", stats.Groups)
	}
}

func TestJobsListRefusesARunningWindowItCannotRead(t *testing.T) {
	h := newHarness(t)
	_, cookie := h.user("viewer", store.RoleViewer)
	now := time.Now().UTC()
	at := func(d time.Duration) string { return url.QueryEscape(now.Add(-d).Format(time.RFC3339)) }
	for name, tc := range map[string]struct{ query, want string }{
		"an unreadable start":     {"running_since=yesterday", "running_since"},
		"an unreadable end":       {"running_until=soon", "running_until"},
		"an end before the start": {"running_since=" + at(time.Hour) + "&running_until=" + at(2*time.Hour), "start must be before end"},
	} {
		resp := h.do(request{method: http.MethodGet, path: "/api/v1/jobs?" + tc.query, cookie: cookie})
		resp.mustStatus(t, http.StatusBadRequest, name)
		if !strings.Contains(string(resp.body), tc.want) {
			t.Errorf("%s: %s, want it to mention %q", name, resp.body, tc.want)
		}
	}
}
