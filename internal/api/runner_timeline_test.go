package api

import (
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/store"
)

// A removed runner keeps what it failed with, and the timeline dates its last
// entry by the removal, which can be ten minutes later. Shown bare, the failure
// read as something that happened at the removal.
func TestTheTimelineSaysARemovedRunnersFailureCameFirst(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 10, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		fault store.FaultKind
		want  string
	}{
		{"failed first", store.FaultImage, "removed after it had failed: manifest unknown"},
		{"removed in the ordinary way", "", "manifest unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := runnerTimeline(&store.Runner{
				State: store.RunnerRemoved, CreatedAt: now.Add(-10 * time.Minute), FinishedAt: &now,
				Message: "manifest unknown", FaultKind: tc.fault,
			}, now)
			if last := got[len(got)-1]; last.Message != tc.want {
				t.Errorf("last entry = %q, want %q", last.Message, tc.want)
			}
		})
	}
}
