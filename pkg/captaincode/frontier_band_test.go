package captaincode

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// bandFeed is the AA v5.1 list of 2026-12-21, cut to the rows the band reads.
func bandFeed() []AAModel {
	return []AAModel{
		{Slug: "claude-fable-5-2", IntelligenceIndex: 62, PriceIn: 8, PriceOut: 40, IndexCostPerTask: 32.63},
		{Slug: "claude-fable-5-2-xhigh", IntelligenceIndex: 59, PriceIn: 8, PriceOut: 40, IndexCostPerTask: 18.26},
		{Slug: "gpt-6-3-astra", IntelligenceIndex: 61, PriceIn: 8, PriceOut: 40, IndexCostPerTask: 8.06},
		{Slug: "gpt-6-3-astra-xhigh", IntelligenceIndex: 59, PriceIn: 8, PriceOut: 40, IndexCostPerTask: 3.37},
		{Slug: "gemini-4-neon", IntelligenceIndex: 59, PriceIn: 3, PriceOut: 15, IndexCostPerTask: 7.52},
		{Slug: "claude-opus-5-5", IntelligenceIndex: 55, PriceIn: 4, PriceOut: 20, IndexCostPerTask: 12.22},
		{Slug: "claude-opus-5-5-xhigh", IntelligenceIndex: 54, PriceIn: 4, PriceOut: 20, IndexCostPerTask: 7.40},
		{Slug: "gemini-4-carbon", IntelligenceIndex: 55, PriceIn: 4, PriceOut: 20, IndexCostPerTask: 8.80},
		{Slug: "grok-4-7", IntelligenceIndex: 33, PriceIn: 2, PriceOut: 6, IndexCostPerTask: 11.31},
		{Slug: "grok-4-7-xhigh", IntelligenceIndex: 34, PriceIn: 2, PriceOut: 6, IndexCostPerTask: 14.89},
	}
}

func useBandFeed(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CAPTAIN_FRONTIER_COST_CAP", "")
	t.Cleanup(PerfResetToSnapshot)
	require.NoError(t, SetPerfModels(bandFeed()))
}

func TestFrontierCostCapIsTheDearerReferencePlusSlack(t *testing.T) {
	useBandFeed(t)
	assert.InDelta(t, 7.40*1.10, FrontierCostCap(), 1e-9)
}

func TestFrontierBandKeepsNeonOpusAstraAndDropsFableCarbonGrok(t *testing.T) {
	useBandFeed(t)
	for leg, in := range map[Leg]bool{
		LegClaude:   true,  // Opus 5.5 at xhigh, $7.40
		LegNeon:     true,  // $7.52
		LegCodexCLI: true,  // GPT-6.3 Astra at xhigh, $3.37
		LegCarbon:   false, // $8.80
		LegGrokMax:  false, // grok 4.7 at xhigh, $14.89
	} {
		assert.Equal(t, in, InFrontierBand(leg), string(leg))
	}
	c, ok := LegFrontierCost(LegClaude)
	require.True(t, ok)
	assert.Equal(t, 7.40, c, "the claude leg is priced at the effort /frontier runs it, not its Max row")
}

func TestFrontierBandEnvOverride(t *testing.T) {
	useBandFeed(t)
	t.Setenv("CAPTAIN_FRONTIER_COST_CAP", "off")
	assert.True(t, InFrontierBand(LegGrokMax))
	t.Setenv("CAPTAIN_FRONTIER_COST_CAP", "$20")
	assert.Equal(t, 20.0, FrontierCostCap())
	assert.True(t, InFrontierBand(LegGrokMax))
	t.Setenv("CAPTAIN_FRONTIER_COST_CAP", "5")
	assert.False(t, InFrontierBand(LegNeon))
	assert.True(t, InFrontierBand(LegCodexCLI))
}

func TestUnpricedLegStaysInTheBand(t *testing.T) {
	useBandFeed(t)
	_, ok := LegFrontierCost(LegCursor)
	assert.False(t, ok)
	assert.True(t, InFrontierBand(LegCursor))
}

func TestFableIsNotAutoAddedAboveTheBand(t *testing.T) {
	useBandFeed(t)
	models, _, _ := PerfModels()
	var fable AAModel
	for _, m := range models {
		if m.Slug == "claude-fable-5-2" {
			fable = m
		}
	}
	assert.False(t, ModelInFrontierBand(models, fable), "Fable 5.2 at xhigh is $18.26 a task")
}

func TestFrontierFailoverTriesTheBandFirst(t *testing.T) {
	useBandFeed(t)
	chain := FrontierChain(LegClaude)
	band := FrontierBandLegs()
	require.NotEmpty(t, band)
	assert.Contains(t, chain, LegNeon)
	// Every leg in the band comes before any leg above it.
	for _, l := range chain[:len(withinBand(chain))] {
		assert.True(t, InFrontierBand(l), "%s is above the band yet ahead of a leg inside it", l)
	}
	assert.Contains(t, chain, LegGrokMax, "a leg above the band stays a last resort")
}

func TestFrontierEffortTopsOutAtXHigh(t *testing.T) {
	assert.Equal(t, EffortXHigh, TierEffort("frontier", ClassHigh))
	assert.Equal(t, EffortXHigh, DecideEffort("frontier", ClassHigh, LegClaude, true, 3))
	args, _ := frontierCmdConfig("")
	assert.Contains(t, args, "xhigh")
}

func TestFableAutoPickIsOffByDefault(t *testing.T) {
	t.Setenv("CAPTAIN_FABLE", "")
	assert.False(t, FableFor(ClassHigh, EffortMax))
	t.Setenv("CAPTAIN_FABLE", "1")
	assert.True(t, FableFor(ClassHigh, EffortMax))
}
