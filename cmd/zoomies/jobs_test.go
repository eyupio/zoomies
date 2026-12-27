package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/eyupio/zoomies/internal/store"
)

// `jobs get` is the page somebody opens when a job did not do what they
// expected, so it has to carry the whole story: what the job was, where it got
// to, why it is there, and what happened along the way.
func TestJobsGetCarriesTheWholeStory(t *testing.T) {
	srv := jsonRoutes(t, map[string]string{
		"/api/v1/jobs/job_1": `{
			"id":"job_1","repo":"acme/widgets","workflow":"CI","job_name":"build",
			"head_branch":"main","run_attempt":2,"state":"completed","conclusion":"failure",
			"labels":["zoomies-4vcpu"],"matched":true,"pool_name":"zoomies-4vcpu",
			"runner_name":"zoomies-abc","queued_at":"2025-01-01T00:00:00Z",
			"started_at":"2025-01-01T00:00:10Z","completed_at":"2025-01-01T00:05:00Z",
			"queue_wait_ms":10000,"duration_ms":290000,
			"failed_step":{"number":4,"name":"go test ./..."},
			"html_url":"https://github.com/acme/widgets/actions/runs/1",
			"steps":[
				{"number":1,"name":"Set up job","status":"completed","conclusion":"success",
				 "started_at":"2025-01-01T00:00:10Z","completed_at":"2025-01-01T00:00:12Z"},
				{"number":4,"name":"go test ./...","status":"completed","conclusion":"failure"}]}`,
		"/api/v1/jobs/job_1/events": `{"items":[
			{"at":"2025-01-01T00:00:00Z","source":"webhook","message":"queued"},
			{"at":"2025-01-01T00:00:10Z","source":"runner","message":"picked up by zoomies-abc"}],"total":2}`,
		"/api/v1/jobs/job_1/explanation": `{"summary":"This job failed in its own steps.",
			"detail":"The runner was healthy throughout.","fix":"Look at step 4."}`,
	})

	out, _ := runCLI(t, "jobs", "get", "job_1", "--url", srv.URL)

	for _, want := range []string{"acme/widgets", "CI", "build", "main", "zoomies-abc"} {
		if !strings.Contains(out, want) {
			t.Errorf("jobs get must show %q:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "step 4, go test ./...") {
		t.Errorf("the step it failed at must be shown:\n%s", out)
	}
	if !strings.Contains(out, "https://github.com/acme/widgets/actions/runs/1") {
		t.Errorf("the link back to GitHub must be shown:\n%s", out)
	}
	// The reason comes from the controller, which can see the scheduler and the
	// host; the CLI reasoning from the job row alone used to get this wrong.
	for _, want := range []string{"This job failed in its own steps.", "The runner was healthy", "Fix:"} {
		if !strings.Contains(out, want) {
			t.Errorf("the explanation must be shown, including %q:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "Steps") || !strings.Contains(out, "Set up job") {
		t.Errorf("the steps must be shown:\n%s", out)
	}
	if !strings.Contains(out, "Timeline") || !strings.Contains(out, "picked up by zoomies-abc") {
		t.Errorf("the timeline must be shown:\n%s", out)
	}
}

// A job whose runner stopped under it did not fail in its own steps, and
// saying so is the difference between an operator debugging their workflow and
// an operator looking at their fleet.
func TestJobsGetMarksARunnerThatWasLost(t *testing.T) {
	srv := jsonRoutes(t, map[string]string{
		"/api/v1/jobs/job_1": `{"id":"job_1","repo":"acme/widgets","workflow":"CI",
			"job_name":"build","state":"completed","conclusion":"failure",
			"runner_fault":"the host stopped answering while this job was running",
			"queued_at":"2025-01-01T00:00:00Z"}`,
		"/api/v1/jobs/job_1/events":      `{"items":[],"total":0}`,
		"/api/v1/jobs/job_1/explanation": `{}`,
	})

	out, _ := runCLI(t, "jobs", "get", "job_1", "--url", srv.URL)

	if !strings.Contains(out, "runner lost") {
		t.Errorf("a lost runner must be labelled:\n%s", out)
	}
	if !strings.Contains(out, "the host stopped answering") {
		t.Errorf("the fault itself must be shown:\n%s", out)
	}
	// Nothing to say is said by saying nothing.
	if strings.Contains(out, "Steps") || strings.Contains(out, "Timeline") {
		t.Errorf("empty sections were printed:\n%s", out)
	}
}

// The list has room for one phrase about a job that went wrong, and it has to
// be the one that says where to look.
func TestFailureWhyPicksTheOnePhraseThatFits(t *testing.T) {
	lost := jobItem{RunnerFault: "the host stopped answering",
		FailedStep: &jobStep{Number: 4, Name: "go test ./..."}}
	// A job whose runner vanished mid-step has both, and the runner is the
	// bigger fact: the step did not fail, it was interrupted.
	if got := failureWhy(lost); got != "runner lost" {
		t.Errorf("failureWhy = %q, want runner lost", got)
	}

	failed := jobItem{FailedStep: &jobStep{Number: 4, Name: "go test ./..."}}
	if got := failureWhy(failed); got != "go test ./..." {
		t.Errorf("failureWhy = %q, want the step's name", got)
	}

	// A job that went fine has nothing to say in that column.
	if got := failureWhy(jobItem{}); got != "" {
		t.Errorf("failureWhy = %q, want nothing", got)
	}
}

// An attempt number is only interesting once it exists; a zero would read as
// "attempt zero" rather than "GitHub did not say".
func TestAttemptShowsADashUntilThereIsOne(t *testing.T) {
	for in, want := range map[int]string{0: "--", -1: "--", 1: "1", 3: "3"} {
		if got := attempt(in); got != want {
			t.Errorf("attempt(%d) = %q, want %q", in, got, want)
		}
	}
}

// The two filters an operator reaches for when somebody says CI is flaky, and
// the category that turns a column of "runner lost" into something to act on.
// They are sent as the API's own keys, so the terminal and the address bar ask
// for the same thing.
func TestJobsListSendsTheFaultFiltersTheAPIUnderstands(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[{"id":"job_1","repo":"acme/widgets","workflow":"CI",
			"job_name":"build","state":"completed","conclusion":"failure","matched":true,
			"fault_kind":"out_of_memory","fault_domain":"fleet",
			"runner_fault":"runner zoomies-a stopped: out of memory",
			"queued_at":"2025-01-01T00:00:00Z"}],"total":1}`))
	}))
	t.Cleanup(srv.Close)

	out, _ := runCLI(t, "jobs", "list", "--ours", "--url", srv.URL)
	if len(asked) != 1 || !strings.Contains(asked[0], "faulted=true") {
		t.Fatalf("--ours sent %v, want faulted=true", asked)
	}
	// The category rather than "runner lost" in the why column: a column read
	// downwards wants the word that differs between rows.
	if !strings.Contains(out, "out of memory") {
		t.Errorf("the why column does not carry the category:\n%s", out)
	}

	asked = nil
	if _, _ = runCLI(t, "jobs", "list", "--theirs", "--url", srv.URL); len(asked) != 1 ||
		!strings.Contains(asked[0], "workflow_failed=true") {
		t.Fatalf("--theirs sent %v, want workflow_failed=true", asked)
	}

	asked = nil
	if _, _ = runCLI(t, "jobs", "list", "--fault", "out_of_memory", "--url", srv.URL); len(asked) != 1 ||
		!strings.Contains(asked[0], "fault=out_of_memory") {
		t.Fatalf("--fault sent %v, want fault=out_of_memory", asked)
	}
}

// The --fault help is where an operator learns which categories there are, and
// it used to keep a copy of them by hand: it named nine of the eleven the
// controller accepts, so backend_busy and container_conflict were filters
// nobody could find from the command. It reads the store's closed set now, and
// this holds it to every kind in it.
func TestJobsListFaultHelpNamesEveryCategoryTheControllerAccepts(t *testing.T) {
	e, _, errOut := newTestEnv(t)
	if code := dispatch(context.Background(), e, []string{"jobs", "list", "--help"}); code != exitOK {
		t.Fatalf("exit code = %d, want 0\n%s", code, errOut)
	}
	// The examples below the flags use --fault too, so the flag's own line is
	// the one to read, not the whole help.
	var line string
	for _, l := range strings.Split(errOut.String(), "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "--fault ") {
			line = l
			break
		}
	}
	if line == "" {
		t.Fatalf("jobs list --help has no --fault flag:\n%s", errOut)
	}
	for _, kind := range store.FaultKinds() {
		if !strings.Contains(line, string(kind)) {
			t.Errorf("--fault help does not name %q, which the controller accepts:\n%s", kind, line)
		}
	}
}

// --ours and --theirs ask for opposite halves of one list, so asking for both
// is a mistake worth catching here rather than sending a request the server
// will refuse.
func TestJobsListRefusesBothHalvesOfTheFailedList(t *testing.T) {
	e, _, errOut := newTestEnv(t)
	if code := dispatch(context.Background(), e,
		[]string{"jobs", "list", "--ours", "--theirs", "--url", "http://127.0.0.1:1"}); code == exitOK {
		t.Fatal("asking for both halves was accepted")
	}
	if !strings.Contains(errOut.String(), "opposite halves") {
		t.Errorf("the refusal does not say why:\n%s", errOut.String())
	}
}

// The remedy for a job the fleet broke, at the terminal. GitHub makes a new
// attempt of the run rather than reviving the job, so the output names the run
// to look in.
func TestJobsRerunAsksGitHubAndNamesTheRunItArrivesIn(t *testing.T) {
	var method, path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"accepted":true,"run_id":4301,"fault_domain":"fleet"}`))
	}))
	t.Cleanup(srv.Close)

	out, _ := runCLI(t, "jobs", "rerun", "job_1", "--url", srv.URL)
	if method != http.MethodPost || path != "/api/v1/jobs/job_1/rerun" {
		t.Fatalf("asked %s %s, want POST the rerun route", method, path)
	}
	if !strings.Contains(out, "4301") {
		t.Errorf("the output does not name the run being re-run:\n%s", out)
	}
	// Whose failure it was, because it decides whether anybody here has
	// something to fix before the re-run is worth spending.
	if !strings.Contains(out, "fleet's rather than the workflow's") {
		t.Errorf("the output does not say whose failure it was:\n%s", out)
	}
}

