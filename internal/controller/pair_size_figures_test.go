package controller

import (
	"fmt"
	"math"
	"testing"

	"github.com/eyupio/zoomies/internal/scheduler"
	"github.com/eyupio/zoomies/internal/store"
)

// The figures the controller shows and stamps for a docker-in-docker runner
// with a typed size follow Reserve: each container is given the whole figure,
// so it counts twice, unless pair_size makes it the pair's, when it counts once
// and the memory is divided by the daemon's share. A pool that has not asked
// for pair_size keeps the double count it always had.
func TestThePairSizedFiguresOfARunnerCountItsTypedSizeOnce(t *testing.T) {
	cases := []struct {
		pairSize bool
		// granted is grantedSize, the size stamped on the job.
		grantedCPUs   float64
		grantedMemory int64
		// guaranteed is the CPU view's guarantee.
		guaranteed float64
		// launched is the memory the runner's containers were created with.
		launched int64
		// runnerMB and daemonMB are runnerLimitsOn, the memory each container
		// is given.
		runnerMB, daemonMB int64
	}{
		{false, 6, 8192, 6, 8192, 4096, 4096},
		{true, 3, 4096, 3, 4096, 3072, 1024},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("pair_size=%v", tc.pairSize), func(t *testing.T) {
			p := &store.Pool{
				Name:       "builders",
				DockerMode: store.DockerDinD,
				Resources: store.Resources{
					CPUs: 3, MemoryMB: 4096,
					DaemonCPUSharePercent: 20, DaemonMemorySharePercent: 25,
					PairSize: tc.pairSize,
				},
			}
			r := &store.Runner{AllocatedCPUs: 3, AllocatedMemoryMB: 4096, AllocationSource: store.AllocationFromPool, PairSized: tc.pairSize}

			cpus, memory := grantedSize(p, r)
			if math.Abs(cpus-tc.grantedCPUs) > 1e-9 || memory != tc.grantedMemory {
				t.Errorf("grantedSize = %g CPUs, %d MB; want %g and %d", cpus, memory, tc.grantedCPUs, tc.grantedMemory)
			}

			view := cpuResourceView(r, p, &store.Host{CPUs: 16, MemoryMB: 32 * 1024})
			if view == nil || math.Abs(view.GuaranteedCPUs-tc.guaranteed) > 1e-9 {
				t.Errorf("cpuResourceView = %+v; want a guarantee of %g CPUs", view, tc.guaranteed)
			}

			if got, ok := scheduler.LaunchedMemoryMB(p, r); !ok || got != tc.launched {
				t.Errorf("LaunchedMemoryMB = %d, %v; want %d", got, ok, tc.launched)
			}

			runnerMB, daemonMB, ok := runnerLimitsOn(p, PoolHostRoom{})
			if !ok || runnerMB != tc.runnerMB || daemonMB != tc.daemonMB {
				t.Errorf("runnerLimitsOn = %d MB and %d MB, %v; want %d and %d", runnerMB, daemonMB, ok, tc.runnerMB, tc.daemonMB)
			}
		})
	}
}

// A pool whose runners have no Docker daemon has no second half to give its typed
// memory to: the editor spoke of a 6 GB sidecar that no such runner starts.
func TestATypedSizeWithoutADaemonIsTheRunnersAlone(t *testing.T) {
	p := &store.Pool{Name: "builders", DockerMode: store.DockerNone, Resources: store.Resources{MemoryMB: 6144}}
	if runnerMB, daemonMB, ok := runnerLimitsOn(p, PoolHostRoom{}); !ok || runnerMB != 6144 || daemonMB != 0 {
		t.Errorf("runnerLimitsOn = %d MB and %d MB, %v; want 6144 and 0", runnerMB, daemonMB, ok)
	}
}

// The throttle's floor reads each container's CPU: a typed figure given to both
// halves is each one's, and a typed size the pool made the pair's is split
// between them like a slot.
func TestAThrottleReadsAPairSizedRunnerAsTwoHalvesOfItsTypedSize(t *testing.T) {
	for _, tc := range []struct {
		pairSize bool
		want     float64
	}{{false, 4}, {true, 2}} {
		t.Run(fmt.Sprintf("pair_size=%v", tc.pairSize), func(t *testing.T) {
			h := newHarness(t)
			inst := h.installation()
			pool := h.pool(inst, "builders")
			pool.DockerMode = store.DockerDinD
			pool.Resources = store.Resources{CPUs: 4, MemoryMB: 8192, PairSize: tc.pairSize}
			if err := h.st.UpdatePool(h.ctx, pool); err != nil {
				t.Fatal(err)
			}
			host := h.measuredHost("box-1", 16, 32768, 3, enforcesEverything)
			runner := &store.Runner{PoolID: pool.ID, HostID: host.ID, Name: "r1", State: store.RunnerBusy,
				AllocatedCPUs: 4, AllocatedMemoryMB: 8192, AllocationSource: store.AllocationFromPool, PairSized: tc.pairSize}
			if err := h.st.CreateRunner(h.ctx, runner); err != nil {
				t.Fatal(err)
			}
			got := h.c.limitedContainerCPUs(h.ctx, host)
			if len(got) != 1 || math.Abs(got[0]-tc.want) > 1e-9 {
				t.Fatalf("limitedContainerCPUs = %v, want [%g]", got, tc.want)
			}
		})
	}
}
