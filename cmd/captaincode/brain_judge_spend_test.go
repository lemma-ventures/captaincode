package main

import (
	"encoding/json"
	"testing"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Judge calls on a priced leg (carbon judged ~138 runs by 17 Nov) were
// charged to the task tree but never shown beside the run they judged. The
// panel's spend is summed, with a status that never calls an estimate a bill.
func TestJudgeSpendSumsThePanelAndSaysHowItIsKnown(t *testing.T) {
	var s judgeSpend
	assert.Equal(t, captaincode.UsageStatus(""), s.Status(), "no judge, no status")

	billed := captaincode.ResultUsage(captaincode.LegCarbon, captaincode.Result{CostUSD: 0.03, CostSource: captaincode.CostSourceOpencode, Tokens: 9000})
	s = s.add(billed)
	assert.Equal(t, captaincode.UsageMeasured, s.Status())

	estimated := captaincode.ResultUsage(captaincode.LegKimi, captaincode.Result{Tokens: 8000})
	require.Equal(t, captaincode.UsageEstimated, estimated.CostStatus)
	panel := s.plus(judgeSpend{}.add(estimated))
	assert.Equal(t, 2, panel.Calls)
	assert.InDelta(t, 0.03+estimated.CostUSD, panel.CostUSD, 1e-9)
	assert.Equal(t, captaincode.UsageEstimated, panel.Status(), "one estimate makes the total an estimate")

	failed := judgeSpend{}.add(captaincode.ResultUsage(captaincode.LegCarbon, captaincode.Result{}))
	assert.Equal(t, captaincode.UsageUnknown, failed.Status(), "a call that reported nothing is unknown, not $0 measured")
}

func TestEventCarriesJudgeCostApartFromTheWorkers(t *testing.T) {
	ev := captaincode.Event{Leg: captaincode.LegKimi, CostUSD: 2.0, CostStatus: captaincode.UsageMeasured,
		Judge: captaincode.LegCarbon, JudgeCostUSD: 0.04, JudgeCostStatus: captaincode.UsageMeasured}
	b, err := json.Marshal(ev)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(b, &m))
	assert.Equal(t, 2.0, m["cost_usd"])
	assert.Equal(t, 0.04, m["judge_cost_usd"])
	assert.Equal(t, "measured", m["judge_cost_status"])
}
