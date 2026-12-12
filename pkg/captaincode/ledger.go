package captaincode

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Ledger is captain's local state: per-directory opencode sessions,
// per-(leg,cwd) conversation threads, per-leg cooldowns, and a capped
// decision/outcome log powering `captain why` / `captain quota` / `captain
// stats`. JSON on disk; upgrade to SQLite when history outgrows it
// (CAPTAIN_CODE_SPEC.md §6).
type Ledger struct {
	Sessions      map[string]string    `json:"sessions"`   // logical name (e.g. "__captain__") -> opencode session id
	Threads       map[string]ThreadRef `json:"threads"`    // "<leg>@<cwd>" -> the leg's persistent opencode session for that project - real memory/thread reuse across captain invocations, not a fresh session every dispatch
	Cooldowns     map[Leg]time.Time    `json:"cooldowns"`  // leg -> open-again time
	WorkerSeq     int                  `json:"worker_seq"` // monotonic worker tab number
	Events        []Event              `json:"events"`
	Charges       []Charge             `json:"charges,omitempty"`        // versioned task/stage/attempt/call accounting (accounting.go)
	Decisions     []Decision           `json:"decisions,omitempty"`      // why each task went where it went (decision.go)
	Shadows       []ShadowRecord       `json:"shadows,omitempty"`        // decision-leg answers beside choices no decision record covers (shadow.go)
	Quotas        map[Leg]Quota        `json:"quotas,omitempty"`         // last observed quota state per leg (quota.go, M2.3)
	Budgets       []Budget             `json:"budgets,omitempty"`        // shared resource envelopes per root task (budget.go, M2.4)
	TaskStates    []TaskState          `json:"task_states,omitempty"`    // durable lifecycle per task (lifecycle.go, M3.3)
	AttemptStates []AttemptState       `json:"attempt_states,omitempty"` // durable lifecycle per attempt (lifecycle.go, M3.3)
	Submissions   []TaskSubmission     `json:"submissions,omitempty"`
	Handoffs      []HandoffBrief       `json:"handoffs,omitempty"`   // structured handoff briefs per task (handoff.go, M3.5)
	Outcomes      []OutcomeEvidence    `json:"outcomes,omitempty"`   // task-wide acceptance evidence (outcome.go, M5.1)
	SkillUses     []SkillUse           `json:"skill_uses,omitempty"` // what each stocked skill was worth (skilluse.go, M3.9)
	Snapshots     []PolicySnapshot     `json:"snapshots,omitempty"`  // versioned policy snapshots (policy.go, M5.4)
	Canaries      []Canary             `json:"canaries,omitempty"`   // bounded opt-in canaries (policy.go, M5.4)
	// DirectorMode is the standing director policy (director_pick.go):
	// "frontier" | "quality" | "auto", or "fixed:<leg>" for a pinned leg;
	// "" means the env/default director. Set by /captain <word>, kept across
	// brain restarts.
	DirectorMode string `json:"director_mode,omitempty"`
	// Steer is the standing routing mix (steer.go). Set by /captain more|less
	// and by an assignment (`oss=20% …`). Empty means the default, which
	// does not bias the ranking.
	Steer SteerMix `json:"steer,omitempty"`
	// LaneRuns is where /frontier, /quality and /save sent their recent
	// turns (lanes.go): the count the balancer evens out. Capped at
	// maxLaneRuns, merged across processes like the other logs.
	LaneRuns []LaneRun `json:"lane_runs,omitempty"`
	// BenchedHosts: a host that stalled three runs in a row, and when its
	// legs open again (routes.go).
	BenchedHosts map[string]time.Time `json:"benched_hosts,omitempty"`
	history      *historyCache        // the journal's events, read for the scorecards (journal_history.go)
	// MemoryExposure is the lesson arms assigned to each task (P2). Capped
	// like the lifecycle log. Not a second learning store: Euclid keeps the
	// events; this map is what Captain sends when the task settles.
	MemoryExposure map[string]TaskExposure `json:"memory_exposure,omitempty"`
	outcomeQueue   []OutcomeNotice
	path           string
	// The size and mtime this process last wrote, so a save can tell that no
	// other writer has touched the file and skip re-reading it (Save).
	wroteSize int64
	wroteAt   time.Time
	// The brain defers its saves (DeferSaves): Save marks the ledger dirty
	// and SaveDirty writes it, once, from one goroutine.
	deferSaves bool
	dirty      atomic.Bool
	saveMu     sync.Mutex
}

