package captaincode

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const roadmapFixture = "# Plan\n" +
	"\n" +
	"### Build queue\n" +
	"\n" +
	"| ID | Item | Milestone | Status |\n" +
	"|---|---|---|---|\n" +
	"| Q1 | Correct stale statements | M1 | done (7 October, spec pass) |\n" +
	"| Q2 | Install a bundle with `captain bundle create|verify|install` | M2 | Implemented, not released. See [the contract](CONTRACT.md#fields) and `pkg/a.go`, commit `abc1234`. |\n" +
	"| Q3 | Selective refusal | M3 | in progress (dq-261116-0cd13b): step 1 built. A note\n" +
	"that continues on a second line; it names Q1. |\n" +
	"| Q4 | Live evidence | M3 | blocked: prepared runtime incomplete (7 October) |\n" +
	"| Q5 | Qualify a local model | M4 | blocked: N1 |\n" +
	"| N1 | Install a local model runtime | M4 | needs you |\n" +
	"| N2 | Run one task on a second machine | M4 | needs you, after Q3 |\n" +
	"| P1 | A trailing time window | M2 | proposed |\n" +
	"| F5 | Qualify the first host | M4 | After Q2: reuse the existing modules |\n" +
	"\n" +
	"### Measurements\n" +
	"\n" +
	"| Clients | Reads per second |\n" +
	"|---|---|\n" +
	"| 1 | 300 |\n" +
	"\n" +
	"### Steps\n" +
	"\n" +
	"| Step | Result | Size |\n" +
	"|---|---|---|\n" +
	"| 1 | Setup split | S |\n" +
	"| 2 | Signed prompt | M |\n" +
	"\n" +
	"```\n" +
	"| ID | Item | Status |\n" +
	"|---|---|---|\n" +
	"| X9 | Inside a code fence | done |\n" +
	"```\n" +
	"\n" +
	"#### Q3. Selective refusal\n" +
	"\n" +
	"The engine is `pkg/enforce.go`. Decision dq-261117-bb5-paths chose the paths.\n" +
	"\n" +
	"#### Q4. Live evidence\n" +
	"\n" +
	"Nothing yet.\n"

func roadmapByKey(t *testing.T, doc RoadmapDoc) map[string]RoadmapItem {
	t.Helper()
	out := map[string]RoadmapItem{}
	for _, it := range doc.Items {
		_, dup := out[it.Key]
		require.False(t, dup, "key %s twice", it.Key)
		out[it.Key] = it
	}
	return out
}

func TestParseRoadmapStatusTable(t *testing.T) {
	doc := ParseRoadmapDoc("docs/ROADMAP.md", []byte(roadmapFixture))
	items := roadmapByKey(t, doc)
	require.Len(t, doc.Items, 9, "the code fence and the tables with no status add no item")

	assert.Equal(t, RoadmapCompleted, items["Q1"].Column)
	assert.Equal(t, "done", items["Q1"].Status)
	assert.Equal(t, "M1", items["Q1"].Milestone)
	assert.Equal(t, "Build queue", items["Q1"].Group)

	q2 := items["Q2"]
	assert.Equal(t, RoadmapDone, q2.Column, "built and not released is done, not completed")
	assert.Equal(t, "Install a bundle with captain bundle create|verify|install", q2.Title, "a pipe in a code span does not split the row")
	assert.Equal(t, []string{"abc1234"}, q2.Refs.Commits)
	assert.Equal(t, []string{"pkg/a.go"}, q2.Refs.Files)
	assert.Equal(t, []string{"CONTRACT.md"}, q2.Refs.Docs)

	q3 := items["Q3"]
	assert.Equal(t, RoadmapOngoing, q3.Column)
	assert.Contains(t, q3.Detail, "continues on a second line", "a row with a hard line break is one row")
	assert.Equal(t, []string{"dq-261116-0cd13b", "dq-261117-bb5-paths"}, q3.Refs.Decisions, "the row and its section both count")
	assert.Equal(t, []string{"pkg/enforce.go"}, q3.Refs.Files)
	assert.Equal(t, []string{"Q1"}, q3.Refs.Mentions)
	require.NotNil(t, q3.Section)
	assert.Equal(t, "Q3. Selective refusal", q3.Section.Heading)

	q4 := items["Q4"]
	assert.Equal(t, RoadmapBacklog, q4.Column)
	assert.Equal(t, "prepared runtime incomplete", q4.Blocked)

	assert.Equal(t, []string{"N1"}, items["Q5"].Refs.Depends, "blocked: N1 is a dependency")
	assert.Equal(t, RoadmapReview, items["N1"].Column)
	assert.Equal(t, RoadmapReview, items["N2"].Column)
	assert.Equal(t, []string{"Q3"}, items["N2"].Refs.Depends)
	assert.True(t, items["P1"].Proposed)
	assert.Equal(t, RoadmapBacklog, items["F5"].Column)
	assert.Equal(t, []string{"Q2"}, items["F5"].Refs.Depends)

	require.Len(t, doc.Skipped, 1, "a plan with IDs and no status is named; a table of numbers is not")
	assert.Equal(t, "Steps", doc.Skipped[0].Group)
	assert.Equal(t, 2, doc.Skipped[0].Rows)
}

