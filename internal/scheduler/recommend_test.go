package scheduler

import (
	"slices"
	"strings"
	"testing"

	"github.com/eyupio/zoomies/internal/store"
)

// These are web/unit/recommend.test.ts's cases, so the dialog's "Set to
// recommendations" and the controller's automatic adjustment cannot drift into
// recommending different things for the same machine.

func pool(name string, cpus float64, mem int64, mode store.DockerMode) *store.Pool {
	return &store.Pool{Name: name, Enabled: true, DockerMode: mode, Resources: store.Resources{CPUs: cpus, MemoryMB: mem}}
}

func TestTheRunnerAskIsTheLargestEnabledPoolOrTheDefault(t *testing.T) {
	if got := AskOf(nil, 0, 0); got != DefaultRunnerAsk {
		t.Fatalf("default: %+v", got)
	}
	disabled := pool("big", 16, 65536, "")
	disabled.Enabled = false
	got := AskOf([]*store.Pool{pool("a", 2, 4096, ""), pool("b", 4, 2048, ""), disabled}, 0, 0)
	if got.CPUs != 4 || got.MemoryMB != 4096 || got.Pair {
		t.Fatalf("largest of each: %+v", got)
	}
	// The fleet's own default stands in for a figure no pool sets.
	if got := AskOf(nil, 3, 6144); got.CPUs != 3 || got.MemoryMB != 6144 {
		t.Fatalf("fleet default: %+v", got)
	}
}

func TestADockerInDockerPoolAsksForBothContainersOnlyWhenItSizedThem(t *testing.T) {
	if got := AskOf([]*store.Pool{pool("d", 0, 0, store.DockerDinD)}, 0, 0); got.CPUs != 2 || got.MemoryMB != 4096 || got.Pair {
		t.Fatalf("a pool that leaves its size to the host asks for one runner: %+v", got)
	}
	got := AskOf([]*store.Pool{pool("d", 2, 4096, store.DockerDinD)}, 0, 0)
	if got.CPUs != 4 || got.MemoryMB != 8192 || !got.Pair {
		t.Fatalf("a sized pair: %+v", got)
	}
	host := &store.Host{CPUs: 12, MemoryMB: 32768}
	if r, _ := RecommendHost(host, got); r.ReserveCPUs != 1 || r.Capacity != 2 {
		t.Fatalf("twelve cores less a core hold two pairs: %+v", r)
	}
	if r, _ := RecommendHost(host, AskOf([]*store.Pool{pool("d", 0, 0, store.DockerDinD)}, 0, 0)); r.Capacity != 5 {
		t.Fatalf("the same pool sized by its host holds five: %+v", r)
	}
}

// A host was sized for the largest pool in the fleet whether or not that pool
// could ever place a runner on it, so one ARM pool with a big ask took slots off
// every x86 machine and nothing said why.
func TestAHostIsSizedOnlyByThePoolsThatCanRunOnIt(t *testing.T) {
	host := &store.Host{CPUs: 16, MemoryMB: 65536, OS: "linux", Arch: "amd64", Labels: store.StringMap{"zone": "eu"}}
	small := pool("small", 2, 4096, "")
	bySelector, byLabel, byPlatform := pool("arm", 8, 32768, ""), pool("us", 8, 32768, ""), pool("arm-image", 8, 32768, "")
	bySelector.HostSelector = store.StringMap{"arch": "arm64"}
	byLabel.HostSelector = store.StringMap{"zone": "us"}
	byPlatform.Platform = store.Platform{Arch: "arm64"}
	for _, elsewhere := range []*store.Pool{bySelector, byLabel, byPlatform} {
		if got := AskOn(host, []*store.Pool{small, elsewhere}, 0, 0); got.Pool != "small" || got.CPUs != 2 || got.MemoryMB != 4096 {
			t.Errorf("pool %s cannot run here and still sized the host: %+v", elsewhere.Name, got)
		}
	}
	here := pool("here", 4, 8192, "")
	here.HostSelector = store.StringMap{"arch": "amd64", "zone": "eu"}
	if got := AskOn(host, []*store.Pool{small, here}, 0, 0); got.Pool != "here" || got.CPUs != 4 {
		t.Errorf("a pool whose selector this host answers is counted: %+v", got)
	}
	if got := AskOn(host, []*store.Pool{bySelector}, 3, 6144); got.Pool != "" || got.CPUs != 3 || got.MemoryMB != 6144 {
		t.Errorf("with no pool for this host the fleet's default answers: %+v", got)
	}
}