// ThreadRef is a persisted opencode session identity for one leg in one
// project directory: reusing it across turns is what gives that leg real
// conversational memory (the worker recalls earlier turns), same as an
// OpenCode/Claude Code/Codex chat session naturally would.
type ThreadRef struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
}

// ThreadKey identifies a leg's persistent thread for the given directory.
func ThreadKey(leg Leg, cwd string) string {
	return string(leg) + "@" + cwd
}

// ResetThreads drops all persisted threads for cwd, so the next dispatch to
// any leg starts a brand-new, memory-free session (e.g. `/new` in the REPL).
func (l *Ledger) ResetThreads(cwd string) {
	suffix := "@" + cwd
	for k := range l.Threads {
		if len(k) > len(suffix) && k[len(k)-len(suffix):] == suffix {
			delete(l.Threads, k)
		}
	}
}

// NextWorkerSeq numbers worker sessions (the <#> in w-<model>-<#> tabs).
func (l *Ledger) NextWorkerSeq() int {
	l.WorkerSeq++
	return l.WorkerSeq
}

type Event struct {
	TokenUsage    *TokenUsage      `json:"token_usage,omitempty"`
	TTFTMs        *int64           `json:"ttft_ms,omitempty"`
	FirstOutputMs *int64           `json:"first_output_ms,omitempty"`
	ToolSchema    *ToolSchemaUsage `json:"tool_schema,omitempty"`
	At            time.Time        `json:"at"`
	Task          string           `json:"task"`
	Class         Class            `json:"class"`
	Leg           Leg              `json:"leg"`
	Reason        string           `json:"reason"`
	Outcome       string           `json:"outcome"` // ok | fail | rate_limited
	Tokens        int              `json:"tokens"`
	CostUSD       float64          `json:"cost_usd,omitempty"`
	Duration      int64            `json:"duration_ms"`
	Iter          int              `json:"iter,omitempty"`
	Quality       float64          `json:"quality,omitempty"` // manager assessment 0-10; 0 = unscored
	Verdict       string           `json:"verdict,omitempty"`
	Team          string           `json:"team,omitempty"` // canonical ensemble key (TeamKey) on fan-out runs; an event with Team set and NO Leg is the ensemble-level aggregate
	Workflow      string           `json:"workflow,omitempty"`
	Domain        string           `json:"domain,omitempty"` // triaged work domain (code|editorial|research|general), for per-domain priors // canonical CWL key (Workflow.Key) on user-designed workflow runs; an event with Workflow set and NO Leg is the workflow-level aggregate
	Error         string           `json:"error,omitempty"`  // captured on fail/rate_limited, for `captain why` diagnosis
	// Accounting identity (M1.2): which task this run belongs to and which
	// attempt of it this was, so a decision row can be joined to the charges
	// it caused. CostStatus says whether CostUSD was billed, priced by us, or
	// simply not reported - a $0 with no status is the bug this replaces.
	TaskID     string      `json:"task_id,omitempty"`
	AttemptID  string      `json:"attempt_id,omitempty"`
	CostStatus UsageStatus `json:"cost_status,omitempty"`
	// Routing attribution (stage 1). Class above is the class that ROUTED,
	// not the old keyword classifier's; the rest is what the scorecards
	// could never learn from because it was never written down: who settled
	// the class and how sure, the effort the worker was asked for, the model
	// it ran as, the path that chose it, and which attempt of the task this
	// run was - a repair or an escalation is 2+ and names the leg whose
	// objective failure it answers.
	ClassBy    string  `json:"class_by,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
	Effort     Effort  `json:"effort,omitempty"`
	Model      string  `json:"model,omitempty"`
	// ModelResolved says how Model was known: "observed" (the provider
	// reported it), "pinned" (captain passed it explicitly, e.g. codex -m)
	// or "projected" (computed from configuration and aliases).
	ModelResolved string `json:"model_resolved,omitempty"`
	// Route is the transport and provider the run went through
	// ("opencode:openrouter", "claude-cli"): one model id can be served by
	// different providers.
	Route string `json:"route,omitempty"`
	// Judge is the leg that judged this run on the rubric, from another
	// vendor than the worker, and JudgePass its verdict (SCORING.md Phase
	// 2). A weak observation: it counts by how often that judge agreed with
	// tests it could be checked against.
	Judge     Leg  `json:"judge,omitempty"`
	JudgePass bool `json:"judge_pass,omitempty"`
	// Judges is the panel when more than one leg judged the run (two
	// vendors, neither the worker's); Judge is its first.
	Judges []Leg `json:"judges,omitempty"`
	// JudgeCostUSD is what judging this run cost, every judge call summed
	// (failed calls included), and JudgeCostStatus how well that is known.
	// It is NOT part of CostUSD, which stays the worker's own bill; the
	// calls themselves are charge rows labelled "judge" under the task.
	JudgeCostUSD    float64     `json:"judge_cost_usd,omitempty"`
	JudgeCostStatus UsageStatus `json:"judge_cost_status,omitempty"`
	Path            string      `json:"path,omitempty"`
	Attempt         int         `json:"attempt,omitempty"`
	EscalatedFrom   Leg         `json:"escalated_from,omitempty"`
}

// LegStats is the 3-axis scorecard (performance, quality, cost) per leg,
// aggregated from recorded events. Fed back into the manager's Plan prompt
// so routing improves with evidence - the local seed of PERFORMANCE_TRACKING.md.
type LegStats struct {
	N             int
	Scored        int     // how many of the N runs have a manager quality score
	AvgQuality    float64 // over scored ok-events only; meaningless when Scored==0
	AvgDurationMs int64
	AvgTokens     int
	TotalCostUSD  float64              // sum of real $ cost where the leg reports it (0 for subscription legs)
	Fails         int                  // PROVIDER-fault failures (stalls, outages, empty answers) - reliability is a routing signal
	HarnessFails  int                  // failures that were OUR bugs (auth, keychain, crash residue) - never held against the model
	ByClass       map[Class]ClassStat  // quality broken down per task class - a leg strong on medium can be weak on high
	ByDomain      map[Domain]ClassStat // quality per work domain (code/editorial/research/general)
	LastAt        time.Time            // most recent run of any outcome; the freshness of everything above (M2.1)
	// Host is where the leg runs now (routes.go). Duration and Fails count
	// only runs on it: a move to another host starts speed and reliability
	// over. HostSince dates its first run there; OtherHostRuns counts the
	// runs left out.
	Host          string
	HostSince     time.Time
	OtherHostRuns int
	MovedFrom     string         // the known host it ran on before ("" when the earlier runs carry no host)
	FailCauses    map[string]int // every failure by cause (routes.go FailCause), all hosts
	// Decided and Rejected count the leg's informative outcomes (checks,
	// commits, re-prompts, reviews, regressions - not silence) and how many
	// turned the work down (quality_evidence.go).
	Decided  int
	Rejected int
	// Speed is the median time of the leg's ok runs on its current host, per
	// class ("" = all classes): what the /speed lane ranks by (speed.go).
	Speed map[Class]SpeedStat
}

// SpeedStat is a median run time over N ok runs.
type SpeedStat struct {
	N        int
	MedianMs int64
}

// ClassStat is one (leg-or-team, class) quality bucket.
type ClassStat struct {
	N          int
	Scored     int
	AvgQuality float64
}

// classAgg accumulates ClassStat buckets.
type classAgg map[Class]*struct {
	n, scored int
	q, w      float64
}

func (c classAgg) add(e Event) {
	b, ok := c[e.Class]
	if !ok {
		b = &struct {
			n, scored int
			q, w      float64
		}{}
		c[e.Class] = b
	}
	b.n++
	if w := qualityWeight(e); w > 0 {
		b.scored++
		b.w += w
		b.q += w * e.Quality
	}
}

func (c classAgg) finish() map[Class]ClassStat {
	if len(c) == 0 {
		return nil
	}
	out := map[Class]ClassStat{}
	for cl, b := range c {
		st := ClassStat{N: b.n, Scored: b.scored}
		if b.w > 0 {
			st.AvgQuality = b.q / b.w
		}
		out[cl] = st
	}
	return out
}

// TeamKey canonicalizes a fan-out worker set into an ensemble identity:
// sorted, deduped, "+"-joined. One leg is not a team (empty key) - solo runs
// stay on the per-leg scorecards.
func TeamKey(legs []Leg) string {
	seen := map[Leg]bool{}
	names := []string{}
	for _, l := range legs {
		if l != "" && !seen[l] {
			seen[l] = true
			names = append(names, string(l))
		}
	}
	if len(names) < 2 {
		return ""
	}
	sort.Strings(names)
	return strings.Join(names, "+")
}

// TeamStat is an ensemble's scorecard, built from aggregate team events
// (Team set, no Leg) - the unit that lets routing learn "this COMBINATION of
// models works on this class of task".
type TeamStat struct {
	N          int
	Scored     int
	AvgQuality float64
	ByClass    map[Class]ClassStat
}

// TeamStats aggregates ensemble-level events per canonical team key.
func (l *Ledger) TeamStats() map[string]TeamStat {
	type agg struct {
		n, scored int
		q         float64
		byClass   classAgg
	}
	sum := map[string]*agg{}
	for _, e := range l.Events {
		if e.Team == "" || e.Leg != "" || e.Outcome != "ok" {
			continue // only ensemble-level aggregates
		}
		a, ok := sum[e.Team]
		if !ok {
			a = &agg{byClass: classAgg{}}
			sum[e.Team] = a
		}
		a.n++
		if e.Quality > 0 {
			a.scored++
			a.q += e.Quality
		}
		a.byClass.add(e)
	}
	out := map[string]TeamStat{}
	for team, a := range sum {
		ts := TeamStat{N: a.n, Scored: a.scored, ByClass: a.byClass.finish()}
		if a.scored > 0 {
			ts.AvgQuality = a.q / float64(a.scored)
		}
		out[team] = ts
	}
	return out
}

func (l *Ledger) Stats() map[Leg]LegStats {
	st := statsOf(l.statsEvents())
	foldOutcomes(st, l.statsOutcomes())
	return st
}

func statsOf(events []Event) map[Leg]LegStats {
	// A leg's current host: speed and reliability count only its runs there
	// once it has any (routes.go). Runs from before routes were recorded
	// ("unknown") belong to another host as soon as the current one has a run.
	curHost := map[Leg]string{}
	hasCur := map[Leg]bool{}
	since := map[Leg]time.Time{}
	for _, e := range events {
		if e.Leg == "" {
			continue
		}
		if _, ok := curHost[e.Leg]; !ok {
			curHost[e.Leg] = HostOfLeg(e.Leg)
		}
		if HostOf(e) == curHost[e.Leg] {
			if !hasCur[e.Leg] || e.At.Before(since[e.Leg]) {
				since[e.Leg] = e.At
			}
			hasCur[e.Leg] = true
		}
	}
	// A run on another known host never counts for speed and reliability; a
	// run whose host was not recorded counts until the current host has runs
	// of its own.
	onCur := func(e Event) bool {
		h := HostOf(e)
		return h == curHost[e.Leg] || (h == "unknown" && !hasCur[e.Leg])
	}
	movedFrom := map[Leg]string{}
	other := map[Leg]int{}
	causes := map[Leg]map[string]int{}
	durs := map[Leg]map[Class][]int64{}
	sum := map[Leg]*struct {
		n, scored     int
		q, cost, w    float64
		durMs, tokens int64
		durN          int
	}{}
	byClass := map[Leg]classAgg{}
	byDomain := map[Leg]map[Domain]*struct {
		n, scored int
		q, w      float64
	}{}
	fails := map[Leg]int{}
	harness := map[Leg]int{}
	last := map[Leg]time.Time{}
	for _, e := range events {
		if e.Leg != "" && e.At.After(last[e.Leg]) {
			last[e.Leg] = e.At // a failed run still dates the evidence
		}
		if e.Leg != "" && !onCur(e) {
			other[e.Leg]++
			if h := HostOf(e); h != "unknown" {
				movedFrom[e.Leg] = h // the latest known host before this one
			}
		}
		if e.Leg != "" && e.Outcome != "ok" {
			cause := FailCause(e.Error)
			if causes[e.Leg] == nil {
				causes[e.Leg] = map[string]int{}
			}
			causes[e.Leg][cause]++
			// Harness faults (our bugs, a dead login, a user's stop) must not
			// read as model unreliability - claude "failed" 15× during the
			// keychain incident while being the best-rated leg (usage
			// analysis F1/I4). A host failure counts only on the current host.
			switch {
			case !countsAgainstModel(cause):
				harness[e.Leg]++
			case onCur(e):
				fails[e.Leg]++
			}
		}
		if e.Outcome != "ok" || e.Leg == "" {
			continue // team aggregates (no leg) have their own TeamStats
		}
		// Class-conditioned priors describe how well the ROUTER's own choices
		// work out. A workflow's legs were chosen by the user and its task was
		// never classified by a director, so those runs stay out of ByClass -
		// they still count for N, duration, cost, reliability and the leg's
		// overall assessed quality (spec: WORKFLOW_LANGUAGE.md §6).
		if e.Workflow == "" {
			if byClass[e.Leg] == nil {
				byClass[e.Leg] = classAgg{}
			}
			byClass[e.Leg].add(e)
		}
		if e.Domain != "" {
			if byDomain[e.Leg] == nil {
				byDomain[e.Leg] = map[Domain]*struct {
					n, scored int
					q, w      float64
				}{}
			}
			b := byDomain[e.Leg][Domain(e.Domain)]
			if b == nil {
				b = &struct {
					n, scored int
					q, w      float64
				}{}
				byDomain[e.Leg][Domain(e.Domain)] = b
			}
			b.n++
			if w := qualityWeight(e); w > 0 {
				b.scored++
				b.w += w
				b.q += w * e.Quality
			}
		}
		s, ok := sum[e.Leg]
		if !ok {
			s = &struct {
				n, scored     int
				q, cost, w    float64
				durMs, tokens int64
				durN          int
			}{}
			sum[e.Leg] = s
		}
		s.n++
		if onCur(e) {
			s.durN++
			s.durMs += e.Duration
			if e.Duration > 0 {
				if durs[e.Leg] == nil {
					durs[e.Leg] = map[Class][]int64{}
				}
				durs[e.Leg][e.Class] = append(durs[e.Leg][e.Class], e.Duration)
				durs[e.Leg][""] = append(durs[e.Leg][""], e.Duration)
			}
		}
		s.tokens += int64(e.Tokens)
		s.cost += e.CostUSD
		if w := qualityWeight(e); w > 0 {
			s.w += w
			s.q += w * e.Quality
		}
	}
	out := map[Leg]LegStats{}
	for leg, n := range fails {
		if _, ok := sum[leg]; !ok {
			out[leg] = LegStats{Fails: n}
		}
	}
	for leg, n := range harness {
		if st, ok := out[leg]; ok {
			st.HarnessFails = n
			out[leg] = st
		} else if _, seen := sum[leg]; !seen {
			out[leg] = LegStats{HarnessFails: n}
		}
	}
	for leg, s := range sum {
		// Scored is the weighted evidence: a cross-vendor judge's score
		// counts one, an unattributed one half (quality_evidence.go).
		s.scored = int(math.Round(s.w))
		if s.w > 0 && s.scored == 0 {
			s.scored = 1
		}
		st := LegStats{N: s.n, Scored: s.scored, AvgTokens: int(s.tokens / int64(s.n)), TotalCostUSD: s.cost, Fails: fails[leg], HarnessFails: harness[leg], ByClass: byClass[leg].finish()}
		if s.durN > 0 {
			st.AvgDurationMs = s.durMs / int64(s.durN)
		}
		if d := durs[leg]; len(d) > 0 {
			st.Speed = map[Class]SpeedStat{}
			for c, v := range d {
				st.Speed[c] = SpeedStat{N: len(v), MedianMs: medianMs(v)}
			}
		}
		if s.w > 0 {
			st.AvgQuality = s.q / s.w
		}
		if bd := byDomain[leg]; len(bd) > 0 {
			st.ByDomain = map[Domain]ClassStat{}
			for d, b := range bd {
				cs := ClassStat{N: b.n, Scored: b.scored}
				if b.w > 0 {
					cs.AvgQuality = b.q / b.w
				}
				st.ByDomain[d] = cs
			}
		}
		out[leg] = st
	}
	for leg, at := range last {
		st, ok := out[leg]
		if !ok {
			continue // a leg with neither ok runs nor failures has no stats row
		}
		st.LastAt = at
		st.Host, st.OtherHostRuns, st.FailCauses, st.MovedFrom = curHost[leg], other[leg], causes[leg], movedFrom[leg]
		if hasCur[leg] {
			st.HostSince = since[leg]
		}
		out[leg] = st
	}
	return out
}

// The lifecycle collections used to grow without a cap. On this machine
// state.json reached 11.4 MB - 5.2 MB of it attempt_states, 694 rows - and
// Save() re-read, merged, re-marshalled and rewrote the whole file under the
// brain's global lock on every worker completion, route decision and shadow.
// At ~0.15s a save, with three sidebar polls a second per TUI queued behind
// the same lock, the brain saturated and stopped answering (2026-09-24).
// A finished attempt is history: the recent ones are kept for `captain
// outcomes`/`task inspect`, the rest are dropped. Anything NOT terminal is
// always kept - recovery reads it.
const (
	maxTaskStates    = 300
	maxAttemptStates = 400
)

const maxEvents = 500

// NewLedger creates an uninitialized ledger bound to path.
func NewLedger(path string) *Ledger {
	return &Ledger{
		Sessions:  map[string]string{},
		Threads:   map[string]ThreadRef{},
		Cooldowns: map[Leg]time.Time{},
		path:      path,
	}
}

// Reload reads the ledger state from disk.
func (l *Ledger) Reload() error {
	if l.path == "" {
		return nil
	}
	data, err := os.ReadFile(l.path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, l)
}

func LoadLedger() (*Ledger, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, ".captaincode")
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		_ = os.Rename(filepath.Join(home, ".superagent"), dir) // carry over pre-rename state
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// A state directory an older build made is 0755; bring it back to 0700
	// like every other captain state directory. Existing owners and group
	// bits on files inside are untouched.
	if info, err := os.Lstat(dir); err == nil && info.Mode().IsDir() && info.Mode().Perm() != 0o700 {
		_ = os.Chmod(dir, 0o700)
	}
	l := &Ledger{
		Sessions:  map[string]string{},
		Threads:   map[string]ThreadRef{},
		Cooldowns: map[Leg]time.Time{},
		path:      filepath.Join(dir, "state.json"),
	}
	data, err := os.ReadFile(l.path)
	if err == nil {
		_ = json.Unmarshal(data, l) // corrupt state starts fresh, never blocks
	}
	if l.Threads == nil { // upgrading state.json written before Threads existed
		l.Threads = map[string]ThreadRef{}
	}
	return l, nil
}

