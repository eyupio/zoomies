package agent

import (
	"context"
	"slices"
	"testing"

	"github.com/eyupio/zoomies/internal/backend"
)

type housekeepingBackend struct {
	*fakeBackend
	protect []string
	calls   int
	stop    func()
}

func (*housekeepingBackend) SupportsRunnerImageHousekeeping() bool { return true }

func (b *housekeepingBackend) HousekeepRunnerImages(_ context.Context, protect []string) (int, error) {
	b.protect = slices.Clone(protect)
	b.calls++
	if b.stop != nil {
		b.stop()
	}
	return 2, nil
}

func TestImageHousekeepingRequiresFreshControllerProtection(t *testing.T) {
	a, tr, be, _ := newAgent(t, 2)
	hk := &housekeepingBackend{fakeBackend: be}
	a.opts.Backends = backend.NewRegistry(hk)
	ctx := context.Background()
	tr.beatResp = &HeartbeatResponse{OK: true}
	if _, err := a.runImageHousekeeping(ctx); err == nil || hk.calls != 0 {
		t.Fatalf("older controller: calls = %d, error = %v", hk.calls, err)
	}
	tr.beatResp = &HeartbeatResponse{OK: true, MutationsPaused: true, ImageProtection: []string{"runner:v1.2.0"}}
	if _, err := a.runImageHousekeeping(ctx); err == nil || hk.calls != 0 {
		t.Fatalf("fenced controller: calls = %d, error = %v", hk.calls, err)
	}
	tr.beatResp = &HeartbeatResponse{OK: true, ImageProtection: []string{"runner:v1.2.0"}}
	a.dispatch(ctx, Task{ID: "one", Kind: TaskImageHousekeeping})
	a.tasks.Wait()
	result := <-tr.results
	if !result.OK || result.ImagesRemoved != 2 || hk.calls != 1 ||
		!slices.Equal(hk.protect, tr.beatResp.ImageProtection) {
		t.Fatalf("request result = %+v, backend = %+v", result, hk)
	}
	for range 3 {
		if beat := <-tr.beats; !beat.RequestImageProtection {
			t.Fatalf("housekeeping ran without requesting image protection: %+v", beat)
		}
	}
}

func TestAutomaticImageHousekeepingRunsOnlyWhenEnabled(t *testing.T) {
	a, tr, be, _ := newAgent(t, 2)
	hk := &housekeepingBackend{fakeBackend: be}
	a.opts.Backends = backend.NewRegistry(hk)
	tr.beatResp = &HeartbeatResponse{OK: true, ImageProtection: []string{"runner:v1.2.0"}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := a.buildCacheLoop(ctx); err != nil || hk.calls != 0 {
		t.Fatalf("disabled automatic housekeeping: calls = %d, error = %v", hk.calls, err)
	}

	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	hk.stop = cancel
	a.opts.DockerImageHousekeeping = true
	if err := a.buildCacheLoop(ctx); err != nil || hk.calls != 1 {
		t.Fatalf("enabled automatic housekeeping: calls = %d, error = %v", hk.calls, err)
	}
}
