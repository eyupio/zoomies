package agent

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/eyupio/zoomies/internal/backend"
	"github.com/eyupio/zoomies/internal/store"
)

// An explicit gate keeps the first operation in flight without wall-clock
// sleeps. synctest.Wait proves the other goroutines have reached their waits.
type startupBackend struct {
	*fakeBackend
	entered chan string
	finish  chan error
}

func (b *startupBackend) CreateWithResult(ctx context.Context, spec backend.Spec) (backend.CreateResult, error) {
	b.entered <- spec.RunnerID
	if err := <-b.finish; err != nil {
		return backend.CreateResult{}, err
	}
	return b.fakeBackend.CreateWithResult(ctx, spec)
}

func (b *startupBackend) PrewarmImage(ctx context.Context, image string, policy store.PullPolicy) (string, error) {
	b.entered <- image
	if err := <-b.finish; err != nil {
		return "", err
	}
	return b.fakeBackend.PrewarmImage(ctx, image, policy)
}

func startupAgent(t *testing.T) (*Agent, *fakeTransport, *startupBackend) {
	t.Helper()
	a, tr, be, _ := newAgent(t, 4)
	b := &startupBackend{fakeBackend: be, entered: make(chan string, 8), finish: make(chan error, 8)}
	a.opts.Backends = backend.NewRegistry(b)
	return a, tr, b
}

func startupEntered(t *testing.T, b *startupBackend, want string) {
	t.Helper()
	select {
	case got := <-b.entered:
		if got != want {
			t.Fatalf("started %q, want %q", got, want)
		}
	default:
		t.Fatalf("%q did not start", want)
	}
}

func startupBlocked(t *testing.T, b *startupBackend) {
	t.Helper()
	select {
	case got := <-b.entered:
		t.Fatalf("%q started while this host's startup slot was occupied", got)
	default:
	}
}

func TestRunnerStartsAreSerialAcrossPoolsAndReleaseAfterFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, tr, b := startupAgent(t)
		ctx := context.Background()
		a.dispatch(ctx, createTask("first", "run-first"))
		synctest.Wait()
		startupEntered(t, b, "run-first")

		second := createTask("second", "run-second")
		second.Spec.PoolID = "another-pool"
		a.dispatch(ctx, second)
		synctest.Wait()
		startupBlocked(t, b)
		b.finish <- errors.New("daemon refused the first start")
		synctest.Wait()
		startupEntered(t, b, "run-second")
		if res := <-tr.results; res.OK {
			t.Fatal("the first failure was not reported")
		}
		b.finish <- nil
		synctest.Wait()
		if res := <-tr.results; !res.OK {
			t.Fatalf("the next start failed: %+v", res)
		}
		a.tasks.Wait()
	})
}

func dindCreateTask(id, runnerID string) Task {
	task := createTask(id, runnerID)
	task.Spec.DockerMode = store.DockerDinD
	return task
}

func TestARunnerWithoutADaemonDoesNotWaitBehindADinDStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, tr, b := startupAgent(t)
		ctx := context.Background()
		a.dispatch(ctx, dindCreateTask("dind-first", "run-dind-first"))
		synctest.Wait()
		startupEntered(t, b, "run-dind-first")

		a.dispatch(ctx, dindCreateTask("dind-second", "run-dind-second"))
		synctest.Wait()
		startupBlocked(t, b)

		plain := createTask("plain", "run-plain")
		plain.Spec.PoolID = "another-pool"
		a.dispatch(ctx, plain)
		synctest.Wait()
		startupEntered(t, b, "run-plain")
		startupBlocked(t, b)

		// Two creates are in flight and either may take the next finish, so
		// the second DinD start is counted rather than expected at a step.
		started := map[string]bool{}
		for range 3 {
			b.finish <- nil
			synctest.Wait()
			select {
			case id := <-b.entered:
				started[id] = true
			default:
			}
			if res := <-tr.results; !res.OK {
				t.Fatalf("a start failed: %+v", res)
			}
		}
		if !started["run-dind-second"] || len(started) != 1 {
			t.Fatalf("starts after the first two: %v, want only run-dind-second", started)
		}
		a.tasks.Wait()
	})
}

