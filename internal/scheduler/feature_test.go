package scheduler

import (
	"testing"

	"github.com/eyupio/zoomies/internal/agent"
)

// The scheduler cannot import the agent's feature names, so it spells the one
// it reads itself; a rename on the agent's side would otherwise charge every
// pair-sized pool twice without a word.
func TestTheSchedulerSpellsThePairSizeFeatureAsTheAgentAdvertisesIt(t *testing.T) {
	if featurePairSize != agent.FeaturePairSize {
		t.Fatalf("featurePairSize = %q, agent advertises %q", featurePairSize, agent.FeaturePairSize)
	}
}
