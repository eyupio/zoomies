package controller

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/store"
)

// look works the list out on a controller and returns the problem with a code, or
// nil when it is not on it.
func look(t *testing.T, h *harness, c *Controller, code string) *Problem {
	t.Helper()
	ps, err := c.Problems(h.ctx)
	if err != nil {
		t.Fatalf("Problems: %v", err)
	}
	if i := slices.IndexFunc(ps, func(p Problem) bool { return p.Code == code }); i >= 0 {
		return &ps[i]
	}
	return nil
}

// watch looks at the list every two minutes for a while, which is what the
// housekeeping tick does with nobody's browser open.
func watch(t *testing.T, h *harness, c *Controller, d time.Duration) {
	t.Helper()
	for ; d > 0; d -= 2 * time.Minute {
		h.advance(2 * time.Minute)
		if _, err := c.Problems(h.ctx); err != nil {
			t.Fatalf("Problems: %v", err)
		}
	}
}

func (h *harness) unhealthyInstallation(id, why string) {
	h.t.Helper()
	if err := h.st.SetInstallationHealth(h.ctx, id, why); err != nil {
		h.t.Fatalf("SetInstallationHealth: %v", err)
	}
}

func (h *harness) account(name string) *store.User {
	h.t.Helper()
	u := &store.User{Username: name, Role: store.RoleViewer}
	if err := h.st.CreateUser(h.ctx, u); err != nil {
		h.t.Fatalf("CreateUser: %v", err)
	}
	return u
}

func (h *harness) dismissals(u *store.User) []store.ProblemDismissal {
	h.t.Helper()
	got, err := h.st.ProblemDismissals(h.ctx, u.ID)
	if err != nil {
		h.t.Fatalf("ProblemDismissals: %v", err)
	}
	return got
}

// A dismissal says "I have read this one". With every tab closed nobody saw a
// fault clear, so the same fault weeks later was still hidden and the Overview
// said that everything was running. The controller is always looking, so it is
// what says whether this is the time that was read or another.
func TestAFaultThatClearsAndComesBackIsRaisedAfresh(t *testing.T) {
	h := newHarness(t)
	inst := h.installation()
	h.unhealthyInstallation(inst.ID, "the App is not installed on acme")

	first := look(t, h, h.c, "installation.unhealthy")
	if first == nil || first.RaisedAt == nil {
		t.Fatalf("the problem does not say when it was raised: %+v", first)
	}
	watch(t, h, h.c, 20*time.Minute)
	if again := look(t, h, h.c, "installation.unhealthy"); again == nil || !again.RaisedAt.Equal(*first.RaisedAt) {
		t.Fatalf("a problem that never cleared was raised at %v and then at %v", first.RaisedAt, again)
	}

	// A minute's gap is a flicker, and is not news.
	h.unhealthyInstallation(inst.ID, "")
	watch(t, h, h.c, 2*time.Minute)
	h.unhealthyInstallation(inst.ID, "the App is not installed on acme")
	if again := look(t, h, h.c, "installation.unhealthy"); again == nil || !again.RaisedAt.Equal(*first.RaisedAt) {
		t.Fatalf("a flicker of two minutes was a new problem: %v and then %v", first.RaisedAt, again)
	}

	h.unhealthyInstallation(inst.ID, "")
	watch(t, h, h.c, 10*time.Minute)
	h.unhealthyInstallation(inst.ID, "the App is not installed on acme")
	if again := look(t, h, h.c, "installation.unhealthy"); again == nil || !again.RaisedAt.After(*first.RaisedAt) {
		t.Fatalf("a fault that cleared and came back is still the one raised at %v", first.RaisedAt)
	}
}

// An upgrade restarts the controller. If that made every standing problem new,
// each release would bring back everything everybody had put away. The other half
// is that much of the list is worked out from what the loops have seen since the
// start, so a problem missing from the first few minutes has not cleared.
func TestARestartDoesNotMakeAStandingProblemNew(t *testing.T) {
	h := newHarness(t)
	inst := h.installation()
	h.unhealthyInstallation(inst.ID, "gone")
	first := look(t, h, h.c, "installation.unhealthy")

	c := h.restart()
	h.unhealthyInstallation(inst.ID, "")
	watch(t, h, c, 10*time.Minute)
	h.unhealthyInstallation(inst.ID, "gone")
	again := look(t, h, c, "installation.unhealthy")
	if again == nil || again.RaisedAt == nil || !again.RaisedAt.Equal(*first.RaisedAt) {
		t.Fatalf("raised at %v before the restart and %+v after it", first.RaisedAt, again)
	}
}

