package agent

import (
	"context"
	"fmt"
	"time"

	"github.com/eyupio/zoomies/internal/backend"
	"github.com/eyupio/zoomies/internal/store"
)

const FeatureImageHousekeeping = "image-housekeeping"

func (a *Agent) imageHousekeeper() backend.RunnerImageHousekeeper {
	b, err := a.opts.Backends.Get(store.BackendDocker)
	if err != nil {
		return nil
	}
	housekeeper, ok := b.(backend.RunnerImageHousekeeper)
	if !ok || !housekeeper.SupportsRunnerImageHousekeeping() {
		return nil
	}
	return housekeeper
}

func (a *Agent) runImageHousekeeping(ctx context.Context) (int, error) {
	housekeeper := a.imageHousekeeper()
	if housekeeper == nil {
		return 0, fmt.Errorf("this agent needs a local Docker daemon for image housekeeping")
	}
	if !a.imageHousekeeping.TryLock() {
		return 0, fmt.Errorf("image housekeeping is already running")
	}
	defer a.imageHousekeeping.Unlock()
	var protect []string
	if err := a.sendHeartbeat(ctx, &protect); err != nil {
		return 0, fmt.Errorf("confirming the pool images to keep: %w", err)
	}
	if len(protect) == 0 || a.mutationsPaused.Load() {
		return 0, fmt.Errorf("the controller did not confirm the pool images to keep")
	}
	// Bound the Docker pass because preparing a runner waits while deletions
	// have the image inventory locked.
	cleanupCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return housekeeper.HousekeepRunnerImages(cleanupCtx, protect)
}

func (a *Agent) handleImageHousekeeping(ctx context.Context, task Task) {
	removed, err := a.runImageHousekeeping(ctx)
	result := TaskResult{
		TaskID: task.ID, Kind: task.Kind, OK: err == nil,
		ImagesRemoved: removed, CompletedAt: a.now(),
	}
	if err != nil {
		a.log.Warn("image housekeeping did not finish", "task", task.ID, "error", err)
	}
	a.report(ctx, result)
}