// The DinD lane belongs to the agent, not to a pool: two pools with a daemon
// each still initialise one daemon at a time on the host.
func TestDinDStartsAreSerialAcrossPools(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, tr, b := startupAgent(t)
		ctx := context.Background()
		first := dindCreateTask("dind-first", "run-dind-first")
		first.Spec.PoolID = "pool-a"
		a.dispatch(ctx, first)
		synctest.Wait()
		startupEntered(t, b, "run-dind-first")

		second := dindCreateTask("dind-second", "run-dind-second")
		second.Spec.PoolID = "pool-b"
		a.dispatch(ctx, second)
		synctest.Wait()
		startupBlocked(t, b)

		b.finish <- nil
		synctest.Wait()
		startupEntered(t, b, "run-dind-second")
		b.finish <- nil
		synctest.Wait()
		for range 2 {
			if res := <-tr.results; !res.OK {
				t.Fatalf("a start failed: %+v", res)
			}
		}
		a.tasks.Wait()
	})
}

func TestPrewarmingDoesNotHoldADinDStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, _, b := startupAgent(t)
		ctx := context.Background()
		a.dispatch(ctx, Task{
			ID: "warm", Kind: TaskPrewarmImage, PoolID: "pool",
			Backend: store.BackendDocker, Image: "runner-image", PullPolicy: store.PullIfNotPresent,
		})
		synctest.Wait()
		startupEntered(t, b, "runner-image")
		a.dispatch(ctx, dindCreateTask("dind", "run-dind"))
		synctest.Wait()
		startupEntered(t, b, "run-dind")
		b.finish <- nil
		b.finish <- nil
		synctest.Wait()
		a.tasks.Wait()
	})
}

func TestPrewarmingSharesTheStartupSlotButRemovalDoesNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, tr, b := startupAgent(t)
		ctx := context.Background()
		a.dispatch(ctx, Task{
			ID: "warm", Kind: TaskPrewarmImage, PoolID: "pool",
			Backend: store.BackendDocker, Image: "runner-image", PullPolicy: store.PullIfNotPresent,
		})
		synctest.Wait()
		startupEntered(t, b, "runner-image")
		a.dispatch(ctx, createTask("create", "new-runner"))
		a.dispatch(ctx, Task{ID: "remove", Kind: TaskRemoveRunner, RunnerID: "old-runner"})
		synctest.Wait()
		startupBlocked(t, b)
		select {
		case res := <-tr.results:
			if res.TaskID != "remove" || !res.OK {
				t.Fatalf("removal did not bypass startup: %+v", res)
			}
		default:
			t.Fatal("removal was blocked behind startup")
		}
		b.finish <- nil
		synctest.Wait()
		startupEntered(t, b, "new-runner")
		b.finish <- nil
		synctest.Wait()
		a.tasks.Wait()
	})
}

func TestDifferentHostsCanStartTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, _, first := startupAgent(t)
		other, _, second := startupAgent(t)
		a.dispatch(context.Background(), createTask("first", "run-first"))
		other.dispatch(context.Background(), createTask("second", "run-second"))
		synctest.Wait()
		startupEntered(t, first, "run-first")
		startupEntered(t, second, "run-second")
		first.finish <- nil
		second.finish <- nil
		synctest.Wait()
		a.tasks.Wait()
		other.tasks.Wait()
	})
}

func TestShutdownCancelsWaitingStartsWithoutCallingTheBackend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, tr, b := startupAgent(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		a.dispatch(ctx, createTask("first", "run-first"))
		synctest.Wait()
		startupEntered(t, b, "run-first")
		a.dispatch(ctx, createTask("waiting", "run-waiting"))
		synctest.Wait()
		cancel()
		synctest.Wait()
		startupBlocked(t, b)
		if res := <-tr.results; res.TaskID != "waiting" || res.OK {
			t.Fatalf("waiting start was not cancelled: %+v", res)
		}
		b.finish <- nil
		synctest.Wait()
		if res := <-tr.results; res.TaskID != "first" || !res.OK {
			t.Fatalf("already-started work did not finish: %+v", res)
		}
		a.tasks.Wait()
	})
}

func TestQueuedCreateHonoursRemovalAndCordonBeforeStarting(t *testing.T) {
	for _, mode := range []string{"remove", "cordon"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, tr, b := startupAgent(t)
				ctx := context.Background()
				a.dispatch(ctx, createTask("first", "run-first"))
				synctest.Wait()
				startupEntered(t, b, "run-first")
				a.dispatch(ctx, createTask("waiting", "run-waiting"))
				synctest.Wait()
				if mode == "remove" {
					a.dispatch(ctx, Task{ID: "remove", Kind: TaskRemoveRunner, RunnerID: "run-waiting"})
				} else {
					a.mu.Lock()
					a.cordoned = true
					a.mu.Unlock()
				}
				b.finish <- nil
				synctest.Wait()
				startupBlocked(t, b)
				a.tasks.Wait()
				seen := map[string]TaskResult{}
				for len(tr.results) > 0 {
					res := <-tr.results
					seen[res.TaskID] = res
				}
				res, ok := seen["waiting"]
				if !ok || res.OK != (mode == "remove") {
					t.Fatalf("unexpected queued create result: %+v", seen)
				}
				if mode == "remove" && !seen["remove"].OK {
					t.Fatalf("queued removal did not finish: %+v", seen)
				}
			})
		})
	}
}

