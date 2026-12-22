package captaincode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// CLISelection is fixed for one worker attempt; other simultaneous turns
// and the adapter's ordinary environment pins keep their own settings.
type CLISelection struct {
	Leg Leg
	ModelTarget
}

func CLIWord(leg Leg) string {
	switch leg {
	case LegClaude:
		return "claude-cli"
	case LegErgo:
		return "kiro-cli"
	}
	return string(leg)
}

// HighestCLI resolves the requested model and effort without sending a user
// turn. Discovery runs in the requesting workspace for CLIs that offer it.
func HighestCLI(ctx context.Context, leg Leg, dir string) (ModelTarget, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var target ModelTarget
	var err error
	switch leg {
	case LegCodexCLI:
		target, err = LatestAstra(ctx)
	case LegClaude:
		target, err = highestClaude(ctx, dir)
	case LegGrokCLI:
		target, err = highestGrok(ctx, dir)
	case LegErgo:
		target, err = highestKiro(ctx, dir)
	case LegGeminiCLI:
		// The Gemini 4 models take an explicit model ID even though the
		// CLI's catalog only lists Flash and older Pro models. Neon at XHIGH
		// is Google's top of the line (AA v5.1: 59, against Carbon's 55 at
		// HIGH, its own ceiling), 2026-12-21.
		if _, err = exec.LookPath("gemini"); err == nil {
			target = ModelTarget{Model: geminiNeonModel, Effort: geminiTopLevel[geminiNeonModel]}
		}
	default:
		return target, fmt.Errorf("/%s does not provide a /max model selector", CLIWord(leg))
	}
	if err != nil {
		return target, fmt.Errorf("%s: %w", CLIWord(leg), err)
	}
	return target, nil
}

func catalogCommand(ctx context.Context, dir, bin string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	return cmd
}

var effortOrder = []string{"minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"}

func topEffort(levels []string) string {
	for i := len(effortOrder) - 1; i >= 0; i-- {
		for _, level := range levels {
			if strings.EqualFold(level, effortOrder[i]) {
				return level
			}
		}
	}
	return ""
}

var modelVersionParts = regexp.MustCompile(`[0-9]+`)

func modelVersion(id string) []int {
	var parts []int
	for _, n := range modelVersionParts.FindAllString(id, -1) {
		v, err := strconv.Atoi(n)
		if err == nil {
			parts = append(parts, v)
		}
	}
	return parts
}

// A provider's picker can list the default or a speed variant first. Choose
// a capability tier first, then compare numeric versions within that tier.
func strongerCLIModel(id, best string, tiers []string) bool {
	rank := func(s string) int {
		for i, tier := range tiers {
			if strings.Contains(s, tier) {
				return len(tiers) - i
			}
		}
		return 0
	}
	r := rank(id)
	if r == 0 {
		return false
	}
	if b := rank(best); r != b {
		return r > b
	}
	if c := slices.Compare(modelVersion(id), modelVersion(best)); c != 0 {
		return c > 0
	}
	if strings.Contains(id, "preview") != strings.Contains(best, "preview") {
		return !strings.Contains(id, "preview")
	}
	return id < best
}

func highestClaude(ctx context.Context, dir string) (ModelTarget, error) {
	cmd := catalogCommand(ctx, dir, "claude", "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--no-session-persistence", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`)
	cmd.Stdin = strings.NewReader("{\"type\":\"control_request\",\"request_id\":\"catalog\",\"request\":{\"subtype\":\"initialize\"}}\n")
	raw, err := cmd.Output()
	if err != nil {
		return ModelTarget{}, fmt.Errorf("cannot initialize the Claude model picker: %w", err)
	}
	var best ModelTarget
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		var msg struct {
			Type     string
			Response struct {
				Subtype   string
				RequestID string `json:"request_id"`
				Response  struct {
					Models []struct {
						Value, ResolvedModel  string
						SupportedEffortLevels []string
					}
				}
			}
		}
		if json.Unmarshal(line, &msg) != nil || msg.Type != "control_response" || msg.Response.RequestID != "catalog" || msg.Response.Subtype != "success" {
			continue
		}
		for _, m := range msg.Response.Response.Models {
			id := m.ResolvedModel
			if id == "" {
				id = strings.TrimSuffix(m.Value, "[1m]")
			}
			if strings.HasPrefix(id, "claude-") && strongerCLIModel(id, best.Model, []string{"fable", "opus", "sonnet", "haiku"}) {
				best = ModelTarget{id, topEffort(m.SupportedEffortLevels)}
			}
		}
	}
	if best.Model == "" || best.Effort == "" {
		return best, errors.New("the Claude picker did not advertise a versioned model with a supported effort")
	}
	return best, nil
}

var grokFullModel = regexp.MustCompile(`^grok-[0-9]+(?:\.[0-9]+)*(?:-heavy)?$`)

func highestGrok(ctx context.Context, dir string) (ModelTarget, error) {
	raw, err := catalogCommand(ctx, dir, grokBin(), "models").Output()
	if err != nil {
		return ModelTarget{}, fmt.Errorf("cannot list models; check grok login: %w", err)
	}
	var best string
	for _, line := range strings.Split(string(raw), "\n") {
		w := strings.Fields(line)
		if len(w) < 2 || (w[0] != "*" && w[0] != "-") || !grokFullModel.MatchString(w[1]) {
			continue
		}
		if strongerCLIModel(w[1], best, []string{"-heavy", "grok-"}) {
			best = w[1]
		}
	}
	if best == "" {
		return ModelTarget{}, errors.New("no full Grok reasoning model in grok models")
	}
	home := os.Getenv("GROK_HOME")
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return ModelTarget{}, err
		}
		home = filepath.Join(h, ".grok")
	}
	raw, err = os.ReadFile(filepath.Join(home, "models_cache.json"))
	if err != nil {
		return ModelTarget{}, fmt.Errorf("cannot read Grok's effort catalog: %w", err)
	}
	var cache struct {
		Models map[string]struct {
			Info struct {
				Supports *bool                    `json:"supports_reasoning_effort"`
				Efforts  []struct{ Value string } `json:"reasoning_efforts"`
			}
		}
	}
	if err = json.Unmarshal(raw, &cache); err != nil {
		return ModelTarget{}, err
	}
	info := cache.Models[best].Info
	var levels []string
	for _, e := range info.Efforts {
		levels = append(levels, e.Value)
	}
	e := topEffort(levels)
	if e == "" || (info.Supports != nil && !*info.Supports) {
		return ModelTarget{}, fmt.Errorf("%s has no advertised reasoning effort", best)
	}
	return ModelTarget{best, e}, nil
}
