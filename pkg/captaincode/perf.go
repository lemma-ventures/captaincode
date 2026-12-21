package captaincode

// The performance index: one number per model, from an independent benchmark
// feed, that ranks the roster the same way everywhere - the sidebar's
// Frontier and Models sections, the /frontier failover chain, and the
// "a newer version exists" flags.
//
// Three sources, in order of freshness: the live feed (when an Artificial
// Analysis key is configured; the brain fetches it in the background and
// caches it), the cache from a previous fetch, and the snapshot compiled into
// the binary (perf_default.json). Without a key the operator gets the snapshot
// - a ranking that is never blank, just older. The number shown is "perf";
// how the benchmark composes it is the feed's business, not the sidebar's.

import (
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed perf_default.json
var perfDefaultJSON []byte

type perfFile struct {
	Source       string        `json:"source"`
	SnapshotDate string        `json:"snapshot_date"`
	FetchedAt    string        `json:"fetched_at,omitempty"`
	Models       []perfFileRow `json:"models"`
}

// perfFileRow is one cached or compiled feed row.
type perfFileRow struct {
	Name         string  `json:"name"`
	Slug         string  `json:"slug"`
	Creator      string  `json:"creator"`
	Released     string  `json:"released"`
	Intelligence float64 `json:"intelligence"`
	Coding       float64 `json:"coding"`
	Math         float64 `json:"math"`
	PriceIn      float64 `json:"price_in"`
	PriceOut     float64 `json:"price_out"`
	TPS          float64 `json:"tps"`
	CostPerTask  float64 `json:"cost_per_task,omitempty"` // AA's Intelligence Index cost per task, USD
}

func (f perfFile) rows() []AAModel {
	out := make([]AAModel, 0, len(f.Models))
	for _, m := range f.Models {
		out = append(out, AAModel{Name: m.Name, Slug: m.Slug, Creator: m.Creator, Released: m.Released,
			IntelligenceIndex: m.Intelligence, CodingIndex: m.Coding, MathIndex: m.Math,
			PriceIn: m.PriceIn, PriceOut: m.PriceOut, TokensPerSecond: m.TPS, IndexCostPerTask: m.CostPerTask})
	}
	return out
}

func perfFileOf(models []AAModel, source string, at time.Time) perfFile {
	var f perfFile
	f.Source, f.FetchedAt = source, at.UTC().Format(time.RFC3339)
	for _, m := range models {
		f.Models = append(f.Models, perfFileRow{m.Name, m.Slug, m.Creator, m.Released, m.IntelligenceIndex, m.CodingIndex, m.MathIndex,
			m.PriceIn, m.PriceOut, m.TokensPerSecond, m.IndexCostPerTask})
	}
	return f
}

var perf struct {
	mu     sync.RWMutex
	models []AAModel
	source string // "live", "cache", "snapshot"
	asOf   string // date the ranking reflects
}

var perfSnapshot = func() perfFile {
	var f perfFile
	_ = json.Unmarshal(perfDefaultJSON, &f)
	return f
}()

func init() { PerfResetToSnapshot() }

// PerfResetToSnapshot puts the compiled snapshot back as the active ranking
// (tests that install a fixture feed restore it with this).
func PerfResetToSnapshot() {
	perf.mu.Lock()
	defer perf.mu.Unlock()
	perf.models, perf.source, perf.asOf = perfSnapshot.rows(), "snapshot", perfSnapshot.SnapshotDate
}

// PerfCachePath is where a live fetch is kept between brain starts.
func PerfCachePath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".captaincode", "perf.json")
}

// LoadPerfCache overlays the cached feed from a previous live fetch, if any.
// The cache wins over the compiled snapshot whatever its age: it is at least
// as new as the binary's snapshot in practice, and a stale-but-live ranking
// beats a stale-and-compiled one.
func LoadPerfCache() bool {
	models, asOf, ok := PerfCache()
	if !ok {
		return false
	}
	perf.mu.Lock()
	defer perf.mu.Unlock()
	perf.models, perf.source, perf.asOf = models, "cache", asOf
	return true
}