// A job an operator removed from the queue is still `queued` to GitHub,
// because Zoomies cannot unqueue one. The CLI used to print it as ordinary
// waiting work, so `zoomies jobs list --state queued` disagreed with the queue
// depth `zoomies status` prints from the same fleet.
func TestJobsSayWhatAnOperatorDidToTheQueue(t *testing.T) {
	srv := jsonRoutes(t, map[string]string{
		"/api/v1/jobs": `{"items":[
			{"id":"job_1","repo":"acme/widgets","workflow":"CI","job_name":"build",
			 "state":"queued","matched":true,"pool_name":"linux","provisioning":"deleted",
			 "queued_at":"2025-01-01T00:00:00Z"},
			{"id":"job_2","repo":"acme/widgets","workflow":"CI","job_name":"lint",
			 "state":"queued","matched":true,"pool_name":"linux","provisioning":"paused",
			 "queued_at":"2025-01-01T00:00:00Z"},
			{"id":"job_3","repo":"acme/widgets","workflow":"CI","job_name":"vet",
			 "state":"queued","matched":true,"pool_name":"linux",
			 "queued_at":"2025-01-01T00:00:00Z"}],"total":3}`,
	})

	out, _ := runCLI(t, "jobs", "list", "--state", "queued", "--url", srv.URL)
	for _, want := range []string{"removed from queue", "paused"} {
		if !strings.Contains(out, want) {
			t.Errorf("a listing must say %q beside the job it applies to:\n%s", want, out)
		}
	}
	// The untouched job is not annotated: the ordinary case stays quiet, the
	// way an unmatched job's "(no pool)" note does.
	line := ""
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "vet") {
			line = l
		}
	}
	if line == "" || strings.Contains(line, "(") {
		t.Errorf("a job nobody has touched carries no note:\n%s", out)
	}
}

