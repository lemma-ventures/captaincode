package captaincode

import "strings"

// LoopStop is why a /repeat loop stops. ok is true when the brief says
// every open item waits for the user, is blocked, or is only proposed.
// The reason is that flag's own sentence. A brief that still names
// buildable work returns ok false. The check reads the flags only.
func (b RoadmapBrief) LoopStop() (reason string, ok bool) {
	for _, f := range b.Flags {
		if f.Code == "waits_for_you" && strings.TrimSpace(f.Text) != "" {
			return strings.TrimSpace(f.Text), true
		}
	}
	return "", false
}
