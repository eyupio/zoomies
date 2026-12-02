package controller

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/agent"
	"github.com/eyupio/zoomies/internal/backend"
	"github.com/eyupio/zoomies/internal/scheduler"
	"github.com/eyupio/zoomies/internal/store"
)

// A pool's typed size is the pair's only where the agent creating the pair
// divides it. The row records what the runner was given, and the agent is told
// the same, so a host whose agent is too old is charged for the figure twice,
// which is what its containers hold.
func TestARunnerIsPairSizedOnlyWhereItsAgentDividesTheTypedSize(t *testing.T) {
	for _, tc := range []struct {
		name     string
		features store.StringSlice
		want     bool
	}{
		{"an agent that divides", store.StringSlice{agent.FeaturePairSize}, true},
		{"an agent too old to", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			_, pool, host := h.fleet()
			pool.DockerMode = store.DockerDinD
			pool.Resources = store.Resources{CPUs: 2, MemoryMB: 4096, PairSize: true}
			pool.MinRunners, pool.MaxRunners = 1, 1
			if err := h.st.UpdatePool(h.ctx, pool); err != nil {
				t.Fatal(err)
			}
			host.Features = append(host.Features, tc.features...)
			if err := h.st.SetHostReported(h.ctx, host); err != nil {
				t.Fatal(err)
			}

			if err := h.c.Reconcile(h.ctx); err != nil {
				t.Fatalf("Reconcile: %v", err)
			}
			h.c.lifecycleCalls.Wait()
			r := h.onlyRunner()
			if r.PairSized != tc.want {
				t.Errorf("the row says pair-sized %v, want %v", r.PairSized, tc.want)
			}
			task := h.taskOfKind(host.ID, agent.TaskCreateRunner)
			if task.Spec == nil || task.Spec.PairSize != tc.want {
				t.Fatalf("the agent is told pair_size %v, want %v: what the row records", task.Spec != nil && task.Spec.PairSize, tc.want)
			}
		})
	}
}

// A runner keeps the limits it was created with. Turning pair_size on or off
// while reusable runners live leaves each of them charged, stamped and shown by
// what it holds, not by the setting the pool has now.
func TestARunnerKeepsTheFiguresOfThePairingItWasCreatedWith(t *testing.T) {
	host := &store.Host{CPUs: 16, MemoryMB: 32 * 1024, Capacity: 4}
	for _, tc := range []struct {
		poolNow, runnerWas bool
		cpus               float64
		memoryMB           int64
	}{
		// Created before the pool made its size the pair's: each container
		// holds the whole figure, so the pair holds it twice.
		{poolNow: true, runnerWas: false, cpus: 6, memoryMB: 8192},
		// Created while it was the pair's, and the pool has stopped saying so:
		// the pair still holds it once.
		{poolNow: false, runnerWas: true, cpus: 3, memoryMB: 4096},
	} {
		t.Run(fmt.Sprintf("pool now %v, runner created %v", tc.poolNow, tc.runnerWas), func(t *testing.T) {
			p := &store.Pool{
				Name:       "builders",
				DockerMode: store.DockerDinD,
				Resources: store.Resources{
					CPUs: 3, MemoryMB: 4096,
					DaemonCPUSharePercent: 20, DaemonMemorySharePercent: 25,
					PairSize: tc.poolNow,
				},
			}
			r := &store.Runner{AllocatedCPUs: 3, AllocatedMemoryMB: 4096, AllocationSource: store.AllocationFromPool, PairSized: tc.runnerWas}

			if got := scheduler.RunnerGuarantee(p, host, r); math.Abs(got.CPUs-tc.cpus) > 1e-9 || got.MemoryMB != tc.memoryMB {
				t.Errorf("RunnerGuarantee = %+v, want %g CPUs and %d MB", got, tc.cpus, tc.memoryMB)
			}
			if cpus, memory := grantedSize(p, r); math.Abs(cpus-tc.cpus) > 1e-9 || memory != tc.memoryMB {
				t.Errorf("grantedSize = %g CPUs, %d MB; want %g and %d", cpus, memory, tc.cpus, tc.memoryMB)
			}
			if view := cpuResourceView(r, p, host); view == nil || math.Abs(view.GuaranteedCPUs-tc.cpus) > 1e-9 {
				t.Errorf("cpuResourceView = %+v; want a guarantee of %g CPUs", view, tc.cpus)
			}
			if got, ok := scheduler.LaunchedMemoryMB(p, r); !ok || got != tc.memoryMB {
				t.Errorf("LaunchedMemoryMB = %d, %v; want %d", got, ok, tc.memoryMB)
			}
			if p.Resources.PairSize != tc.poolNow {
				t.Error("reading the runner as it was created changed the pool")
			}
		})
	}
}