// `jobs get` says the ordinary case out loud, because a blank row reads as
// "nothing is known" rather than "nothing was done".
func TestJobsGetNamesTheQueueStatus(t *testing.T) {
	for _, tc := range []struct {
		name string
		job  string
		want string
	}{
		{"removed", `"state":"queued","provisioning":"deleted"`, "removed from the queue"},
		// A cancelled run pauses its queued jobs, so the cancellation has to
		// win: an operator told their own cancellation was a pause would go
		// looking for the Resume that undoes it.
		{"cancelling", `"state":"queued","provisioning":"paused","cancel_requested_at":"2025-01-01T00:01:00Z"`, "cancelling"},
		{"cancelling while running", `"state":"in_progress","cancel_requested_at":"2025-01-01T00:01:00Z"`, "cancelling"},
		{"cancelled and concluded", `"state":"completed","conclusion":"cancelled","cancel_requested_at":"2025-01-01T00:01:00Z"`, "queue status  -"},
		{"paused", `"state":"queued","provisioning":"paused"`, "paused"},
		{"expedited", `"state":"queued","provision_now":true`, "expedited"},
		{"ready", `"state":"queued"`, "ready"},
		// Once something has run it, what was done to its demand is history.
		{"finished", `"state":"completed","provisioning":"deleted"`, "queue status  -"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := jsonRoutes(t, map[string]string{
				"/api/v1/jobs/job_1": `{"id":"job_1","repo":"acme/widgets","job_name":"build",` +
					tc.job + `,"queued_at":"2025-01-01T00:00:00Z"}`,
				"/api/v1/jobs/job_1/events":      `{"items":[],"total":0}`,
				"/api/v1/jobs/job_1/explanation": `{"summary":"."}`,
			})
			out, _ := runCLI(t, "jobs", "get", "job_1", "--url", srv.URL)
			if !strings.Contains(squash(out), squash(tc.want)) {
				t.Errorf("jobs get must say %q:\n%s", tc.want, out)
			}
		})
	}
}