func TestStaggeredPrewarmDoesNotHoldForegroundAndCancels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, tr, b := startupAgent(t)
		a.opts.PrewarmJitter = time.Minute
		a.opts.RandomFloat64 = func() float64 { return 1 }
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		a.dispatch(ctx, Task{ID: "background", Kind: TaskPrewarmImage, PoolID: "pool", PullPolicy: store.PullIfNotPresent, Image: "background", Backend: store.BackendDocker})
		synctest.Wait()
		startupBlocked(t, b)
		a.dispatch(ctx, createTask("foreground", "runner"))
		synctest.Wait()
		startupEntered(t, b, "runner")
		b.finish <- nil
		synctest.Wait()
		if res := <-tr.results; !res.OK {
			t.Fatalf("foreground: %+v", res)
		}
		cancel()
		synctest.Wait()
		a.tasks.Wait()
		startupBlocked(t, b)
		if res := <-tr.results; res.OK {
			t.Fatal("cancelled prewarm reported success")
		}
	})
}

// The controller tells the agent how many docker-in-docker runners it may
// initialise at once (scheduler.starts_under_pressure). With two, a second
// DinD start goes ahead beside the first, and a third waits for one of them.
func TestTheDinDLaneStartsAsManyAtOnceAsTheControllerSays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, tr, b := startupAgent(t)
		a.dindStartup.setWidth(2)
		ctx := context.Background()
		for _, id := range []string{"first", "second", "third"} {
			a.dispatch(ctx, dindCreateTask("dind-"+id, "run-dind-"+id))
			synctest.Wait()
		}
		entered := map[string]bool{}
		for range 2 {
			select {
			case id := <-b.entered:
				entered[id] = true
			default:
			}
		}
		if !entered["run-dind-first"] || !entered["run-dind-second"] {
			t.Fatalf("started at once: %v, want the first two", entered)
		}
		startupBlocked(t, b)

		b.finish <- nil
		synctest.Wait()
		startupEntered(t, b, "run-dind-third")
		for range 2 {
			b.finish <- nil
			synctest.Wait()
		}
		for range 3 {
			if res := <-tr.results; !res.OK {
				t.Fatalf("a start failed: %+v", res)
			}
		}
		a.tasks.Wait()
	})
}

// Narrowing the lane takes nothing back from a start already admitted: the
// next waits until fewer than the new width are active. Zero is one.
func TestNarrowingTheStartupQueueLetsTheAdmittedFinish(t *testing.T) {
	q := &startupQueue{width: 2}
	first, second, third := q.enqueue(true), q.enqueue(true), q.enqueue(true)
	admitted := func(tk *startupTicket) bool {
		select {
		case <-tk.ready:
			return true
		default:
			return false
		}
	}
	if !admitted(first) || !admitted(second) || admitted(third) {
		t.Fatal("width 2 did not admit exactly the first two")
	}
	q.setWidth(0)
	q.done(first)
	if admitted(third) {
		t.Fatal("third admitted while one start is still active at width one")
	}
	q.done(second)
	if !admitted(third) {
		t.Fatal("third not admitted once no start was active")
	}
}

// The width arrives on the heartbeat, so a changed setting reaches the lane
// without a restart.
func TestTheHeartbeatSetsTheDinDLaneWidth(t *testing.T) {
	a, tr, _, _ := newAgent(t, 4)
	tr.mu.Lock()
	tr.beatResp = &HeartbeatResponse{OK: true, DinDStartsAtOnce: 3}
	tr.mu.Unlock()
	if err := a.heartbeat(context.Background()); err != nil {
		t.Fatal(err)
	}
	a.dindStartup.mu.Lock()
	got := a.dindStartup.width
	a.dindStartup.mu.Unlock()
	if got != 3 {
		t.Fatalf("DinD lane width after a beat = %d, want 3", got)
	}
}
