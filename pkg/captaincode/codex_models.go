package captaincode

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CodexTarget is the exact model and native reasoning effort for a worker.
type CodexTarget = ModelTarget

type ModelTarget struct {
	Model  string
	Effort string
}

type codexCatalogModel struct {
	Slug       string `json:"slug"`
	Visibility string `json:"visibility"`
	Levels     []struct {
		Effort string `json:"effort"`
	} `json:"supported_reasoning_levels"`
}

type codexCatalog struct {
	Models []codexCatalogModel `json:"models"`
}

var astraSlug = regexp.MustCompile(`^gpt-([0-9]+(?:\.[0-9]+)+)-astra$`)

var codexModels struct {
	sync.Mutex
	path  string
	mod   time.Time
	size  int64
	model string
}

// cachedAstra6Model resolves the ordinary gpt-6-astra default without launching
// a subprocess every time the TUI asks for a label. Explicit pins bypass it.
func cachedAstra6Model() string {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		dir, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		home = filepath.Join(dir, ".codex")
	}
	path := filepath.Join(home, "models_cache.json")
	codexModels.Lock()
	defer codexModels.Unlock()
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if codexModels.path == path && codexModels.size == info.Size() && codexModels.mod.Equal(info.ModTime()) {
		return codexModels.model
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var catalog codexCatalog
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return ""
	}
	target, _ := selectAstra(catalog.Models, "6")
	codexModels.path, codexModels.size, codexModels.mod = path, info.Size(), info.ModTime()
	codexModels.model = target.Model
	return target.Model
}

// LatestAstra asks the Codex executable Captain will actually launch. Another
// installed Codex version can write a different effort list to the shared cache.
func LatestAstra(ctx context.Context) (CodexTarget, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "codex", "debug", "models")
	cmd.WaitDelay = time.Second
	raw, err := cmd.Output()
	if err != nil {
		return CodexTarget{}, fmt.Errorf("cannot query the Codex model catalog: %w", err)
	}
	var catalog codexCatalog
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return CodexTarget{}, fmt.Errorf("invalid Codex model catalog: %w", err)
	}
	return selectAstra(catalog.Models, "")
}

// The Codex picker presents reasoning levels from lowest to highest.
func selectAstra(models []codexCatalogModel, major string) (CodexTarget, error) {
	var best []int
	var target CodexTarget
	for _, m := range models {
		match := astraSlug.FindStringSubmatch(m.Slug)
		if m.Visibility != "list" || match == nil || (major != "" && !strings.HasPrefix(match[1], major+".")) {
			continue
		}
		var version []int
		for _, part := range strings.Split(match[1], ".") {
			n, err := strconv.Atoi(part)
			if err != nil {
				version = nil
				break
			}
			version = append(version, n)
		}
		if slices.Compare(version, best) <= 0 {
			continue
		}
		best = version
		target = CodexTarget{Model: m.Slug}
		if len(m.Levels) > 0 {
			target.Effort = m.Levels[len(m.Levels)-1].Effort
		}
	}
	if target.Model == "" {
		return target, fmt.Errorf("the local Codex catalog lists no versioned Astra model")
	}
	if target.Effort == "" {
		return target, fmt.Errorf("the local Codex catalog lists no reasoning levels for %s", target.Model)
	}
	return target, nil
}

// CodexSettings retains regular tier and environment pins. An explicit /max
// carries its own catalog selection through the request.
func CodexSettings(leg Leg, effort Effort) CodexTarget {
	flag := effort.CodexFlag()
	if leg == LegCodexCLI {
		if pin := strings.TrimSpace(os.Getenv("CAPTAIN_CODEX_CLI_EFFORT")); pin != "" {
			flag = pin
		} else if flag == "" {
			flag = "xhigh"
		}
	}
	return CodexTarget{Model: codexLegModel(leg, effort), Effort: flag}
}

// CodexSettings returns the model and effort for this particular request.
func (ws Workspace) CodexSettings(leg Leg) CodexTarget {
	if ws.MaxTarget != nil && ws.MaxTarget.Leg == leg {
		return ws.MaxTarget.ModelTarget
	}
	return CodexSettings(leg, ws.Effort)
}
