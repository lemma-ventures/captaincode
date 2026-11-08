package main

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/lemma-ventures/captaincode/pkg/captaincode"
)

func linkSummaryForQueueEntry(entry sqEntry) (captaincode.LinkTurnSummary, bool) {
	if entry.PromptID == "" {
		return captaincode.LinkTurnSummary{}, false
	}
	switch entry.Done {
	case "headless":
	case "expired", "dropped", "failed":
		if !strings.HasPrefix(entry.Result, "failed:") {
			entry.Result = "failed: " + entry.Result
		}
	default:
		return captaincode.LinkTurnSummary{}, false
	}
	return captaincode.NewLinkTurnSummary(entry.PromptID, entry.Result, entry.DoneAt), true
}

func (b *brain) linkTurnSummaries() ([]captaincode.LinkTurnSummary, error) {
	linked, err := captaincode.LinkFolders()
	if err != nil {
		return nil, err
	}
	roots := make(map[string]bool, len(linked))
	for _, folder := range linked {
		roots[filepath.Clean(folder.Root)] = true
	}
	entries := append(sqList("done"), sqList("failed")...)
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].DoneAt.Before(entries[j].DoneAt) })
	out := make([]captaincode.LinkTurnSummary, 0, len(entries))
	for i := len(entries) - 1; i >= 0 && len(out) < 64; i-- {
		entry := entries[i]
		if entry.PromptID == "" {
			continue
		}
		summary := entry.Summary
		if summary == nil {
			built, ok := linkSummaryForQueueEntry(entry)
			if ok {
				summary = &built
			}
		}
		if summary == nil {
			continue
		}
		root, err := captaincode.LinkCanonicalRoot(entry.Dir)
		if err != nil || !roots[root] {
			continue
		}
		if captaincode.LinkTurnSummaryValid(*summary) != nil {
			continue
		}
		out = append(out, *summary)
	}
	return out, nil
}
