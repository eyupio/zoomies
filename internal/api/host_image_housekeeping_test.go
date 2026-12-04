package api

import (
	"net/http"
	"testing"

	"github.com/eyupio/zoomies/internal/agent"
	"github.com/eyupio/zoomies/internal/controller"
	"github.com/eyupio/zoomies/internal/store"
)

func TestHostImageHousekeepingAPIQueuesWorkAndReturnsItsOutcome(t *testing.T) {
	h := newHarness(t)
	host := h.host("docker-host")
	if _, err := h.ctrl.Heartbeat(h.ctx, host.ID, agent.HeartbeatRequest{
		ProtocolVersion: agent.ProtocolVersion, Features: []string{agent.FeatureImageHousekeeping},
	}); err != nil {
		t.Fatal(err)
	}
	admin, _ := h.user("cleanup-admin", store.RoleAdmin)
	operator, _ := h.user("cleanup-operator", store.RoleOperator)
	path := "/api/v1/hosts/" + host.ID
	h.do(request{method: http.MethodPost, path: path + "/image-housekeeping", cookie: h.session(operator)}).
		mustStatus(t, http.StatusForbidden, "host housekeeping needs an admin")
	reply := h.do(request{method: http.MethodPost, path: path + "/image-housekeeping", cookie: h.session(admin)})
	reply.mustStatus(t, http.StatusAccepted, "queue image housekeeping")
	var queued controller.HostView
	reply.into(t, &queued)
	if queued.ImageHousekeeping == nil || queued.ImageHousekeeping.State != "queued" {
		t.Fatalf("queued response = %+v", queued.ImageHousekeeping)
	}
	batch, err := h.ctrl.PollTasks(h.ctx, host.ID, 0)
	if err != nil || len(batch.Tasks) != 1 || batch.Tasks[0].Kind != agent.TaskImageHousekeeping {
		t.Fatalf("work = %+v, error = %v", batch, err)
	}
	if err := h.ctrl.ReportResult(h.ctx, host.ID, agent.TaskResult{
		TaskID: batch.Tasks[0].ID, Kind: agent.TaskImageHousekeeping, OK: true, ImagesRemoved: 1,
	}); err != nil {
		t.Fatal(err)
	}
	reply = h.do(request{method: http.MethodGet, path: path, cookie: h.session(admin)})
	reply.mustStatus(t, http.StatusOK, "read housekeeping outcome")
	reply.into(t, &queued)
	if queued.ImageHousekeeping == nil || queued.ImageHousekeeping.State != "done" || queued.ImageHousekeeping.ImagesRemoved != 1 {
		t.Fatalf("completed response = %+v", queued.ImageHousekeeping)
	}
}
