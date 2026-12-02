package controller

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/github"
	"github.com/eyupio/zoomies/internal/scheduler"
	"github.com/eyupio/zoomies/internal/store"
)

func TestRegistrationAdmissionIsBoundedAndInstallationScoped(t *testing.T) {
	h := newHarness(t)
	if !h.c.admitCredentialMint("one") || h.c.admitCredentialMint("one") {
		t.Fatal("default must admit exactly one mint")
	}
	if !h.c.admitCredentialMint("two") {
		t.Fatal("unrelated installation was blocked")
	}
	h.c.releaseCredentialMint("one")
	h.c.holdGitHub("one", h.c.Now().Add(time.Minute))
	if h.c.admitCredentialMint("one") {
		t.Fatal("held installation admitted")
	}
	h.advance(2 * time.Minute)
	if !h.c.admitCredentialMint("one") {
		t.Fatal("expired hold did not recover")
	}
	h.c.releaseCredentialMint("one")
	h.c.releaseCredentialMint("two")
	if len(h.c.credentialMints) != 0 {
		t.Fatal("admission bookkeeping leaked")
	}
}

func TestRegistrationRateLimitCreatesSharedHold(t *testing.T) {
	for _, ephemeral := range []bool{true, false} {
		h := newHarness(t)
		inst, pool, _ := h.fleet()
		pool.Ephemeral = ephemeral
		reset := h.c.Now().Add(10 * time.Minute)
		h.gh.SetRateLimit(5000, 0, reset)
		pattern := "registration-token"
		if ephemeral {
			pattern = "generate-jitconfig"
		}
		h.gh.SetError(pattern, http.StatusForbidden, "rate limit exceeded")
		_, _, err := h.c.mintCredentials(h.ctx, inst, pool, nil, "limited", "")
		if !errors.Is(err, github.ErrRateLimited) {
			t.Fatalf("mint error: %v", err)
		}
		if !h.c.githubHeld(inst.ID, h.c.Now()) {
			t.Fatal("registration did not hold installation")
		}
		before := h.c.heldInstallations(h.c.Now())[inst.ID]
		if before.Before(reset.Truncate(time.Second)) {
			t.Fatal("hold ignored GitHub reset")
		}
		h.gh.ClearErrors()
		_, _, err = h.c.mintCredentials(h.ctx, inst, pool, nil, "still-held", "")
		if !errors.Is(err, github.ErrRateLimited) {
			t.Fatalf("held mint error: %v", err)
		}
		if after := h.c.heldInstallations(h.c.Now())[inst.ID]; !after.Equal(before) {
			t.Fatal("skipped call extended hold")
		}
	}
}

func TestRegistrationGroupLookupRateLimitPreventsMint(t *testing.T) {
	h := newHarness(t)
	inst, pool, _ := h.fleet()
	h.gh.SetRateLimit(5000, 0, h.c.Now().Add(time.Minute))
	h.gh.SetError("runner-groups", http.StatusForbidden, "rate limit exceeded")
	_, _, err := h.c.mintCredentials(h.ctx, inst, pool, nil, "group-limited", "")
	if !errors.Is(err, github.ErrRateLimited) || !h.c.githubHeld(inst.ID, h.c.Now()) {
		t.Fatalf("group quota not held: %v", err)
	}
	if len(h.gh.Runners()) != 0 {
		t.Fatal("minted after group lookup rate limit")
	}
}

// A full admission budget defers demand without losing it or allocating rows.
func TestRegistrationDeferredDemandResumesOnLaterPass(t *testing.T) {
	h := newHarness(t)
	inst, pool, _ := h.fleet()
	pool.MinRunners = 2
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatal(err)
	}
	if !h.c.admitCredentialMint(inst.ID) {
		t.Fatal("could not occupy admission")
	}
	if err := h.c.Reconcile(h.ctx); err != nil {
		t.Fatal(err)
	}
	if len(h.runners()) != 0 {
		t.Fatal("deferred demand allocated provisioning rows")
	}
	h.c.releaseCredentialMint(inst.ID)
	for range pool.MinRunners {
		if err := h.c.Reconcile(h.ctx); err != nil {
			t.Fatal(err)
		}
		h.c.lifecycleCalls.Wait()
	}
	if got := len(h.runners()); got != pool.MinRunners {
		t.Fatalf("created %d runners, want %d", got, pool.MinRunners)
	}
	h.c.githubMu.Lock()
	defer h.c.githubMu.Unlock()
	if len(h.c.credentialMints) != 0 {
		t.Fatal("completed lifecycle retained admission")
	}
}