// Persistent says whether this ledger has a file behind it. A background
// charge (memory consolidation) saves itself because no turn follows that
// would; an in-memory ledger must not be asked to write to "".
func (l *Ledger) Persistent() bool { return l.path != "" }

func (l *Ledger) Save() error {
	if l.path == "" {
		return nil
	}
	if l.deferSaves {
		l.dirty.Store(true)
		return nil
	}
	l.saveMu.Lock()
	defer l.saveMu.Unlock()
	data, err := l.prepareSave()
	if err != nil {
		return err
	}
	return l.writeSave(data)
}

// DeferSaves makes Save only mark the ledger dirty; SaveDirty writes it. For
// the brain, which calls Save under its global lock on every completion,
// route and shadow (about 45 call sites): writing the whole file there held
// the lock through the disk write each time, and a 184 MB state.json made
// that the queue every sidebar poll and finishing turn waited in
// (2026-10-18). A one-shot CLI process keeps saving at once.
func (l *Ledger) DeferSaves() { l.deferSaves = true }

// SaveDirty writes a deferred ledger if a Save asked for it since the last
// write. lock is the caller's lock over the ledger: it is held while the
// rows are merged, trimmed and encoded, and released before the disk write.
func (l *Ledger) SaveDirty(lock sync.Locker) error {
	l.saveMu.Lock()
	defer l.saveMu.Unlock()
	if l.path == "" || !l.dirty.Swap(false) {
		return nil
	}
	lock.Lock()
	data, err := l.prepareSave()
	lock.Unlock()
	if err == nil {
		err = l.writeSave(data)
	}
	if err != nil {
		l.dirty.Store(true) // try again next time
	}
	return err
}