// PerfCache reads the cached feed without installing it: what the last live
// fetch listed and the day it was fetched. Doctor reports the cache's age
// this way, next to a brain that may hold a newer fetch in memory.
func PerfCache() (models []AAModel, asOf string, ok bool) {
	data, err := os.ReadFile(PerfCachePath())
	if err != nil {
		return nil, "", false
	}
	var f perfFile
	if err := json.Unmarshal(data, &f); err != nil || len(f.Models) == 0 {
		return nil, "", false
	}
	if t, err := time.Parse(time.RFC3339, f.FetchedAt); err == nil {
		asOf = t.Format("2006-01-02")
	}
	return f.rows(), asOf, true
}

// SetPerfModels installs a freshly fetched feed and caches it on disk.
func SetPerfModels(models []AAModel) error {
	if len(models) == 0 {
		return nil
	}
	now := time.Now()
	perf.mu.Lock()
	perf.models, perf.source, perf.asOf = models, "live", now.Format("2006-01-02")
	perf.mu.Unlock()
	data, err := json.Marshal(perfFileOf(models, "live", now))
	if err != nil {
		return err
	}
	p := PerfCachePath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o644)
}

// PerfModels returns the active feed and where it came from.
func PerfModels() (models []AAModel, source, asOf string) {
	perf.mu.RLock()
	defer perf.mu.RUnlock()
	return perf.models, perf.source, perf.asOf
}

// PerfRow is a leg's benchmark row: the model it runs, scored.
type PerfRow struct {
	Slug    string  `json:"slug"`
	Name    string  `json:"name"`
	Perf    float64 `json:"perf"`   // the ranking number (intelligence index)
	Coding  float64 `json:"coding"` // the coding index, when scored
	Created string  `json:"released,omitempty"`
}

func rowOf(m AAModel) PerfRow {
	return PerfRow{Slug: m.Slug, Name: m.Name, Perf: m.IntelligenceIndex, Coding: m.CodingIndex, Created: m.Released}
}

// PerfFor is the benchmark row of the model a leg runs. ok=false when the
// feed does not list it (cursor's Composer, the rotating free model).
func PerfFor(leg Leg) (PerfRow, bool) {
	m, _, ok := perfMatch(leg)
	if !ok {
		return PerfRow{}, false
	}
	return rowOf(m), true
}

func perfMatch(leg Leg) (AAModel, []AAModel, bool) {
	models, _, _ := PerfModels()
	m, ok := MatchAA(models, leg)
	if !ok {
		models = perfSnapshot.rows()
		m, ok = MatchAA(models, leg)
	}
	return m, models, ok
}

// perfOrPrior ranks a leg by its perf index, falling back to its prior on
// the same 0-100 scale when the feed does not list it (prior 8.0 → 80, so an
// unlisted leg lands about where its hand-written estimate says).
func perfOrPrior(leg Leg) float64 {
	if r, ok := PerfFor(leg); ok && r.Perf > 0 {
		return r.Perf
	}
	return QualityPrior(leg) * 10 * 0.55 // priors top out at 9.5 ≈ the index's ~53 ceiling
}

// EffortIndex is the feed's intelligence index for the leg's model AT an
// effort, read off the per-effort rows the feed carries beside the plain
// one (claude-opus-5-5-medium, gpt-5-5-low, ...). The plain row is the
// model at its top setting, so max reads it. ok is false when the feed has
// no row for that effort - the caller falls back to the plain index and
// must not present it as effort-specific.
func EffortIndex(leg Leg, effort Effort) (float64, bool) {
	m, models, ok := perfMatch(leg)
	if !ok {
		return 0, false
	}
	base := strings.ToLower(m.Slug)
	for {
		t := effortSuffix.ReplaceAllString(base, "")
		if t == base {
			break
		}
		base = t
	}
	if effort == "" || effort == EffortMax {
		return m.IntelligenceIndex, m.IntelligenceIndex > 0
	}
	want := base + "-" + string(effort)
	for _, x := range models {
		if strings.ToLower(x.Slug) == want && x.IntelligenceIndex > 0 {
			return x.IntelligenceIndex, true
		}
	}
	return m.IntelligenceIndex, false
}

