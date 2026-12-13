package main

import (
	"sync"
	"time"
)

// A run ID is the minute and two hex digits (newRunID), so two turns recorded
// in one minute drew the same ID about once in 251: `captain show` and every
// lookup by ID then found the newer turn under the older one's ID. CI saw it
// as TestHistoryRoundTrip finding "second answer" for the first run (run
// 49064039834, 13 December 2026). The brain records every turn, so the IDs it
// has handed out this minute, per history folder, are enough to draw past a
// taken one.
var issuedRunIDs struct {
	sync.Mutex
	minute string
	ids    map[string]bool // history folder + "\x00" + ID
}

// freshRunID is newRunID, drawn again while this process already gave the
// ID to a turn recorded this minute in the history folder dir. Past 64
// draws the minute is nearly full and a repeat is kept rather than losing
// the record.
func freshRunID(dir string, at time.Time) string {
	minute := at.Format("0102-1504")
	issuedRunIDs.Lock()
	defer issuedRunIDs.Unlock()
	if issuedRunIDs.minute != minute || issuedRunIDs.ids == nil {
		issuedRunIDs.minute, issuedRunIDs.ids = minute, map[string]bool{}
	}
	id := newRunID(at)
	for try := 0; try < 64 && issuedRunIDs.ids[dir+"\x00"+id]; try++ {
		id = newRunID(at)
	}
	issuedRunIDs.ids[dir+"\x00"+id] = true
	return id
}