// A pool no runner of which would ever start here cut the host to one slot, and
// the reason named that pool.
func TestAPoolTooBigForAHostDoesNotSizeIt(t *testing.T) {
	small, big := pool("small", 2, 4096, ""), pool("big", 16, 32768, "")
	for name, host := range map[string]*store.Host{
		"as it joined":        {CPUs: 8, MemoryMB: 16384, Capacity: 3},
		"cut into many slots": {CPUs: 8, MemoryMB: 16384, Capacity: 64},
		// A full disk and a reserve somebody set are both passing, and a host sized
		// by them would be resized when they went.
		"with a full disk":        {CPUs: 8, MemoryMB: 16384, Capacity: 3, DiskTotalMB: 200 * 1024},
		"with a reserve too high": {CPUs: 8, MemoryMB: 16384, Capacity: 3, ReserveCPUs: 7, ReserveMemoryMB: 15 * 1024},
	} {
		before := *host
		if got := AskOn(host, []*store.Pool{small, big}, 0, 0); got.Pool != "small" || got.CPUs != 2 {
			t.Errorf("%s: a pool twice the machine sized it: %+v", name, got)
		}
		if host.Capacity != before.Capacity || host.ReserveCPUs != before.ReserveCPUs {
			t.Errorf("%s: asking changed the host: %+v", name, host)
		}
	}
	// One that fits at its minimum does run here, so it counts.
	reducible := pool("reducible", 16, 32768, "")
	reducible.Resources.MinCPUs, reducible.Resources.MinMemoryMB = 4, 8192
	host := &store.Host{CPUs: 8, MemoryMB: 16384, Capacity: 3}
	if got := AskOn(host, []*store.Pool{small, reducible}, 0, 0); got.Pool != "reducible" {
		t.Errorf("a pool that runs here at its minimum is counted: %+v", got)
	}
}

// The CPU's pool was named for both figures, so an operator who opened it to lower
// the memory found a smaller number there.
func TestAnAskMadeOfTwoPoolsNamesBothAndATieNamesTheOneThatExplainsItAll(t *testing.T) {
	cpuheavy, memheavy := pool("cpuheavy", 6, 4096, ""), pool("memheavy", 2, 12288, "")
	for _, tt := range []struct {
		pools []*store.Pool
		want  string
	}{
		{[]*store.Pool{cpuheavy, memheavy}, "cpuheavy and memheavy"},
		{[]*store.Pool{memheavy, cpuheavy}, "cpuheavy and memheavy"},
		{[]*store.Pool{pool("a", 2, 8192, ""), pool("b", 4, 8192, "")}, "b"},
		{[]*store.Pool{pool("a", 4, 4096, ""), pool("b", 4, 8192, "")}, "b"},
		{[]*store.Pool{pool("a", 0, 8192, "")}, "a"},
		{[]*store.Pool{pool("a", 4, 0, "")}, "a"},
	} {
		if got := AskOf(tt.pools, 0, 0); got.Pool != tt.want {
			t.Errorf("the ask is credited to %q, want %q: %+v", got.Pool, tt.want, got)
		}
	}
}

