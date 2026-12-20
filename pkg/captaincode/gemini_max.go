package captaincode

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// Gemini CLI accepts thinking controls in user modelConfigs. Give this worker
// its own settings file and share the existing account and session directories.
// System settings and workspace policy continue to be loaded by Gemini itself.
func geminiThinkingHome(target ModelTarget) (string, func(), error) {
	home := os.Getenv("GEMINI_CLI_HOME")
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return "", nil, err
		}
	}
	home, err := filepath.Abs(home)
	if err != nil {
		return "", nil, err
	}
	profile := filepath.Join(home, ".gemini")
	path := filepath.Join(profile, "settings.json")
	defaults := map[string]json.RawMessage{}
	raw, err := os.ReadFile(path)
	if err == nil {
		if err = json.Unmarshal(StripJSONC(raw), &defaults); err != nil || defaults == nil {
			return "", nil, fmt.Errorf("invalid Gemini settings file %s", path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", nil, err
	}
	config := map[string]json.RawMessage{}
	if v := defaults["modelConfigs"]; len(v) > 0 {
		if err = json.Unmarshal(v, &config); err != nil || config == nil {
			return "", nil, errors.New("invalid Gemini modelConfigs settings")
		}
	}
	var overrides []json.RawMessage
	if v := config["customOverrides"]; len(v) > 0 {
		if err = json.Unmarshal(v, &overrides); err != nil {
			return "", nil, err
		}
	}
	thinking := map[string]any{"thinkingLevel": target.Effort}
	if budget, err := strconv.Atoi(target.Effort); err == nil {
		thinking = map[string]any{"thinkingBudget": budget}
	}
	override, err := json.Marshal(map[string]any{"match": map[string]string{"model": target.Model, "overrideScope": "core"}, "modelConfig": map[string]any{"generateContentConfig": map[string]any{"thinkingConfig": thinking}}})
	if err != nil {
		return "", nil, err
	}
	config["customOverrides"], err = json.Marshal(append(overrides, override))
	if err != nil {
		return "", nil, err
	}
	defaults["modelConfigs"], err = json.Marshal(config)
	if err != nil {
		return "", nil, err
	}
	entries, err := os.ReadDir(profile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", nil, err
	}
	raw, err = json.Marshal(defaults)
	if err != nil {
		return "", nil, err
	}
	overlay, err := os.MkdirTemp("", "captain-gemini-profile-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(overlay) }
	userDir := filepath.Join(overlay, ".gemini")
	if err = os.Mkdir(userDir, 0700); err == nil {
		err = os.WriteFile(filepath.Join(userDir, "settings.json"), raw, 0600)
	}
	for _, entry := range entries {
		if err != nil {
			break
		}
		if entry.Name() != "settings.json" {
			err = os.Symlink(filepath.Join(profile, entry.Name()), filepath.Join(userDir, entry.Name()))
		}
	}
	if err != nil {
		cleanup()
		return "", nil, err
	}
	return overlay, cleanup, nil
}