// The dismissals an account had before the controller stamped them are standing
// decisions. An upgrade that dropped them, or that filed the alert under another
// name and left them behind, would ask everybody everything again at once.
func TestDismissalsFromBeforeTheUpgradeStillHold(t *testing.T) {
	h := newHarness(t)
	inst := h.installation()
	h.unhealthyInstallation(inst.ID, "gone")
	pool := h.pool(inst, "x64")
	r := h.runnerRow(pool, h.host("h1"), store.RunnerProvisioning)
	if _, err := h.st.FailRunner(h.ctx, r.ID, "manifest unknown", store.FaultImage); err != nil {
		t.Fatal(err)
	}
	u := h.account("alice")
	until := h.c.Now().Add(6 * time.Hour)
	if err := h.st.ApplyProblemDismissals(h.ctx, u.ID, []store.ProblemDismissal{
		{Key: "installation.unhealthy|installation|" + inst.ID + "||", Severity: "error", DismissedAt: h.c.Now()},
		{Key: "runners.failed|runner|" + r.ID + "||", Severity: "warning", DismissedAt: h.c.Now()},
		{Key: "host.unhealthy|host|long_gone||", Severity: "error", DismissedAt: h.c.Now()},
		{Key: "pool.no_capacity|pool|" + pool.ID + "||", Severity: "error", DismissedAt: h.c.Now(), Until: &until},
		{Key: "type:host.unhealthy", Severity: "error", DismissedAt: h.c.Now(), Until: &until},
	}, nil, 100); err != nil {
		t.Fatal(err)
	}

	standing, failed := look(t, h, h.c, "installation.unhealthy"), look(t, h, h.c, "runners.failed")
	held := map[string]store.ProblemDismissal{}
	for _, d := range h.dismissals(u) {
		held[d.Key] = d
	}
	for _, p := range []*Problem{standing, failed} {
		d, ok := held[p.Key]
		if !ok || d.RaisedAt == nil || !d.RaisedAt.Equal(*p.RaisedAt) {
			t.Errorf("the dismissal of %s (%s) was not carried over: %+v", p.Code, p.Key, held)
		}
	}
	if len(held) != 5 {
		t.Errorf("held %d dismissals straight after the upgrade, want all 5: %+v", len(held), held)
	}

	// Long enough on, what is not reported has cleared, and its dismissal goes.
	// A snooze stays: the person chose how long.
	watch(t, h, h.c, 30*time.Minute)
	keys := []string{}
	for _, d := range h.dismissals(u) {
		keys = append(keys, d.Key)
	}
	slices.Sort(keys)
	want := []string{standing.Key, failed.Key, "pool.no_capacity|pool|" + pool.ID + "||", "type:host.unhealthy"}
	slices.Sort(want)
	if !slices.Equal(keys, want) {
		t.Errorf("held %q, want %q", keys, want)
	}
}

// Somebody who was away while a fault cleared and came back has not read the
// second one.
func TestADismissalIsDroppedOnceItsFaultHasClearedAndComeBack(t *testing.T) {
	h := newHarness(t)
	inst := h.installation()
	h.unhealthyInstallation(inst.ID, "gone")
	p := look(t, h, h.c, "installation.unhealthy")
	u := h.account("alice")
	if err := h.st.ApplyProblemDismissals(h.ctx, u.ID, []store.ProblemDismissal{
		{Key: p.Key, Severity: "error", DismissedAt: h.c.Now(), RaisedAt: p.RaisedAt},
	}, nil, 100); err != nil {
		t.Fatal(err)
	}
	watch(t, h, h.c, 20*time.Minute)
	if got := h.dismissals(u); len(got) != 1 {
		t.Fatalf("a dismissal of a standing problem was dropped: %+v", got)
	}
	h.unhealthyInstallation(inst.ID, "")
	watch(t, h, h.c, 12*time.Minute)
	if got := h.dismissals(u); len(got) != 0 {
		t.Fatalf("still holding a dismissal of a fault that cleared: %+v", got)
	}
}