// RankByPerf orders legs by perf index, highest first; ties keep ladder order.
func RankByPerf(legs []Leg) []Leg {
	out := append([]Leg{}, legs...)
	sort.SliceStable(out, func(i, j int) bool { return perfOrPrior(out[i]) > perfOrPrior(out[j]) })
	return out
}

// FrontierLegs is the roster's frontier section: the frontier-class legs
// (claude included - /frontier IS claude at full effort), ranked by perf.
func FrontierLegs() []Leg {
	var out []Leg
	for _, l := range AllLegs {
		if AutoRoutes(l) && (IsFrontierClass(l) || l == LegClaude) {
			out = append(out, l)
		}
	}
	return RankByPerf(out)
}

// FrontierLegsFor is the frontier section narrowed to the legs that can
// actually serve the task (M2.2). The initial frontier worker is selected
// from eligible candidates rather than from the perf ranking alone: a
// frontier leg that cannot see the screenshot the task is about is the wrong
// first attempt however well it scores. If no frontier leg qualifies, the
// unfiltered section is returned - a capability floor narrows the choice, it
// never leaves /frontier with nothing to run.
func FrontierLegsFor(r Requirements) []Leg {
	all := FrontierLegs()
	if capable := FilterCapable(all, r); len(capable) > 0 {
		return capable
	}
	return all
}

// FrontierChain is the /frontier failover order: claude at standard settings
// when the frontier tier itself closed (see FrontierChainFor), then every
// frontier leg by perf, then every other leg by perf - so when the frontier
// tier is closed the work lands on the next most capable model that is open,
// never on whatever the cheap ladder had at hand. The failed leg is left out.
func FrontierChain(failed Leg) []Leg { return FrontierChainFor(failed, Requirements{}) }

// FrontierChainFor is FrontierChain with a capability floor: legs that can
// serve the task come first (frontier tier, then the rest), and the ones that
// cannot follow rather than being dropped, because a chain that ran out of
// links is worse than a last attempt by a leg that may answer partially.
func FrontierChainFor(failed Leg, r Requirements) []Leg {
	seen := map[Leg]bool{failed: true, LegFrontier: true}
	var out []Leg
	add := func(ls []Leg) {
		for _, l := range ls {
			if !seen[l] && AutoRoutes(l) { // a decision or named-only leg cannot be a last attempt
				seen[l] = true
				out = append(out, l)
			}
		}
	}
	// The frontier tier closing is claude's own tier limit (a pinned fable's
	// window, the extra-usage spend cap), not the CLI's: its other models
	// still answer on the same credential, so claude at standard settings
	// leads whatever the index says. The morning Opus 5.5 shipped
	// (2026-09-22) the index ranked astra-xhigh above the Opus 5 row claude
	// read until the feed listed 5.5, and a fresh row can lag the feed
	// again: that must never send a /frontier turn to another subscription
	// before its own CLI has been retried.
	if failed == LegFrontier {
		add(FilterCapable([]Leg{LegClaude}, r))
	}
	// The price band holds on failover too: among the legs that can serve
	// the task, the ones inside the band go first and a leg above it (an
	// auto-added Fable on OpenRouter) only after every one of them. The
	// capability floor still comes first: a blind leg never precedes a
	// leg that can see the screenshot.
	band := FrontierBandLegs()
	all := RankByPerf(AllLegs)
	add(FilterCapable(band, r))
	add(FilterCapable(withinBand(all), r))
	add(FilterCapable(FrontierLegs(), r))
	add(FilterCapable(all, r))
	add(band)
	add(withinBand(all))
	add(FrontierLegs())
	add(all)
	return out
}

// FrontierBandLegs is FrontierLegs inside the /frontier price band.
func FrontierBandLegs() []Leg { return withinBand(FrontierLegs()) }

func withinBand(legs []Leg) []Leg {
	var out []Leg
	for _, l := range legs {
		if InFrontierBand(l) {
			out = append(out, l)
		}
	}
	return out
}

// ── upgrades ─────────────────────────────────────────────────────────────────