func TestTheReserveKeepsACoreAndATenthAndNeverTheWholeMachine(t *testing.T) {
	for cpus, want := range map[int]int{1: 0, 2: 1, 16: 1, 48: 3} {
		if got := ReserveCPUsFor(cpus); got != want {
			t.Errorf("ReserveCPUsFor(%d) = %d, want %d", cpus, got, want)
		}
	}
	for mem, want := range map[int64]int64{1024: 0, 1536: 1024, 32768: 3072, 16384: 2048, 262144: 8192} {
		if got := ReserveMemoryMBFor(mem); got != want {
			t.Errorf("ReserveMemoryMBFor(%d) = %d, want %d", mem, got, want)
		}
	}
	for disk, want := range map[int64]int64{4096: 0, 102_400: 8192, 1_048_576: 65_536} {
		if got := ReserveDiskMBFor(disk); got != want {
			t.Errorf("ReserveDiskMBFor(%d) = %d, want %d", disk, got, want)
		}
	}
	if got := diskNotches(65_536); !slices.Equal(got, []int64{0, 2048, 4096, 8192, 16_384, 32_768}) {
		t.Errorf("disk notches: %v", got)
	}
}

func TestCapacityIsWhatFitsOnTheTightestOfCPUMemoryAndDisk(t *testing.T) {
	big := &store.Host{CPUs: 16, MemoryMB: 32768}
	if r, ok := RecommendHost(big, DefaultRunnerAsk); !ok || r.Capacity != 7 || r.LimitedBy != "cpu" && r.LimitedBy != "memory" {
		t.Fatalf("15 cores / 2 and 29.7 GB / 4 GB are both 7: %+v", r)
	}
	if r, _ := RecommendHost(big, RunnerAsk{CPUs: 1, MemoryMB: 8192}); r.Capacity != 3 || r.LimitedBy != "memory" {
		t.Fatalf("memory is the tighter one here: %+v", r)
	}
	if _, ok := RecommendHost(&store.Host{}, DefaultRunnerAsk); ok {
		t.Fatal("a host that has said nothing about itself gets no recommendation")
	}
	if r, _ := RecommendHost(&store.Host{CPUs: 2, MemoryMB: 2048}, DefaultRunnerAsk); r.Capacity != 1 {
		t.Fatalf("never zero on a machine, however small: %+v", r)
	}
}

// The failure this exists for: a rented machine with plenty of cores and
// memory and a small disk. Cores and memory alone say sixteen runners; the disk
// holds three.
func TestASmallDiskLimitsHowManyRunnersAHostIsToldToTake(t *testing.T) {
	h := &store.Host{CPUs: 36, MemoryMB: 131072, DiskTotalMB: 40 * 1024}
	r, ok := RecommendHost(h, DefaultRunnerAsk)
	if !ok || r.LimitedBy != "disk" {
		t.Fatalf("the disk should set the capacity: %+v", r)
	}
	if want := int((h.DiskTotalMB - r.ReserveDiskMB) / RunnerDiskMB); r.Capacity != want || r.Capacity >= 16 {
		t.Fatalf("capacity %d, want %d (disk-bound)", r.Capacity, want)
	}
	// The sentence is shown as it is, in the dialog and in the audit log.
	if got := r.Reason(); !strings.HasPrefix(got, "3 runners fit after the reserve (3 CPUs, ") {
		t.Fatalf("a recommendation must say why, and say each number once: %s", got)
	}
}

// The recommender and placement read one constant, so a host told it can
// hold N runners is a host the pass will place N runners on.
func TestPlacementAndTheRecommenderAgreeOnAWorkingRoom(t *testing.T) {
	h := &store.Host{Capacity: 8, Backends: store.StringSlice{"docker"}, CPUs: 36, MemoryMB: 131072,
		DiskTotalMB: 40 * 1024, DiskFreeMB: 40 * 1024}
	r, ok := RecommendHost(h, DefaultRunnerAsk)
	if !ok || r.LimitedBy != "disk" {
		t.Fatalf("the disk should set the capacity: %+v", r)
	}
	if got := Reserve(&store.Pool{Enabled: true, Backend: store.BackendDocker}, h).DiskMB; got != RunnerDiskMB {
		t.Fatalf("placement charges %d MB, the recommender assumed %d", got, RunnerDiskMB)
	}
}