// prepareSave merges, trims and encodes the ledger. The caller holds
// whatever lock guards the ledger's rows, and saveMu.
func (l *Ledger) prepareSave() ([]byte, error) {
	// Several processes share state.json: the long-lived brain and any CLI
	// invocation each load it once and write back. A stale writer would drop
	// the rows another process appended while it ran (notably the charge rows
	// the eval attributes cost from). Merge the append-only collections the
	// file gained since this ledger loaded, so a save can only add.
	l.mergeFromDisk()
	if len(l.Events) > maxEvents {
		l.Events = l.Events[len(l.Events)-maxEvents:]
	}
	if len(l.Charges) > maxCharges {
		l.Charges = l.Charges[len(l.Charges)-maxCharges:]
	}
	if len(l.Decisions) > maxDecisions {
		l.Decisions = l.Decisions[len(l.Decisions)-maxDecisions:]
	}
	if len(l.Shadows) > maxShadows {
		l.Shadows = l.Shadows[len(l.Shadows)-maxShadows:]
	}
	if len(l.Budgets) > maxBudgets {
		l.Budgets = l.Budgets[len(l.Budgets)-maxBudgets:]
	}
	l.AttemptStates = trimLifecycle(l.AttemptStates, maxAttemptStates, func(a AttemptState) bool { return a.State.IsTerminal() })
	l.TaskStates = trimLifecycle(l.TaskStates, maxTaskStates, func(t TaskState) bool { return t.State.IsTerminal() })
	if len(l.Submissions) > maxTaskStates {
		tasks := make(map[string]bool, len(l.TaskStates))
		for _, task := range l.TaskStates {
			tasks[task.TaskID] = true
		}
		kept := l.Submissions[:0]
		for _, submission := range l.Submissions {
			if tasks[submission.TaskID] {
				kept = append(kept, submission)
			}
		}
		if len(kept) > maxTaskStates {
			kept = kept[len(kept)-maxTaskStates:]
		}
		l.Submissions = kept
	}
	l.Handoffs = trimLifecycle(l.Handoffs, maxHandoffs, func(HandoffBrief) bool { return true })
	l.Outcomes = trimLifecycle(l.Outcomes, maxOutcomes, func(OutcomeEvidence) bool { return true })
	l.capFileLists() // filecap.go
	// The balancer reads the lane log from its tail, so rows merged in from
	// disk (appended after this process's own) go back into time order
	// before the oldest are dropped.
	sort.SliceStable(l.LaneRuns, func(i, j int) bool { return l.LaneRuns[i].At.Before(l.LaneRuns[j].At) })
	if len(l.LaneRuns) > maxLaneRuns {
		l.LaneRuns = l.LaneRuns[len(l.LaneRuns)-maxLaneRuns:]
	}
	return json.MarshalIndent(l, "", "  ")
}