func TestParseRoadmapLifecycleMatrix(t *testing.T) {
	text := "## Lifecycle\n\n" +
		"| ID | Item | Dependencies | F | S | I | T | R |\n" +
		"|---|---|---|---|---|---|---|---|\n" +
		"| CH01 | [Mission](docs/STUDY.md) | None | X | D | D | D | D |\n" +
		"| CH02 | Threat model | CH01 | X | D | D | N | N |\n" +
		"| CH03 | Formal core | CH02 | D | P | N | N | N |\n" +
		"| CH04 | Intake | CH03 | N | N | N | N | N |\n" +
		"\n## Queue\n\n" +
		"| ID | Formalized | Specified | Implemented | Tested | Released |\n" +
		"|---|---|---|---|---|---|\n" +
		"| BB1 | not_applicable | done | done (16 November) | done | not_started |\n" +
		"\n" +
		"| ID | Item | Status |\n" +
		"|---|---|---|\n" +
		"| BB1 | Offline evaluator | in progress |\n"
	items := roadmapByKey(t, ParseRoadmapDoc("ROADMAP.md", []byte(text)))
	assert.Equal(t, RoadmapCompleted, items["CH01"].Column)
	assert.Equal(t, "Mission", items["CH01"].Title, "a link keeps its text")
	assert.Equal(t, RoadmapDone, items["CH02"].Column, "implemented, with later stages open")
	assert.Equal(t, []string{"CH01"}, items["CH02"].Refs.Depends)
	assert.Equal(t, RoadmapOngoing, items["CH03"].Column)
	assert.Equal(t, RoadmapBacklog, items["CH04"].Column)

	bb1 := items["BB1"]
	assert.Equal(t, RoadmapOngoing, bb1.Column, "a status table decides; the matrix adds its stages")
	assert.Equal(t, "Offline evaluator", bb1.Title)
	require.Len(t, bb1.Stages, 5)
	assert.Equal(t, "na", bb1.Stages[0].State)
	assert.Equal(t, "done", bb1.Stages[2].State)
	assert.Equal(t, "none", bb1.Stages[4].State)
}

func TestDeliveredRowsOpenWithTheirState(t *testing.T) {
	raw, err := os.ReadFile("../../docs/ROADMAP.md")
	require.NoError(t, err)
	doc := ParseRoadmapDoc("docs/ROADMAP.md", raw)
	got := map[string]RoadmapColumn{}
	for _, it := range doc.Items {
		if it.ID == "P7" || it.ID == "P8" {
			if _, ok := got[it.ID]; ok {
				t.Fatalf("id %s is on more than one row", it.ID)
			}
			got[it.ID] = it.Column
		}
	}
	assert.Equal(t, RoadmapCompleted, got["P7"], "steps 1-3 are delivered, so the row opens with done")
	assert.Equal(t, RoadmapDone, got["P8"], "the captain side is built and waits for a brain rebuild")
}

