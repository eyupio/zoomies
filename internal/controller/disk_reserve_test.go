package controller

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/agent"
	"github.com/eyupio/zoomies/internal/config"
)

func (h *harness) diskBeat(hostID string, p *agent.DiskPause) {
	h.t.Helper()
	if _, err := h.c.Heartbeat(h.ctx, hostID, agent.HeartbeatRequest{DiskPause: p}); err != nil {
		h.t.Fatalf("Heartbeat: %v", err)
	}
}

// A host whose disk reserve is holding it back is healthy and its runtime is
// fine, but all the operator would otherwise see is every backend unavailable.
// The agent sends numbers and the controller words the problem, and the problem
// goes when the host has room again.
func TestAHostPausedByItsDiskReserveIsAProblemUntilItHasRoomAgain(t *testing.T) {
	h := newHarness(t)
	host := h.hostWith("builder")

	h.diskBeat(host.ID, &agent.DiskPause{FreeGiB: 12.34, ReserveGiB: 20})
	got := h.problem(t, "host.disk_reserve")
	if got.TargetKind != "host" || got.TargetID != host.ID || got.Severity != config.SeverityWarning {
		t.Errorf("problem = %+v, want a warning on the host", got)
	}
	if got.Setting != "agent.disk.stop_free_gib" {
		t.Errorf("setting = %q, want the reserve's own setting", got.Setting)
	}
	for _, want := range []string{"12.3 GiB free", "reserve of 20.0 GiB", "carry on"} {
		if !strings.Contains(got.Detail, want) {
			t.Errorf("detail = %q, want it to say %q", got.Detail, want)
		}
	}
	if got.Fix == "" {
		t.Error("the problem says what is wrong and not what to do")
	}

	h.diskBeat(host.ID, nil)
	if hasCode(h.problemCodes(), "host.disk_reserve") {
		t.Fatal("still raised after a heartbeat that reported no pause")
	}
}

// A disk that cannot be measured pauses admission too, and the problem says so
// without inventing a figure for what nobody measured.
func TestAnUnmeasurableDiskIsAProblemThatInventsNoFigure(t *testing.T) {
	h := newHarness(t)
	host := h.hostWith("builder")
	h.diskBeat(host.ID, &agent.DiskPause{ReserveGiB: 20, Unmeasured: true})
	got := h.problem(t, "host.disk_reserve")
	if !strings.Contains(got.Detail, "could not measure") || strings.Contains(got.Detail, "GiB free") {
		t.Errorf("detail = %q, want it to say the disk could not be measured and give no free figure", got.Detail)
	}
}

// What an agent sends is not trusted to be rendered as it arrives, so a figure
// that is not a usable number is replaced, never printed.
func TestAnUnusableFigureFromAnAgentIsNeverPrinted(t *testing.T) {
	for name, v := range map[string]float64{"not a number": math.NaN(), "infinite": math.Inf(1), "negative": -5, "absurdly large": 1e308} {
		t.Run(name, func(t *testing.T) {
			p := diskReserveProblem("host-1", "builder", agent.DiskPause{FreeGiB: v, ReserveGiB: 20})
			if !strings.Contains(p.Detail, "an unknown amount") || strings.Contains(p.Detail, "NaN") || strings.Contains(p.Detail, "Inf") || strings.Contains(p.Detail, "-5") || len(p.Detail) > 400 {
				t.Errorf("detail = %q, want the bad figure replaced", p.Detail)
			}
		})
	}
}

// A host that has stopped heartbeating is host.unhealthy's to report, and what it
// last said about its disk is not known to still be true.
func TestAHostThatWentQuietIsNotReportedAsPausedByItsDisk(t *testing.T) {
	h := newHarness(t)
	host := h.hostWith("builder")
	h.diskBeat(host.ID, &agent.DiskPause{FreeGiB: 1, ReserveGiB: 20})
	if !hasCode(h.problemCodes(), "host.disk_reserve") {
		t.Fatal("not raised for a host that is heartbeating")
	}
	h.advance(10 * time.Minute)
	if hasCode(h.problemCodes(), "host.disk_reserve") {
		t.Fatal("still raised for a host that has stopped heartbeating")
	}
}
