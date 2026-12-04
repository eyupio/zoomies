package controller

import (
	"slices"
	"testing"

	"github.com/eyupio/zoomies/internal/agent"
)

func TestImageHousekeepingProtectsPinsFromPoolsThatCannotCurrentlyPlace(t *testing.T) {
	h := newHarness(t)
	host := h.hostWith("docker", agent.FeatureImageHousekeeping)
	pool := h.pool(h.installation(), "disabled")
	pool.Enabled = false
	pool.Image = "ghcr.io/eyupio/zoomies-runner:v1.2.0"
	pool.DinDImage = "ghcr.io/eyupio/zoomies-runner-full:v1.2.0"
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatal(err)
	}
	for _, requested := range []bool{false, true} {
		resp, err := h.c.Heartbeat(h.ctx, host.ID, agent.HeartbeatRequest{
			ProtocolVersion: agent.ProtocolVersion, Features: []string{agent.FeatureImageHousekeeping},
			RequestImageProtection: requested,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !requested && resp.ImageProtection != nil {
			t.Fatalf("unsolicited protection = %v", resp.ImageProtection)
		}
		if requested && (!slices.Contains(resp.ImageProtection, pool.Image) || !slices.Contains(resp.ImageProtection, pool.DinDImage)) {
			t.Fatalf("missing pool pins in %v", resp.ImageProtection)
		}
	}
}

func TestRequestedImageHousekeepingQueuesOnceAndReportsItsResult(t *testing.T) {
	h := newHarness(t)
	host := h.hostWith("docker", agent.FeatureImageHousekeeping)
	for _, first := range []bool{true, false} {
		if _, queued, err := h.c.RequestImageHousekeeping(h.ctx, host.ID); err != nil || queued != first {
			t.Fatalf("queued = %v, want %v, error = %v", queued, first, err)
		}
	}
	if view := h.view(host.ID).ImageHousekeeping; view == nil || view.State != "queued" {
		t.Fatalf("pending view = %+v", view)
	}
	tasks := h.takeChecks(host.ID)
	if len(tasks) != 1 || tasks[0].Kind != agent.TaskImageHousekeeping {
		t.Fatalf("unexpected work for host: %+v", tasks)
	}
	if err := h.c.ReportResult(h.ctx, host.ID, agent.TaskResult{
		TaskID: tasks[0].ID, Kind: agent.TaskImageHousekeeping, OK: true, ImagesRemoved: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if view := h.view(host.ID).ImageHousekeeping; view == nil || view.State != "done" || view.ImagesRemoved != 3 {
		t.Fatalf("finished view = %+v", view)
	}
}
