package captaincode

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Carbon and Neon think at the run's effort, each capped at the top level
// the API takes for it (probed 2026-12-21: Carbon refuses XHIGH).
func TestGeminiLegTargetCapsAtTheModelsTopLevel(t *testing.T) {
	assert.Equal(t, &ModelTarget{"gemini-4-neon", "XHIGH"}, geminiLegTarget(LegNeon, EffortXHigh))
	assert.Equal(t, &ModelTarget{"gemini-4-neon", "XHIGH"}, geminiLegTarget(LegNeon, EffortMax))
	assert.Equal(t, &ModelTarget{"gemini-4-carbon", "HIGH"}, geminiLegTarget(LegCarbon, EffortXHigh))
	assert.Equal(t, &ModelTarget{"gemini-4-carbon", "MEDIUM"}, geminiLegTarget(LegCarbon, EffortMedium))
	assert.Nil(t, geminiLegTarget(LegNeon, ""), "no effort: the CLI's own default")
	t.Setenv("CAPTAIN_NEON_MODEL", "gemini-5-neon")
	assert.Nil(t, geminiLegTarget(LegNeon, EffortXHigh), "a pinned model's levels are unknown")
}
