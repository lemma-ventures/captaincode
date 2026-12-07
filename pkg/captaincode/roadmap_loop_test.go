package captaincode

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestRoadmapBriefLoopStopFollowsTheWaitFlag(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	why, ok := BuildRoadmapBrief(roadmapBoardFixture(now), 10, now).LoopStop()
	assert.True(t, ok, "nothing on the fixture is buildable")
	assert.Contains(t, why, "waits for you")

	board := roadmapBoardFixture(now)
	board.Items = append(board.Items, RoadmapItem{Key: "B2", ID: "B2", Title: "Ready work", Column: RoadmapOngoing, Status: "in progress"})
	_, ok = BuildRoadmapBrief(board, 10, now).LoopStop()
	assert.False(t, ok, "an on-going item is work a round can build")

	_, ok = (RoadmapBrief{}).LoopStop()
	assert.False(t, ok, "a brief with no flag does not stop a loop")

	_, ok = (RoadmapBrief{Flags: []RoadmapFlag{{Code: "waits_for_you", Text: "  "}}}).LoopStop()
	assert.False(t, ok, "a blank flag is not a reason to stop")
}

func BenchmarkRoadmapBriefLoopStop(b *testing.B) {
	brief := BuildRoadmapBrief(roadmapBoardFixture(time.Now()), 10, time.Now())
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := brief.LoopStop(); !ok {
			b.Fatal("expected stop")
		}
	}
}
