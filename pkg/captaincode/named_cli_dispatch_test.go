package captaincode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A named CLI leg runs through its own CLI on every dispatch path. The gemini-cli
// and ergo legs were registered without a case in the dispatcher's transport
// switch, so `/ergo` fell through to modelForEffort and failed with
// `leg "ergo" has no model for effort "low"` before Kiro ran (12 December 2026).
func TestNamedCLILegsReachTheirCLI(t *testing.T) {
	for _, tc := range []struct {
		leg Leg
		bin string
	}{{LegErgo, "kiro-cli"}, {LegGeminiCLI, "gemini"}} {
		t.Run(string(tc.leg), func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "ran")
			fakeBin(t, tc.bin, "#!/bin/sh\necho ran > "+marker+"\nexit 3\n")
			d := &OpencodeDispatcher{Dir: t.TempDir(), Timeout: 20 * time.Second, Effort: EffortLow}
			_, err := d.Run(tc.leg, "write a test")
			if err != nil && strings.Contains(err.Error(), "has no model for effort") {
				t.Fatalf("%s fell through to the opencode model table: %v", tc.leg, err)
			}
			if _, statErr := os.Stat(marker); statErr != nil {
				t.Fatalf("%s did not run %s (err %v)", tc.leg, tc.bin, err)
			}
		})
	}
}