// squash collapses runs of spaces so a table's column padding does not decide
// whether an assertion about its text passes.
func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

// `jobs stats` is the release comparison at the terminal: one call, one row per
// group, and "-" where nothing could be measured rather than a 0ms that reads
// as an answer.
func TestJobsStatsShowsAGroupPerReleaseAndSendsItsFilters(t *testing.T) {
	var got map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		_, _ = w.Write([]byte(`{"since":"2026-08-30T00:00:00Z","until":"2026-09-29T00:00:00Z","group_by":["controller_version"],
			"notes":["Duration percentiles leave out cancelled and skipped jobs."],"truncated":false,"groups":[
			{"keys":{"controller_version":"v1.2.0"},"count":40,"succeeded":36,"failed":4,"cancelled":0,"fleet_failed":3,"fleet_failure_rate":0.075,
			 "duration":{"samples":40,"p50_ms":61000,"p95_ms":190000},"queue_wait":{"samples":40,"p50_ms":4000,"p95_ms":22000},"startup":{"samples":0,"p50_ms":null,"p95_ms":null}},
			{"keys":{"controller_version":"unknown"},"count":2,"succeeded":2,"failed":0,"cancelled":0,"fleet_failed":0,"fleet_failure_rate":0,
			 "duration":{"samples":2,"p50_ms":1000,"p95_ms":1000},"queue_wait":{"samples":2,"p50_ms":1000,"p95_ms":1000},"startup":{"samples":0,"p50_ms":null,"p95_ms":null}}]}`))
	}))
	t.Cleanup(srv.Close)

	out, _ := runCLI(t, "jobs", "stats", "--group-by", "controller_version", "--since", "30d", "--hosted=false",
		"--job-name", "test (ubuntu, 3.12)", "--url", srv.URL)

	if g := got["group_by"]; len(g) != 1 || g[0] != "controller_version" {
		t.Errorf("group_by = %v", g)
	}
	if got["hosted"][0] != "false" || got["job_name"][0] != "test (ubuntu, 3.12)" || got["since"][0] == "" {
		t.Errorf("filters not sent as given: %v", got)
	}
	for _, want := range []string{"v1.2.0", "unknown", "7.5", "1m1s", "3m10s", "cancelled and skipped"} {
		if !strings.Contains(out, want) {
			t.Errorf("jobs stats must show %q:\n%s", want, out)
		}
	}
}

