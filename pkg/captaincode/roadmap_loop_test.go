package captaincode

import (
	"strconv"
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

func TestRoadmapBriefLoopStopWhenNothingCanStart(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name  string
		items []RoadmapItem
		want  bool
		part  string
	}{
		{
			name:  "blocked only",
			items: []RoadmapItem{{Key: "A", ID: "A", Title: "Wait", Column: RoadmapBacklog, Blocked: "the vendor"}},
			want:  true,
			part:  "waits for you",
		},
		{
			name: "waits on another item",
			items: []RoadmapItem{
				{Key: "A", ID: "A", Title: "Hold", Column: RoadmapBacklog, Blocked: "the vendor"},
				{Key: "B", ID: "B", Title: "After A", Column: RoadmapBacklog, Refs: RoadmapRefs{Depends: []string{"A"}}},
			},
			want: true,
			part: "waits for you",
		},
		{
			name:  "proposed only",
			items: []RoadmapItem{{Key: "P", ID: "P", Title: "Idea", Column: RoadmapBacklog, Proposed: true}},
			want:  true,
			part:  "waits for you",
		},
		{
			name:  "completed only",
			items: []RoadmapItem{{Key: "C", ID: "C", Title: "Closed", Column: RoadmapCompleted}},
			want:  true,
			part:  "Every item is completed",
		},
		{
			name:  "already built",
			items: []RoadmapItem{{Key: "D", ID: "D", Title: "Built", Column: RoadmapDone}},
			want:  true,
			part:  "already built",
		},
		{
			name: "built and blocked",
			items: []RoadmapItem{
				{Key: "D", ID: "D", Title: "Built", Column: RoadmapDone},
				{Key: "A", ID: "A", Title: "Wait", Column: RoadmapBacklog, Blocked: "the vendor"},
			},
			want: true,
			part: "waits for you",
		},
		{
			name:  "ready backlog",
			items: []RoadmapItem{{Key: "R", ID: "R", Title: "Ready", Column: RoadmapBacklog}},
			want:  false,
		},
		{
			name: "after a completed item",
			items: []RoadmapItem{
				{Key: "C", ID: "C", Title: "Closed", Column: RoadmapCompleted},
				{Key: "R", ID: "R", Title: "Ready", Column: RoadmapBacklog, Refs: RoadmapRefs{Depends: []string{"C"}}},
			},
			want: false,
		},
		{
			name: "on-going keeps the loop",
			items: []RoadmapItem{
				{Key: "D", ID: "D", Title: "Built", Column: RoadmapDone},
				{Key: "G", ID: "G", Title: "Active", Column: RoadmapOngoing},
			},
			want: false,
		},
		{name: "empty", items: nil, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			why, ok := BuildRoadmapBrief(RoadmapBoard{Repo: "sample", Items: tc.items}, 10, now).LoopStop()
			assert.Equal(t, tc.want, ok)
			if tc.part != "" {
				assert.Contains(t, why, tc.part)
			} else {
				assert.Empty(t, why)
			}
		})
	}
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

func BenchmarkRoadmapBriefNothingLeft(b *testing.B) {
	items := make([]RoadmapItem, 200)
	for i := range items {
		id := "B" + strconv.Itoa(i)
		items[i] = RoadmapItem{Key: id, ID: id, Title: "Blocked", Column: RoadmapBacklog, Blocked: "the vendor"}
	}
	board := RoadmapBoard{Repo: "sample", Items: items}
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := BuildRoadmapBrief(board, 10, now).LoopStop(); !ok {
			b.Fatal("expected stop")
		}
	}
}