// writeSave puts encoded state on disk. Only saveMu is needed: wroteSize and
// wroteAt are read by mergeFromDisk inside prepareSave, under saveMu too.
func (l *Ledger) writeSave(data []byte) error {
	tmp := l.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, l.path); err != nil {
		return err
	}
	// Remember what we wrote, so the next save's merge can tell "nobody else
	// touched it" from "someone appended rows".
	if st, err := os.Stat(l.path); err == nil {
		l.wroteSize, l.wroteAt = st.Size(), st.ModTime()
	}
	return nil
}

// mergeReads counts the full re-reads mergeFromDisk performed; tests assert
// that a save with no other writer does none.
var mergeReads atomic.Int64

// trimLifecycle keeps every row the caller calls live, plus the newest
// `keep` of the rest, in order. A slice shorter than the cap is untouched.
func trimLifecycle[T any](rows []T, keep int, droppable func(T) bool) []T {
	if len(rows) <= keep {
		return rows
	}
	live := make([]T, 0, len(rows))
	var old []T
	for _, r := range rows {
		if droppable(r) {
			old = append(old, r)
		} else {
			live = append(live, r)
		}
	}
	if len(old) > keep {
		old = old[len(old)-keep:]
	}
	return append(live, old...)
}

// mergeFromDisk unions the file's append-only rows into this ledger, keyed so
// a row already held in memory wins (memory carries this process's updates).
// It is skipped when the file is byte-for-byte the one this process last
// wrote: the merge exists for OTHER writers, and reading and parsing several
// megabytes to find nothing is what makes a save expensive.
func (l *Ledger) mergeFromDisk() {
	if st, err := os.Stat(l.path); err == nil && l.wroteSize == st.Size() && l.wroteAt.Equal(st.ModTime()) {
		return
	}
	mergeReads.Add(1)
	data, err := os.ReadFile(l.path)
	if err != nil {
		return
	}
	var disk Ledger
	if json.Unmarshal(data, &disk) != nil {
		return
	}
	l.Charges = mergeByKey(l.Charges, disk.Charges, func(c Charge) string { return c.ID })
	l.Decisions = mergeByKey(l.Decisions, disk.Decisions, jsonKey)
	l.Shadows = mergeByKey(l.Shadows, disk.Shadows, jsonKey)
	l.Budgets = mergeByKey(l.Budgets, disk.Budgets, func(b Budget) string { return b.TaskID })
	l.TaskStates = mergeNewest(l.TaskStates, disk.TaskStates, func(t TaskState) string { return t.TaskID },
		func(t TaskState) time.Time { return t.UpdatedAt })
	l.AttemptStates = mergeNewest(l.AttemptStates, disk.AttemptStates, func(a AttemptState) string { return a.AttemptID },
		func(a AttemptState) time.Time { return a.UpdatedAt })
	l.Submissions = mergeByKey(l.Submissions, disk.Submissions, func(s TaskSubmission) string { return s.TaskID })
	l.Handoffs = mergeByKey(l.Handoffs, disk.Handoffs, func(h HandoffBrief) string { return h.TaskID })
	l.Outcomes = mergeByKey(l.Outcomes, disk.Outcomes, func(o OutcomeEvidence) string { return o.TaskID })
	l.Snapshots = mergeByKey(l.Snapshots, disk.Snapshots, func(s PolicySnapshot) string { return s.ID })
	l.Canaries = mergeByKey(l.Canaries, disk.Canaries, func(c Canary) string { return c.ID })
	l.Events = mergeByKey(l.Events, disk.Events, jsonKey)
	l.LaneRuns = mergeByKey(l.LaneRuns, disk.LaneRuns, jsonKey)
	for id, rec := range disk.MemoryExposure {
		l.MergeMemoryExposure(id, rec)
	}
}

