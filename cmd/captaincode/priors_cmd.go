// `captain priors` - show the active quality priors and where each came from.
// `captain priors sync [--apply]` - fetch the Artificial Analysis coding index
// and propose refreshed priors; --apply writes ~/.captaincode/priors.json
// (human-confirmed: nothing rewrites routing behavior silently).
//
// Key: CAPTAIN_AA_API_KEY (or AA_API_KEY) - free at artificialanalysis.ai
// (Insights account → API key; a free key has 100 requests a day, one fetch
// reads every page of the list - 5 on 2026-12-21).
package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
)

// aaModelsURL is the Artificial Analysis language-models list. The legacy
// /api/v2/data/llms/models answered 410 Gone from 2026-11-04 and the brain
// kept a stale ranking for six weeks without saying more than "HTTP 410"
// (2026-12-21). A free key reads the /free list (headline indices, prices,
// cost to run the index); CAPTAIN_AA_TIER=pro reads the Pro list.
const aaModelsURL = "https://artificialanalysis.ai/api/v2/language/models"

// aaListURL is the list a key of this tier may read.
func aaListURL(base string) string {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("CAPTAIN_AA_TIER")), "pro") {
		return base
	}
	return strings.TrimSuffix(base, "/") + "/free"
}

// aaMaxPages bounds one fetch: the list was 5 pages of 200 on 2026-12-21,
// and a free key has 100 requests a day across every brain that shares it.
const aaMaxPages = 20

// aaResponse mirrors the fields we need from one page of the list.
type aaResponse struct {
	Pagination struct {
		Page       int  `json:"page"`
		TotalPages int  `json:"total_pages"`
		HasMore    bool `json:"has_more"`
	} `json:"pagination"`
	Data []struct {
		Name     string `json:"name"`
		Slug     string `json:"slug"`
		Released string `json:"release_date"`
		Creator  struct {
			Name string `json:"name"`
		} `json:"model_creator"`
		Evaluations struct {
			CodingIndex       float64 `json:"artificial_analysis_coding_index"`
			IntelligenceIndex float64 `json:"artificial_analysis_intelligence_index"`
			MathIndex         float64 `json:"artificial_analysis_math_index"`
		} `json:"evaluations"`
		IndexCost struct {
			PerTask struct {
				Total float64 `json:"total_cost"`
			} `json:"cost_per_task"`
		} `json:"artificial_analysis_intelligence_index_cost"`
		Pricing struct {
			In  float64 `json:"price_1m_input_tokens"`
			Out float64 `json:"price_1m_output_tokens"`
		} `json:"pricing"`
		Perf struct {
			TPS float64 `json:"mean_output_tokens_per_second"`
		} `json:"performance_v3"`
		// The deprecated performance block answers null from 2026-12-10;
		// read only when performance_v3 has no speed.
		LegacyPerf struct {
			TPS float64 `json:"median_output_tokens_per_second"`
		} `json:"performance"`
	} `json:"data"`
}

// fetchAAModels reads every page of the list at base (aaListURL picks the
// tier). A failed page fails the fetch: half a ranking would rank the legs on
// the missing half as unknown.
func fetchAAModels(base, key string) ([]captaincode.AAModel, error) {
	url := aaListURL(base)
	client := &http.Client{Timeout: 30 * time.Second}
	var out []captaincode.AAModel
	for page := 1; page <= aaMaxPages; page++ {
		req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s?page=%d", url, page), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("x-api-key", key)
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		var r aaResponse
		status := resp.StatusCode
		if status == http.StatusOK {
			err = json.NewDecoder(resp.Body).Decode(&r)
		}
		resp.Body.Close()
		switch {
		case status == http.StatusForbidden:
			return nil, fmt.Errorf("artificial analysis API: HTTP 403 on %s (a free key reads the /free list; unset CAPTAIN_AA_TIER)", url)
		case status == http.StatusGone:
			return nil, fmt.Errorf("artificial analysis API: HTTP 410 on %s - the endpoint was retired; see artificialanalysis.ai/data-api", url)
		case status != http.StatusOK:
			return nil, fmt.Errorf("artificial analysis API: HTTP %d on %s (bad/missing key? set CAPTAIN_AA_API_KEY)", status, url)
		case err != nil:
			return nil, fmt.Errorf("decode AA response: %w", err)
		}
		for _, d := range r.Data {
			tps := d.Perf.TPS
			if tps == 0 {
				tps = d.LegacyPerf.TPS
			}
			out = append(out, captaincode.AAModel{Name: d.Name, Slug: d.Slug, CodingIndex: d.Evaluations.CodingIndex,
				IntelligenceIndex: d.Evaluations.IntelligenceIndex, MathIndex: d.Evaluations.MathIndex,
				PriceIn: d.Pricing.In, PriceOut: d.Pricing.Out, TokensPerSecond: tps, Creator: d.Creator.Name, Released: d.Released,
				IndexCostPerTask: d.IndexCost.PerTask.Total})
		}
		if !r.Pagination.HasMore || (r.Pagination.TotalPages > 0 && page >= r.Pagination.TotalPages) {
			return out, nil
		}
	}
	return out, nil
}