// The list is only worked out when somebody asks for it, so with every browser
// closed nothing would notice that a fault had cleared.
func TestTheListIsLookedAtWithNobodyWatching(t *testing.T) {
	h := newHarness(t)
	inst := h.installation()
	h.unhealthyInstallation(inst.ID, "gone")
	var last housekeeping
	h.c.housekeep(h.ctx, &last)
	spells, err := h.st.ProblemSpells(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := spells["installation.unhealthy|installation|"+inst.ID+"||"]; !ok {
		t.Fatalf("no housekeeping tick looked at the problems: %v", spells)
	}
}

// Each of these is one fault with an example attached. Filed under the example,
// one more failed runner was a different problem, and the alert somebody had put
// away was back a minute later.
func TestAnotherExampleOfTheSameFaultIsTheSameProblem(t *testing.T) {
	h := newHarness(t)
	inst, pool, host := h.fleet()
	fail := func(kind store.FaultKind) {
		t.Helper()
		h.advance(time.Second)
		r := h.runnerRow(pool, host, store.RunnerProvisioning)
		if _, err := h.st.FailRunner(h.ctx, r.ID, "it did not start", kind); err != nil {
			t.Fatal(err)
		}
	}
	fail(store.FaultImage)
	before := look(t, h, h.c, "runners.failed")
	fail(store.FaultImage)
	after := look(t, h, h.c, "runners.failed")
	if before.Key != after.Key || !before.RaisedAt.Equal(*after.RaisedAt) {
		t.Errorf("a second runner failing the same way changed the problem from %q to %q", before.Key, after.Key)
	}

	// Another kind of failure is other news, and says so beside the first.
	fail(store.FaultRegistration)
	var kinds []string
	for _, p := range h.problemsOf(t, "runners.failed") {
		kinds = append(kinds, p.Key)
		if strings.Contains(p.Title, "registration") && !strings.HasPrefix(p.Title, "1 runner") {
			t.Errorf("title = %q, want it to count the runners of its own kind", p.Title)
		}
	}
	if len(kinds) != 2 || kinds[0] == kinds[1] || !slices.Contains(kinds, before.Key) {
		t.Errorf("two kinds of failure are %q, want one problem each", kinds)
	}

	// The step a job keeps failing at, however many runs have failed there.
	for i := range 3 {
		seedJob(t, h, inst.ID, int64(100+i), "generate", "failure", time.Duration(i+2)*20*time.Minute, 20*time.Second, "upload")
	}
	failing := look(t, h, h.c, "jobs.workflow_failing")
	seedJob(t, h, inst.ID, 200, "generate", "failure", time.Minute, 20*time.Second, "upload")
	if again := look(t, h, h.c, "jobs.workflow_failing"); failing == nil || again == nil || again.Key != failing.Key {
		t.Errorf("one more failed run changed the problem from %+v to %+v", failing, again)
	}
}

// A key is stored for each account and the API takes one of up to 300 bytes, so a
// problem named by something long has to fit, and two of them have to differ.
func TestAProblemsKeyFitsWhatADismissalMayHold(t *testing.T) {
	long := strings.Repeat("a", 400)
	a := problemKey(Problem{Code: "jobs.duration_regressed", TargetKind: "job", TargetID: long + "1"})
	b := problemKey(Problem{Code: "jobs.duration_regressed", TargetKind: "job", TargetID: long + "2"})
	if len(a) > 300 || a == b {
		t.Errorf("keys %q and %q", a, b)
	}
}

// The counts in a title move with every pass, and the settings that share a code
// and a target differ only in their titles.
func TestATitleIsPartOfAKeyOnlyWhereNothingElseTellsTwoApart(t *testing.T) {
	key := func(code, title string) string {
		return problemKey(Problem{Code: code, TargetKind: "pool", TargetID: "pool_x64", Title: title})
	}
	if key("pool.no_capacity", "21 jobs waiting") != key("pool.no_capacity", "22 jobs waiting") {
		t.Error("the queue's length is part of the problem's name")
	}
	for _, code := range []string{"pool.dangerous", "host.limits_unenforceable", "host.shared_folder_unmounted", "backup.remote_plaintext"} {
		if key(code, "one") == key(code, "another") {
			t.Errorf("two %s problems share a key", code)
		}
	}
}