// mergeByKey appends rows from disk whose identity is not already in memory.
func mergeByKey[T any](mem, disk []T, key func(T) string) []T {
	if len(disk) == 0 {
		return mem
	}
	seen := make(map[string]bool, len(mem))
	for _, v := range mem {
		seen[key(v)] = true
	}
	for _, v := range disk {
		k := key(v)
		if k == "" || seen[k] {
			continue
		}
		mem = append(mem, v)
		seen[k] = true
	}
	return mem
}

// mergeNewest is mergeByKey for lifecycle rows another process may advance:
// the copy updated last wins. A brain that merged a CLI task while it was
// running must not write that stale copy over the CLI's later "succeeded"
// and its export, and a CLI's stale view of a brain task is replaced the
// same way.
func mergeNewest[T any](mem, disk []T, key func(T) string, updated func(T) time.Time) []T {
	if len(disk) == 0 {
		return mem
	}
	at := make(map[string]int, len(mem))
	for i, v := range mem {
		at[key(v)] = i
	}
	for _, v := range disk {
		k := key(v)
		if k == "" {
			continue
		}
		if i, ok := at[k]; ok {
			if updated(v).After(updated(mem[i])) {
				mem[i] = v
			}
			continue
		}
		at[k] = len(mem)
		mem = append(mem, v)
	}
	return mem
}