// A pool whose typed size is the pair's, on a host whose agent cannot divide it,
// is told so: the pair there holds the figure twice. Only a pool with pair_size
// on and a typed figure is affected, and only hosts it can land on count.
func TestAPairSizedPoolOnAnAgentThatCannotDivideIsWarned(t *testing.T) {
	paired := &store.Pool{Name: "builders", DockerMode: store.DockerDinD, Resources: store.Resources{CPUs: 4, MemoryMB: 8192, PairSize: true}}
	hosts := []PoolHostRoom{{Host: "new", PairSize: true}, {Host: "old"}}
	w, ok := heldWithoutPairSize(paired, hosts)
	if !ok || w.Code != "pool.pair_size_unsupported" || !strings.Contains(w.Detail, "old") || strings.Contains(w.Detail, "new,") {
		t.Fatalf("warning = %+v, ok = %v; want only the old host named", w, ok)
	}
	if _, ok := heldWithoutPairSize(paired, []PoolHostRoom{{Host: "new", PairSize: true}}); ok {
		t.Error("a pool whose hosts all divide its size was warned")
	}
	perContainer := &store.Pool{Name: "builders", DockerMode: store.DockerDinD, Resources: store.Resources{CPUs: 4, MemoryMB: 8192}}
	if _, ok := heldWithoutPairSize(perContainer, hosts); ok {
		t.Error("a pool that has not asked for pair_size was warned")
	}
	shared := &store.Pool{Name: "builders", DockerMode: store.DockerDinD, Resources: store.Resources{PairSize: true}}
	if _, ok := heldWithoutPairSize(shared, hosts); ok {
		t.Error("a pool sized by its hosts, with no typed figure to divide, was warned")
	}
}

// A pool whose typed size is the pair's divides it by the daemon's share as a
// host divides a slot, so its pairs are sampled and it is advised on the share
// like a pool sized by its hosts. A typed size given to each container in full
// has no division to judge and records nothing.
func TestASqueezedSidecarOfAPairSizedPoolIsAdvised(t *testing.T) {
	h := newHarness(t)
	_, pool, _ := h.fleet()
	pool.DockerMode = store.DockerDinD
	pool.Resources = store.Resources{CPUs: 2, MemoryMB: 4096, PairSize: true}
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatal(err)
	}
	now := h.c.Now()
	for i, s := range pairWindowOf(100, 5,
		backend.HalfUse{CPUs: 0.1, MemoryBytes: gib / 4},
		backend.HalfUse{CPUs: 1.9, MemoryBytes: 3*gib + gib/2}) {
		r := &store.Runner{ID: fmt.Sprintf("run-%d", i%5), PoolID: pool.ID, AllocationSource: store.AllocationFromPool, PairSized: true}
		sampled := now.Add(time.Duration(i) * 30 * time.Second)
		h.c.observePair(r, backend.Stats{SampledAt: &sampled, Halves: &s.halves})
	}
	if len(h.c.pairs[pool.ID]) == 0 {
		t.Fatal("no sample was recorded from a pair-sized runner")
	}

	typed := &store.Runner{ID: "typed", PoolID: "other", AllocationSource: store.AllocationFromPool}
	h.c.observePair(typed, backend.Stats{SampledAt: &now, Halves: &backend.PairHalves{}})
	if len(h.c.pairs["other"]) != 0 {
		t.Error("a sample from a runner whose typed size went to each container was recorded")
	}
}