func TestJobsListSendsTheNewFiltersAndPrintsTheCursor(t *testing.T) {
	var got map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		_, _ = w.Write([]byte(`{"items":[{"id":"job_1","repo":"acme/widgets","workflow":"CI","job_name":"build","state":"completed",
			"conclusion":"success","matched":true,"queued_at":"2026-09-01T00:00:00Z"}],"total":9,"limit":1,"offset":0,"next":"CURSOR123"}`))
	}))
	t.Cleanup(srv.Close)

	out, _ := runCLI(t, "jobs", "list", "--controller-version", "v1.3.3", "--host-id", "host_1", "--hosted", "true",
		"--until", "7d", "--before", "PREV", "--url", srv.URL)
	if got["controller_version"][0] != "v1.3.3" || got["host_id"][0] != "host_1" || got["hosted"][0] != "true" ||
		got["before"][0] != "PREV" || got["until"][0] == "" {
		t.Errorf("filters not sent: %v", got)
	}
	if !strings.Contains(out, "--before CURSOR123") {
		t.Errorf("the next cursor must be printed:\n%s", out)
	}

	raw, _ := runCLI(t, "jobs", "list", "--output", "json", "--include-steps=false", "--url", srv.URL)
	if got["include_steps"][0] != "false" || !strings.Contains(raw, "CURSOR123") {
		t.Errorf("--output json must carry include_steps=false (%v) and the cursor:\n%s", got["include_steps"], raw)
	}
	e, _, errOut := newTestEnv(t)
	if code := dispatch(context.Background(), e, []string{"jobs", "list", "--hosted", "maybe", "--url", srv.URL}); code != exitUsage ||
		!strings.Contains(errOut.String(), "true or false") {
		t.Errorf("a bad --hosted must be refused as a usage error, got %d: %s", code, errOut.String())
	}
}

// --attention is the question the Overview's failures panel and the Jobs page's
// "Needs attention" view ask, put to the terminal. The CLI sends it as the
// API's one parameter and nothing beside it: composing the failed filter with
// it here would be the half-answer the parameter exists to prevent.
func TestJobsListAsksForTheFailuresStillWaitingOnAPerson(t *testing.T) {
	var got map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		_, _ = w.Write([]byte(`{"items":[{"id":"job_1","repo":"acme/widgets","workflow":"CI","job_name":"build","state":"completed",
			"conclusion":"failure","matched":true,"queued_at":"2026-09-01T00:00:00Z"}],"total":1}`))
	}))
	t.Cleanup(srv.Close)

	out, _ := runCLI(t, "jobs", "list", "--attention", "--url", srv.URL)
	if len(got["attention"]) != 1 || got["attention"][0] != "true" || len(got["failed"]) != 0 {
		t.Errorf("--attention sent %v, want attention=true on its own", got)
	}
	if !strings.Contains(out, "build") {
		t.Errorf("the failure it answered with is not listed:\n%s", out)
	}

	if _, _ = runCLI(t, "jobs", "list", "--url", srv.URL); len(got["attention"]) != 0 {
		t.Errorf("a plain listing asked for the attention view: %v", got)
	}
}

// Triage at the terminal is the same two routes the Jobs page presses: marking
// a failure as known is a POST and taking it back a DELETE, on one address. Each
// says what it did and, for the first, what it did not do, because a failure
// marked as known is still failed.
func TestJobsAcknowledgeAndReopenAreTheTriageRoutes(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"job_1","conclusion":"failure","acknowledged_at":"2026-09-01T00:00:00Z"}`))
	}))
	t.Cleanup(srv.Close)

	out, _ := runCLI(t, "jobs", "acknowledge", "job_1", "--url", srv.URL)
	if !strings.Contains(out, "Marked as known") || !strings.Contains(out, "a re-run that passes is what settles it") {
		t.Errorf("acknowledging does not say what it did, or that it settled nothing:\n%s", out)
	}
	out, _ = runCLI(t, "jobs", "reopen", "job_1", "--url", srv.URL)
	if !strings.Contains(out, "Back in the failures needing attention") {
		t.Errorf("reopening does not say what it did:\n%s", out)
	}
	if want := []string{"POST /api/v1/jobs/job_1/acknowledge", "DELETE /api/v1/jobs/job_1/acknowledge"}; !slices.Equal(seen, want) {
		t.Errorf("asked %v, want %v", seen, want)
	}

	// A script reads the job the route answered with, not a sentence.
	raw, _ := runCLI(t, "jobs", "acknowledge", "job_1", "--output", "json", "--url", srv.URL)
	if !strings.Contains(raw, `"acknowledged_at"`) || strings.Contains(raw, "Marked as known") {
		t.Errorf("--output json must be the job and nothing else:\n%s", raw)
	}

	// Without a job there is nothing to mark.
	e, _, errOut := newTestEnv(t)
	if code := dispatch(context.Background(), e, []string{"jobs", "acknowledge", "--url", srv.URL}); code != exitUsage ||
		!strings.Contains(errOut.String(), "job ID") {
		t.Errorf("acknowledging nothing must be a usage error that asks for a job ID, got %d: %s", code, errOut.String())
	}
}