// jsonKey identifies a record by its full serialized form. Used for rows that
// carry no id field of their own (events, decisions), which are immutable once
// written so byte-identical records are true duplicates.
func jsonKey[T any](v T) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (l *Ledger) Record(e Event) {
	e.At = time.Now()
	stampDomain(&e) // per-domain priors need every event tagged (analysis I5)
	if e.Model == "" && e.Leg != "" {
		e.Model = ModelIDAt(e.Leg, e.Effort) // the version the run is attributed to
	}
	if e.Leg != "" {
		if e.ModelResolved == "" {
			e.ModelResolved = ModelResolution(e.Leg)
		}
		if e.Route == "" {
			e.Route = RouteOf(e.Leg)
		}
		if e.Effort == "" {
			e.Effort = EffortDefault // the transport chose: say so, so the run's tier is never a guess
		}
	}
	l.Events = append(l.Events, e)
	l.journal(RoutingRecord{Kind: RoutingKindEvent, TaskID: e.TaskID, Event: &e})
	if e.ToolSchema != nil {
		LogEfficiency(EfficiencyRecord{Kind: "routing", Leg: e.Leg, OK: e.Outcome == "ok", DurationMS: e.Duration, Tokens: e.Tokens, Usage: e.TokenUsage, TTFTMs: e.TTFTMs, Schema: e.ToolSchema})
	}
	l.benchHostAfter(e)
}

