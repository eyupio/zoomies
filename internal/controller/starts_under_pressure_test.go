package controller

import (
	"testing"

	"github.com/eyupio/zoomies/internal/agent"
	"github.com/eyupio/zoomies/internal/config"
)

// The agent's DinD startup lane admits as many at once as the scheduler may
// send a host under pressure, so the two halves of scheduler.starts_under_pressure
// agree. The heartbeat carries it, and a change reaches the next beat.
func TestTheHeartbeatCarriesTheStartsAtOnce(t *testing.T) {
	h := newHarness(t)
	host := h.host("vm-1")
	beat := func() int {
		t.Helper()
		resp, err := h.c.Heartbeat(h.ctx, host.ID, agent.HeartbeatRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return resp.DinDStartsAtOnce
	}
	if got := beat(); got != 1 {
		t.Fatalf("default DinD starts at once = %d, want 1", got)
	}
	h.c.UpdateConfig(func(cfg *config.Config) { cfg.Scheduler.StartsUnderPressure = 2 })
	if got := beat(); got != 2 {
		t.Fatalf("DinD starts at once after the setting changed = %d, want 2", got)
	}
	if got := h.c.policy().StartsUnderPressure; got != 2 {
		t.Fatalf("scheduler policy starts under pressure = %d, want 2", got)
	}
}