func cmdPriors(args []string) {
	if len(args) > 0 && args[0] == "refit" {
		l, err := captaincode.LoadLedger()
		if err != nil {
			fatal(err)
		}
		cmdPriorsRefit(l, len(args) > 1 && args[1] == "--apply")
		return
	}
	if len(args) > 0 && args[0] == "sync" {
		apply := len(args) > 1 && args[1] == "--apply"
		cmdPriorsSync(apply)
		return
	}
	// show active priors
	fmt.Println("active quality priors (compiled defaults + ~/.captaincode/priors.json overrides):")
	legs := append([]captaincode.Leg(nil), captaincode.AllLegs...)
	sort.Slice(legs, func(i, j int) bool { return captaincode.QualityPrior(legs[i]) > captaincode.QualityPrior(legs[j]) })
	for _, l := range legs {
		fmt.Printf("  %-8s %.1f\n", l, captaincode.QualityPrior(l))
	}
	fmt.Println("\nrefresh from the Artificial Analysis coding index: captain priors sync [--apply]")
	fmt.Println("move toward the judges' measure here:            captain priors refit [--apply]")
}

func cmdPriorsSync(apply bool) {
	key := aaKey()
	if key == "" {
		fmt.Println("no API key: set CAPTAIN_AA_API_KEY, or put API_KEY=… in aa.env next to the captain source or in ~/.config/captain/ (free key: artificialanalysis.ai → Insights account → API keys)")
		os.Exit(2)
	}
	models, err := fetchAAModels(aaModelsURL, key)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("fetched %d models from Artificial Analysis\n", len(models))
	proposed, err := captaincode.ProposeDomainPriors(models)
	if err != nil {
		fatal(err)
	}
	fmt.Println("\nleg        current → all / code / prose   (source model: coding idx, intelligence idx, $/M in)")
	for _, l := range captaincode.AllLegs {
		cur := captaincode.QualityPrior(l)
		if dp, ok := proposed[l]; ok {
			m, ok := captaincode.MatchAACoding(models, l)
			if !ok {
				m, _ = captaincode.MatchAA(models, l) // AA no longer publishes the coding index
			}
			marker := ""
			if dp["all"] != cur {
				marker = "  *"
			}
			fmt.Printf("  %-10s %.1f → %.1f / %.1f / %.1f%s   (%s: %.0f, %.0f, $%.2f)\n", l, cur, dp["all"], dp["code"], dp["editorial"], marker, m.Name, m.CodingIndex, m.IntelligenceIndex, m.PriceIn)
		} else {
			fmt.Printf("  %-10s %.1f (no benchmark match - unchanged)\n", l, cur)
		}
	}
	if !apply {
		fmt.Println("\ndry run - re-run with `captain priors sync --apply` to write ~/.captaincode/priors.json")
		return
	}
	if err := captaincode.SaveDomainPriorOverrides(captaincode.PriorOverridesPath(), proposed); err != nil {
		fatal(err)
	}
	fmt.Printf("\napplied → %s (restart `captain brain` to pick it up)\n", captaincode.PriorOverridesPath())
}

// aaKey finds the Artificial Analysis key: env first, then an aa.env file
// (`API_KEY=…` or `CAPTAIN_AA_API_KEY=…`) in ~/.config/captain/, the captain
// source dir (CAPTAIN_SRC, gitignored there) or the current directory. The
// key is never printed.
func aaKey() string {
	for _, v := range []string{"CAPTAIN_AA_API_KEY", "AA_API_KEY"} {
		if k := strings.TrimSpace(os.Getenv(v)); k != "" {
			return k
		}
	}
	var candidates []string
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".config", "captain", "aa.env"))
	}
	if src := os.Getenv("CAPTAIN_SRC"); src != "" {
		candidates = append(candidates, filepath.Join(src, "aa.env"))
	}
	candidates = append(candidates, "aa.env")
	for _, p := range candidates {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			for _, prefix := range []string{"CAPTAIN_AA_API_KEY=", "AA_API_KEY=", "API_KEY="} {
				if strings.HasPrefix(line, prefix) {
					if k := strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, prefix)), "\"'"); k != "" {
						return k
					}
				}
			}
		}
	}
	return ""
}