func TestClassifyRoadmapStatus(t *testing.T) {
	cases := []struct {
		status string
		want   RoadmapColumn
	}{
		{"done (7 October, spec pass)", RoadmapCompleted},
		{"Done", RoadmapCompleted},
		{"done: source, fixtures and live host acceptance", RoadmapCompleted},
		{"✅ Complete 2026-04-19", RoadmapCompleted},
		{"✅", RoadmapCompleted},
		{"🟢 Real exists", RoadmapCompleted},
		{"LANDED", RoadmapCompleted},
		{"done, not released: the bundle waits for a clean account", RoadmapDone},
		{"Implemented, not released (14 November 2026)", RoadmapDone},
		{"Built behind a flag", RoadmapDone},
		{"in progress (16 November 2026): this host first", RoadmapOngoing},
		{"steps 1–2 done (16 November 2026)", RoadmapOngoing},
		{"🟡 Partial", RoadmapOngoing},
		{"3/7 delivered", RoadmapOngoing},
		{"needs you", RoadmapReview},
		{"needs you, after Q11", RoadmapReview},
		{"awaiting approval of the spend", RoadmapReview},
		{"blocked: needs owner approval", RoadmapReview},
		{"done, and it needs you for the release sign-off", RoadmapReview},
		{"blocked: N1", RoadmapBacklog},
		{"proposed", RoadmapBacklog},
		{"deferred", RoadmapBacklog},
		{"Planned; requires a durable runtime", RoadmapBacklog},
		{"Next; required before machine pairing", RoadmapBacklog},
		{"After F4: reuse tagged discovery", RoadmapBacklog},
		{"🔴 Not started", RoadmapBacklog},
		{"🔒 Gated", RoadmapBacklog},
		{"specified", RoadmapBacklog},
		{"", RoadmapBacklog},
		{"—", RoadmapBacklog},
	}
	for _, c := range cases {
		got := ClassifyRoadmapStatus(c.status)
		assert.Equal(t, c.want, got.Column, "%q: %s", c.status, got.Why)
		assert.NotEmpty(t, got.Why, "%q", c.status)
		assert.False(t, got.Uncertain, "%q is a known status", c.status)
	}
	assert.True(t, ClassifyRoadmapStatus("Next; required before pairing").Next)
	assert.True(t, ClassifyRoadmapStatus("proposed").Proposed)
	assert.Equal(t, "marked as gated", ClassifyRoadmapStatus("🔒 Gated").Blocked)
	// The reason keeps its own case and is cut from the text itself: a mark
	// in front, or a letter that grows in lower case, moves no offset.
	assert.Equal(t, "N1 and the Vendor", ClassifyRoadmapStatus("🔒 Blocked: N1 and the Vendor. Later.").Blocked)
	assert.Equal(t, "İİİİ", ClassifyRoadmapStatus("BLOCKED on İİİİ").Blocked)
	assert.Equal(t, "no reason given", ClassifyRoadmapStatus("blocked").Blocked)

	unclear := ClassifyRoadmapStatus("Harness, runbook and transport exist")
	assert.Equal(t, RoadmapBacklog, unclear.Column)
	assert.True(t, unclear.Uncertain, "a status with no state word is placed, and marked as unclear")
	assert.True(t, ClassifyRoadmapStatus("Browser caller side implemented 14 November").Uncertain)
	assert.Equal(t, RoadmapDone, ClassifyRoadmapStatus("Browser caller side implemented 14 November").Column)
}

func TestParseRoadmapRowWithoutID(t *testing.T) {
	text := "| Area | Status |\n|---|---|\n| Captain staging smoke | Next |\n| Main CI and deploy | Done |\n"
	doc := ParseRoadmapDoc("docs/ROADMAP.md", []byte(text))
	require.Len(t, doc.Items, 2)
	assert.Equal(t, "", doc.Items[0].ID)
	assert.Equal(t, "captain-staging-smoke", doc.Items[0].Key, "a row with no ID gets a key from its title")
	assert.True(t, doc.Items[0].Next)
	assert.Equal(t, RoadmapCompleted, doc.Items[1].Column)
}

func TestParseRoadmapRefusesWhatIsNotADocument(t *testing.T) {
	big := bytes.Repeat([]byte("a"), RoadmapDocBytes+1)
	assert.Empty(t, ParseRoadmapDoc("ROADMAP.md", big).Items, "a file past the size limit is not read")
	bad := append([]byte("| ID | Status |\n|---|---|\n| Q1 | done |\n"), 0xff, 0xfe)
	assert.Empty(t, ParseRoadmapDoc("ROADMAP.md", bad).Items, "bytes that are not UTF-8 are not read")

	hostile := "| ID | Item | Status |\n|---|---|---|\n" +
		"| Q1 | `../../etc/passwd` and `/abs/path` and `a/../b` | done `--flag` `zzzzzzz` |\n"
	doc := ParseRoadmapDoc("ROADMAP.md", []byte(hostile))
	require.Len(t, doc.Items, 1)
	assert.Empty(t, doc.Items[0].Refs.Files, "a path that leaves the repository is not a reference")
	assert.Empty(t, doc.Items[0].Refs.Commits, "letters that are not hex are not a revision")

	var many strings.Builder
	many.WriteString("| ID | Status |\n|---|---|\n")
	for i := 0; i < roadmapMaxItems+50; i++ {
		many.WriteString("| A" + strings.Repeat("1", 1) + string(rune('a'+i%26)) + " | done |\n")
	}
	assert.LessOrEqual(t, len(ParseRoadmapDoc("ROADMAP.md", []byte(many.String())).Items), roadmapMaxItems)
}

func TestRoadmapIDsIn(t *testing.T) {
	got := roadmapIDsIn("BB5 and M3.2, then GAL-250; F6. Not pre-BB7, not BB5 twice, not BB9_x.")
	assert.Equal(t, []string{"BB5", "M3.2", "GAL-250", "F6"}, got, "an ID is a whole word, listed once")
	assert.Empty(t, roadmapIDsIn("no id here"))
}

func BenchmarkParseRoadmapDoc(b *testing.B) {
	data := []byte(strings.Repeat(roadmapFixture, 40))
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		ParseRoadmapDoc("docs/ROADMAP.md", data)
	}
}