// Cooldown marks a leg rate-limited. Windows differ per provider (Claude 5h,
// Codex 5h+weekly, free models minutes) - v0 uses one conservative default
// and refines from observed reset messages later.
func (l *Ledger) Cooldown(leg Leg, d time.Duration) {
	l.Cooldowns[leg] = time.Now().Add(d)
}

// harnessFault classifies a failure as OURS (auth, keychain, crash residue)
// rather than the provider's. These patterns come from real incidents - keep
// them narrow: an unknown error is the provider's until proven otherwise.
func harnessFault(msg string) bool { return !countsAgainstModel(FailCause(msg)) }

// stampDomain fills Event.Domain from triage when the caller didn't.
func stampDomain(e *Event) {
	if e.Domain == "" && e.Task != "" {
		e.Domain = string(TriageTask(e.Task).Domain)
	}
}

// ModelResolution is how a leg's configured model name is known when the
// transport reported none: "pinned" when captain passes the model explicitly
// to a CLI that cannot substitute it, else "projected".
func ModelResolution(l Leg) string {
	spec, ok := Spec(l)
	if !ok {
		return "projected"
	}
	switch spec.Transport {
	case TransportCodexCLI, TransportCursorCLI, TransportGrokCLI, TransportErgoCLI:
		return "pinned"
	}
	return "projected"
}

// RouteOf is the transport and provider a leg's runs go through.
func RouteOf(l Leg) string {
	spec, ok := Spec(l)
	if !ok {
		return ""
	}
	if spec.Provider == "" {
		return string(spec.Transport)
	}
	return string(spec.Transport) + ":" + spec.Provider
}
