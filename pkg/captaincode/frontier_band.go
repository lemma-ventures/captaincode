package captaincode

// /frontier is a price band, /max is the top of the line (2026-12-21, user
// choice). A /frontier turn runs the best-scoring leg whose cost stays near
// Opus 5.5's or GPT-6.3 Astra's at xhigh; /max (cli_max.go) runs a named
// CLI's strongest model at its highest effort, Fable 5.2 included.
//
// The measure is Artificial Analysis's cost per task of its Intelligence
// Index: list price and the tokens an effort spends, in one number. List
// price alone misleads both ways. Fable 5.2 lists at twice Opus 5.5 yet ran
// cheaper per run at max in our own ledger, and GPT-6.3 Astra lists at Fable's
// price yet spends $3.37 a task at xhigh against Opus 5.5's $7.40 (v5.1,
// 2026-12-21). Before the band, /frontier ran Fable at max on a private repo's
// /repeat loop: $94 in two runs on one morning.

import (
	"os"
	"strconv"
	"strings"
)

// frontierBandRefs are the rows the default cap is read from: the price
// points the band is "about" - Opus 5.5 and GPT-6.3 Astra at xhigh.
var frontierBandRefs = []string{"claude-opus-5-5-xhigh", "gpt-6-3-astra-xhigh"}

// frontierBandSlack lets a leg within 10% of the dearer reference in:
// Gemini 4 Neon at xhigh ($7.52) sits beside Opus 5.5 ($7.40); Carbon at
// high ($8.80) does not.
const frontierBandSlack = 1.10

// FrontierCostCap is the most a /frontier leg may cost per AA index task,
// in USD. CAPTAIN_FRONTIER_COST_CAP sets it ("0" or "off" turns the band
// off); otherwise it is the dearer reference row plus the slack. 0 means no
// cap: the feed lists neither reference.
func FrontierCostCap() float64 {
	if v := strings.TrimSpace(os.Getenv("CAPTAIN_FRONTIER_COST_CAP")); v != "" {
		if strings.EqualFold(v, "off") {
			return 0
		}
		if f, err := strconv.ParseFloat(strings.TrimPrefix(v, "$"), 64); err == nil && f >= 0 {
			return f
		}
	}
	models, _, _ := PerfModels()
	ref := bandRef(models)
	if ref == 0 {
		ref = bandRef(perfSnapshot.rows()) // a feed or cache older than cost per task
	}
	return ref * frontierBandSlack
}

func bandRef(models []AAModel) float64 {
	ref := 0.0
	for _, slug := range frontierBandRefs {
		if c, ok := costOfSlug(models, slug); ok && c > ref {
			ref = c
		}
	}
	return ref
}

// LegFrontierCost is a leg's AA cost per index task at the effort /frontier
// runs it (xhigh): the xhigh row of its model when the feed lists one, else
// the row the leg matches. ok=false when the feed does not price it.
func LegFrontierCost(leg Leg) (float64, bool) {
	m, models, ok := perfMatch(leg)
	if !ok {
		return 0, false
	}
	base := effortSuffix.ReplaceAllString(strings.ToLower(m.Slug), "")
	if c, ok := costOfSlug(models, base+"-xhigh"); ok {
		return c, true
	}
	if m.IndexCostPerTask > 0 {
		return m.IndexCostPerTask, true
	}
	return 0, false
}

// InFrontierBand reports whether a leg may take a /frontier turn on price.
// A leg the feed does not price stays in: the band keeps dear models out, it
// does not empty the lane of the ones AA has not run.
func InFrontierBand(leg Leg) bool {
	limit := FrontierCostCap()
	if limit <= 0 {
		return true
	}
	c, ok := LegFrontierCost(leg)
	return !ok || c <= limit
}

// ModelInFrontierBand is InFrontierBand for a feed row that has no leg yet
// (AutoAddFrontierLegsFromFeed): its xhigh row's cost, else its own.
func ModelInFrontierBand(models []AAModel, m AAModel) bool {
	limit := FrontierCostCap()
	if limit <= 0 {
		return true
	}
	base := effortSuffix.ReplaceAllString(strings.ToLower(m.Slug), "")
	c, ok := costOfSlug(models, base+"-xhigh")
	if !ok {
		c, ok = m.IndexCostPerTask, m.IndexCostPerTask > 0
	}
	return !ok || c <= limit
}

func costOfSlug(models []AAModel, slug string) (float64, bool) {
	for _, m := range models {
		if strings.EqualFold(m.Slug, slug) && m.IndexCostPerTask > 0 {
			return m.IndexCostPerTask, true
		}
	}
	return 0, false
}
