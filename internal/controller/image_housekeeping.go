package controller

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/eyupio/zoomies/internal/agent"
	"github.com/eyupio/zoomies/internal/config"
	"github.com/eyupio/zoomies/internal/store"
)

const (
	imageHousekeepingPending = 30 * time.Second
	imageHousekeepingLease   = 90 * time.Second
)

type HostImageHousekeepingView struct {
	State         string    `json:"state"`
	RequestedAt   time.Time `json:"requested_at"`
	ImagesRemoved int       `json:"images_removed"`
}

type hostImageHousekeeping struct {
	taskID string
	view   HostImageHousekeepingView
}

// Protect all configured pools, including ones that currently have no placement.
func (c *Controller) imageProtection(ctx context.Context, h *store.Host, requested bool) []string {
	if !requested || !c.mayAct() || h.Incompatible || !h.Supports(agent.FeatureImageHousekeeping) {
		return nil
	}
	pools, err := c.st.ListPools(ctx)
	if err != nil {
		c.log.Warn("could not read pool images for housekeeping", "host", h.ID, "error", err)
		return nil
	}
	cfg := c.cfg()
	refs := map[string]bool{config.DefaultRunnerImage: true}
	refs[cfg.GitHub.RunnerImage] = true
	refs[cfg.Agent.DinDImage] = true
	for _, p := range pools {
		refs[p.Image] = true
		refs[c.RunnerImage(p)] = true
		refs[p.DinDImage] = true
	}
	delete(refs, "")
	return slices.Sorted(maps.Keys(refs))
}

func (c *Controller) RequestImageHousekeeping(ctx context.Context, id string) (*store.Host, bool, error) {
	h, err := c.st.GetHost(ctx, id)
	if err != nil {
		return nil, false, err
	}
	switch {
	case !c.mayAct():
		return h, false, &HostCheckError{HostCheckFenced, "The controller is recovering. Try again once it resumes handing out work."}
	case !h.Healthy(c.Now()) || h.Retired:
		return h, false, &HostCheckError{HostCheckNotConnected, "Reconnect this host before requesting image housekeeping."}
	case h.Incompatible || !h.Supports(agent.FeatureImageHousekeeping):
		return h, false, &HostCheckError{HostCheckUnsupported, "This action needs a compatible agent with a local Docker daemon."}
	}
	now := c.Now()
	task := agent.Task{Kind: agent.TaskImageHousekeeping, ID: "task_" + store.NewSecret(8), IssuedAt: now}
	c.hostImageHousekeepingMu.Lock()
	if !c.enqueue(id, task) {
		c.hostImageHousekeepingMu.Unlock()
		return h, false, nil
	}
	if c.hostImageHousekeeping == nil {
		c.hostImageHousekeeping = map[string]hostImageHousekeeping{}
	}
	c.hostImageHousekeeping[id] = hostImageHousekeeping{
		taskID: task.ID,
		view:   HostImageHousekeepingView{State: "queued", RequestedAt: now},
	}
	c.hostImageHousekeepingMu.Unlock()
	c.publishHost(h)
	return h, true, nil
}

func (c *Controller) imageHousekeepingView(id string) *HostImageHousekeepingView {
	c.hostImageHousekeepingMu.Lock()
	record, ok := c.hostImageHousekeeping[id]
	c.hostImageHousekeepingMu.Unlock()
	if !ok {
		return nil
	}
	if record.view.State == "queued" && c.Now().Sub(record.view.RequestedAt) >= imageHousekeepingPending+imageHousekeepingLease {
		record.view.State = "failed"
	}
	return &record.view
}

func (c *Controller) finishImageHousekeeping(ctx context.Context, hostID, taskID string, ok bool, removed int) {
	c.hostImageHousekeepingMu.Lock()
	record, exists := c.hostImageHousekeeping[hostID]
	if !exists || record.taskID != taskID || record.view.State != "queued" {
		c.hostImageHousekeepingMu.Unlock()
		return
	}
	record.view.State = "failed"
	if ok {
		record.view.State = "done"
	}
	record.view.ImagesRemoved = max(0, removed)
	c.hostImageHousekeeping[hostID] = record
	c.hostImageHousekeepingMu.Unlock()
	if h, err := c.st.GetHost(ctx, hostID); err == nil {
		c.publishHost(h)
	}
}