var (
	effortSuffix = regexp.MustCompile(`-(xhigh|high|medium|low|minimal|max|thinking|reasoning|non-reasoning|preview|fallback|contributor|exp)$`)
	versionBits  = regexp.MustCompile(`[0-9]+`)
	dashRuns     = regexp.MustCompile(`-+`)
)

// perfFamily reduces a slug to its family: effort suffixes and version
// numbers stripped, so claude-fable-5-1 and claude-fable-5 are one family,
// glm-5-3-flash and glm-5-3 are two.
func perfFamily(slug string) string {
	s := strings.ToLower(slug)
	for {
		t := effortSuffix.ReplaceAllString(s, "")
		if t == s {
			break
		}
		s = t
	}
	s = versionBits.ReplaceAllString(s, "")
	s = dashRuns.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

func isEffortVariant(slug string) bool { return effortSuffix.MatchString(strings.ToLower(slug)) }

// UpgradeFor reports a newer model in the same family that outscores the one
// a leg runs: released later (when both dates are known), a base variant, at
// least a point better. ok=false when the leg is current or unlisted.
func UpgradeFor(leg Leg) (PerfRow, bool) {
	models, _, _ := PerfModels()
	return UpgradeIn(models, leg)
}

// UpgradeIn is UpgradeFor against a given feed (a fetch not yet installed,
// the cache doctor reads without touching the active ranking).
func UpgradeIn(models []AAModel, leg Leg) (PerfRow, bool) {
	cur, ok := MatchAA(models, leg)
	if !ok {
		return PerfRow{}, false
	}
	fam := perfFamily(cur.Slug)
	var best AAModel
	for _, m := range models {
		if m.Slug == cur.Slug || isEffortVariant(m.Slug) || perfFamily(m.Slug) != fam {
			continue
		}
		if cur.Creator != "" && m.Creator != "" && !strings.EqualFold(cur.Creator, m.Creator) {
			continue
		}
		if m.IntelligenceIndex < cur.IntelligenceIndex+1 {
			continue
		}
		if cur.Released != "" && m.Released != "" && m.Released <= cur.Released {
			continue
		}
		if m.IntelligenceIndex > best.IntelligenceIndex {
			best = m
		}
	}
	if best.Slug == "" {
		return PerfRow{}, false
	}
	return rowOf(best), true
}

// AutoAddFrontierLegsFromFeed adds overlay entries for high-ranking models in
// the feed that have no leg yet. It uses openrouter transport and marks them
// Frontier so /frontier and named /<short> can use them. Returns the IDs added.
func AutoAddFrontierLegsFromFeed() []Leg {
	models, _, _ := PerfModels()
	if len(models) == 0 {
		return nil
	}
	var added []Leg
	seen := map[string]bool{}
	for _, l := range AllLegs {
		if s, ok := specs[l]; ok && s.AA != "" {
			seen[strings.ToLower(s.AA)] = true
		}
		for _, p := range aaPatterns(l) {
			seen[p] = true
		}
	}
	for _, m := range models {
		if m.IntelligenceIndex < 58 && m.CodingIndex < 58 {
			continue
		}
		sl := strings.ToLower(m.Slug)
		if seen[sl] {
			continue
		}
		if isEffortVariant(sl) {
			continue
		}
		// An auto-added leg joins /frontier, so it must sit in the price
		// band: claude-fable-5-2 would come back as a "fable" leg on
		// OpenRouter at $18 a task (frontier_band.go).
		if !ModelInFrontierBand(models, m) {
			continue
		}
		id := shortLegID(sl, m.Creator)
		if id == "" || reservedLegName(id) {
			continue
		}
		if _, exists := specs[Leg(id)]; exists {
			continue
		}
		spec := LegSpec{
			ID:        Leg(id),
			Transport: TransportOpencode,
			Provider:  "openrouter",
			Model:     m.Slug,
			AA:        m.Slug,
			Frontier:  true,
			Vision:    true,
			Ctx:       1 << 20,
			PriceIn:   m.PriceIn,
			PriceOut:  m.PriceOut,
			Prior:     9.0,
			Display:   m.Name + " (auto via OpenRouter)",
			Note:      "Auto-discovered frontier model from perf feed. Highest performance for complex tasks.",
		}
		if err := AddLeg("", spec); err != nil {
			continue
		}
		added = append(added, Leg(id))
		seen[sl] = true
	}
	return added
}

func shortLegID(slug, creator string) string {
	s := strings.ToLower(slug)
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	s = effortSuffix.ReplaceAllString(s, "")
	s = versionBits.ReplaceAllString(s, "")
	s = dashRuns.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	switch {
	case strings.Contains(s, "fable"):
		return "fable"
	case strings.Contains(s, "carbon"):
		return "carbon"
	case strings.Contains(s, "neon"):
		return "neon"
	case strings.Contains(s, "opus"):
		return "opus"
	}
	if len(s) > 0 && len(s) <= 16 && !strings.Contains(s, "-") {
		return s
	}
	return ""
}

// ── what a refresh changed ───────────────────────────────────────────────────
//
// A refresh is only useful if someone hears what moved. Three things can: a
// model the feed did not list before (Grok 4.7 the day after its release), a
// leg whose row moved (grok-max read grok-4-6 until grok-4-7 was listed under
// its own slug), and a leg the feed now flags ⇡. The brain logs each and
// posts it to the sidebar's activity feed. A pin changes only on a click,
// `captain upgrade --models --apply`, or CAPTAIN_AUTO_UPGRADE while idle.

// PerfMove is a leg now reading a different row than before.
type PerfMove struct {
	Leg      Leg
	From, To PerfRow // From is empty when the leg was unlisted before
}

// PerfFlag is a leg the feed flags ⇡: a newer family member outscores its row.
type PerfFlag struct {
	Leg              Leg
	Current, Upgrade PerfRow
}

// PerfNews is what one feed lists that the previous one did not.
type PerfNews struct {
	Arrivals []PerfRow  // base variants new to the feed, best first
	Moved    []PerfMove // legs now reading a different row
	Flagged  []PerfFlag // legs flagged ⇡ now that were not, or toward a different model
}

// Empty is true when the refresh changed nothing worth saying.
func (n PerfNews) Empty() bool {
	return len(n.Arrivals) == 0 && len(n.Moved) == 0 && len(n.Flagged) == 0
}

// PerfFlags lists every leg a feed flags ⇡, in roster order.
func PerfFlags(models []AAModel) []PerfFlag {
	var out []PerfFlag
	for _, leg := range AllLegs {
		up, ok := UpgradeIn(models, leg)
		if !ok {
			continue
		}
		cur, _ := MatchAA(models, leg)
		out = append(out, PerfFlag{Leg: leg, Current: rowOf(cur), Upgrade: up})
	}
	return out
}

// PerfDiff is the news in next that prev did not carry. Effort variants and
// unscored rows are not arrivals: the base row is the model, and a row with
// no index yet ranks nothing.
func PerfDiff(prev, next []AAModel) PerfNews {
	seen := map[string]bool{}
	for _, m := range prev {
		seen[strings.ToLower(m.Slug)] = true
	}
	var news PerfNews
	for _, m := range next {
		if seen[strings.ToLower(m.Slug)] || isEffortVariant(m.Slug) || (m.IntelligenceIndex <= 0 && m.CodingIndex <= 0) {
			continue
		}
		news.Arrivals = append(news.Arrivals, rowOf(m))
	}
	sort.SliceStable(news.Arrivals, func(i, j int) bool { return news.Arrivals[i].Perf > news.Arrivals[j].Perf })
	for _, leg := range AllLegs {
		before, had := MatchAA(prev, leg)
		after, has := MatchAA(next, leg)
		if has && (!had || before.Slug != after.Slug) {
			mv := PerfMove{Leg: leg, To: rowOf(after)}
			if had {
				mv.From = rowOf(before)
			}
			news.Moved = append(news.Moved, mv)
		}
	}
	was := map[Leg]string{}
	for _, f := range PerfFlags(prev) {
		was[f.Leg] = f.Upgrade.Slug
	}
	for _, f := range PerfFlags(next) {
		if was[f.Leg] != f.Upgrade.Slug {
			news.Flagged = append(news.Flagged, f)
		}
	}
	return news
}