func TestRegistrationAdmissionPreservesPoolFairness(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	inst := h.installation()
	a, b := h.pool(inst, "a"), h.pool(inst, "b")
	h.host("host")
	for _, p := range []*store.Pool{a, b} {
		p.MinRunners = 2
		if err := h.st.UpdatePool(h.ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	h.gh.SetDelay("", "generate-jitconfig", 500*time.Millisecond)
	for pass := 0; pass < 2; pass++ {
		if err := h.c.Reconcile(h.ctx); err != nil {
			t.Fatal(err)
		}
		h.c.lifecycleCalls.Wait()
	}
	counts := map[string]int{}
	for _, r := range h.runners() {
		counts[r.PoolID]++
	}
	if counts[a.ID] != 1 || counts[b.ID] != 1 {
		t.Fatalf("admission starved a pool: %v", counts)
	}
}

func TestCreateTaskCarriesProvisionDeadlineAndTokenExpiry(t *testing.T) {
	h := newHarness(t)
	_, pool, host := h.fleet()
	pool.Ephemeral = false
	pool.MinRunners = 1
	timeout := store.Duration(17 * time.Minute)
	pool.RunnerSettings.ProvisionTimeout = &timeout
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := h.c.Reconcile(h.ctx); err != nil {
		t.Fatal(err)
	}
	h.c.lifecycleCalls.Wait()
	tasks := h.tasksFor(host.ID)
	for _, task := range tasks {
		if task.Spec == nil || task.Spec.Credentials.RegistrationToken == "" {
			continue
		}
		runners := h.runners()
		if len(runners) != 1 {
			t.Fatalf("runners: %d", len(runners))
		}
		if !task.Spec.StartBefore.Truncate(time.Millisecond).Equal(runners[0].CreatedAt.Add(time.Duration(timeout))) {
			t.Fatalf("deadline %s, created %s, timeout %s", task.Spec.StartBefore, runners[0].CreatedAt, timeout)
		}
		if task.Spec.Credentials.ExpiresAt.IsZero() {
			t.Fatal("GitHub token expiry was discarded")
		}
		return
	}
	t.Fatal("no credential-bearing create task")
}

// With scheduler.registration_concurrency at its default of one, admission
// admits one create a pass. The scheduler puts the fairness share given to a
// lower tier ahead of the higher tier's creates, so that admission cutting a
// plan short cannot cut the share out, and while the lower tier has a backlog
// that share is planned again every pass: it took every admission and the
// higher tier got none. Pools that admission turned away have to be served
// first on the next pass, so the tiers take turns.
func TestAHigherPriorityPoolIsNotStarvedWhenAdmissionAdmitsOneCreateAPass(t *testing.T) {
	h := newHarness(t)
	inst := h.installation()
	low := h.pool(inst, "low", "self-hosted", "linux", "x64", "low")
	top := h.pool(inst, "top", "self-hosted", "linux", "x64", "top")
	top.Priority = 10
	for _, p := range []*store.Pool{low, top} {
		if err := h.st.UpdatePool(h.ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	h.host("host")
	// The first create's credential request is still in flight when the pass
	// reaches the next create, which is what makes admission turn it away.
	h.gh.SetDelay("", "generate-jitconfig", 500*time.Millisecond)

	// Waiting for longer than a scheduling interval is what earns the lower
	// tier its share.
	queued := h.c.Now().Add(-time.Minute)
	queue := func(id int64, label string) {
		h.deliverJob(jobEvent{Action: "queued", JobID: id, RunID: id, Name: "build", Workflow: "CI",
			Labels: []string{"self-hosted", "linux", "x64", label}, QueuedAt: queued})
	}
	for id := int64(101); id <= 106; id++ {
		queue(id, "low")
	}
	queue(201, "top")
	queue(202, "top")

	for pass := 0; pass < 2; pass++ {
		if err := h.c.Reconcile(h.ctx); err != nil {
			t.Fatal(err)
		}
		h.c.lifecycleCalls.Wait()
	}
	if got := h.runnersIn(top); got == 0 {
		t.Fatalf("the top tier has no runner after two passes (low %d): the lower tier's share took every admission",
			h.runnersIn(low))
	}
	if got := h.runnersIn(low); got == 0 {
		t.Fatalf("the lower tier has no runner after two passes: its share was cut out")
	}
}

func TestTurnedAwayFirstMovesOnlyCreatesAndKeepsTheRest(t *testing.T) {
	create := func(pool string) scheduler.Action {
		return scheduler.Action{Kind: scheduler.ActionCreate, PoolID: pool}
	}
	drain := scheduler.Action{Kind: scheduler.ActionDrain, PoolID: "x", RunnerID: "r"}
	order := func(as []scheduler.Action) string {
		var s string
		for _, a := range as {
			if a.Kind == scheduler.ActionDrain {
				s += "d"
			} else {
				s += a.PoolID
			}
		}
		return s
	}
	for _, tc := range []struct {
		name string
		in   []scheduler.Action
		away map[string]int
		want string
	}{
		{"nothing turned away", []scheduler.Action{create("a"), create("b")}, nil, "ab"},
		{"a turned-away pool goes first", []scheduler.Action{create("a"), create("b"), create("b")}, map[string]int{"b": 1}, "bba"},
		{"a drain keeps its place", []scheduler.Action{create("a"), drain, create("b")}, map[string]int{"b": 1}, "bda"},
		{"the longest turned away goes first", []scheduler.Action{create("a"), create("b"), create("c")}, map[string]int{"b": 1, "c": 3}, "cba"},
		{"equally turned away keep the scheduler's order", []scheduler.Action{create("a"), create("b"), create("c")}, map[string]int{"b": 2, "c": 2}, "bca"},
		{"every pool turned away equally keeps the scheduler's order", []scheduler.Action{create("a"), create("b")}, map[string]int{"a": 1, "b": 1}, "ab"},
		{"every pool turned away still goes longest first", []scheduler.Action{create("a"), create("b")}, map[string]int{"a": 1, "b": 2}, "ba"},
		{"a pool with no create changes nothing", []scheduler.Action{create("a"), create("b")}, map[string]int{"z": 4}, "ab"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := order(tc.in)
			if got := order(turnedAwayFirst(tc.in, tc.away)); got != tc.want {
				t.Fatalf("order = %q, want %q", got, tc.want)
			}
			if order(tc.in) != before {
				t.Fatal("the scheduler's plan was reordered in place")
			}
		})
	}
}

// With three pools and one admission a pass, "the pool turned away last pass
// goes first" alone would let the first two in plan order trade the admission
// and starve the third. Counting passes turned away makes it a rotation.
func TestPoolsTurnedAwayTakeTurnsWhateverTheirNumber(t *testing.T) {
	plan := []scheduler.Action{
		{Kind: scheduler.ActionCreate, PoolID: "a"},
		{Kind: scheduler.ActionCreate, PoolID: "b"},
		{Kind: scheduler.ActionCreate, PoolID: "c"},
	}
	away := map[string]int{}
	served := map[string]int{}
	for pass := 0; pass < 30; pass++ {
		admitted := turnedAwayFirst(plan, away)[0].PoolID
		served[admitted]++
		next := map[string]int{}
		for _, a := range plan {
			if a.PoolID != admitted {
				next[a.PoolID] = away[a.PoolID] + 1
			}
		}
		away = next
	}
	for _, p := range []string{"a", "b", "c"} {
		if served[p] != 10 {
			t.Fatalf("admissions over 30 passes = %v, want ten each", served)
		}
	}
}

// Admission can still be held by the last pass's credential request when the
// next pass starts, so a pass may turn every pool away. The ages must still
// decide the order on the pass after, or the first pool in plan order takes the
// admission every time it is free and the other never gets one.
func TestPoolsTakeTurnsWhenAdmissionIsOnlyFreeEveryOtherPass(t *testing.T) {
	plan := []scheduler.Action{
		{Kind: scheduler.ActionCreate, PoolID: "a"},
		{Kind: scheduler.ActionCreate, PoolID: "b"},
	}
	away := map[string]int{}
	served := map[string]int{}
	for pass := 1; pass <= 40; pass++ {
		order := turnedAwayFirst(plan, away)
		admitted := ""
		if pass%2 == 1 {
			admitted = order[0].PoolID
			served[admitted]++
		}
		next := map[string]int{}
		for _, a := range plan {
			if a.PoolID != admitted {
				next[a.PoolID] = away[a.PoolID] + 1
			}
		}
		away = next
	}
	if served["a"] != 10 || served["b"] != 10 {
		t.Fatalf("admissions over 40 passes = %v, want ten each", served)
	}
}
