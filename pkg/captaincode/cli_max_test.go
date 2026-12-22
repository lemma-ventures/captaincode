package captaincode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMaxCLINamedForms(t *testing.T) {
	for word, want := range map[string]Leg{"claude-cli": LegClaude, "codex-cli": LegCodexCLI, "grok-cli": LegGrokCLI, "kiro-cli": LegErgo, "gemini-cli": LegGeminiCLI} {
		for _, raw := range []string{"/max /" + word + " task", "/" + word + " /highest task"} {
			for _, s := range []string{raw, HoistLeading(CanonicalLegWords(raw))} {
				got, task, ok := MaxCLITask(s)
				require.True(t, ok)
				require.Equal(t, want, got)
				require.Equal(t, "task", task)
			}
		}
	}
}

func TestMaxCLIWithOtherModifiers(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		leg  Leg
		task string
	}{
		{"/noslop /max /claude-cli draft", LegClaude, "/noslop draft"},
		{"/grok-cli /quality /max draft", LegGrokCLI, "/quality draft"},
		{"/noslop /max /grok-cli", LegGrokCLI, ""},
	} {
		for _, input := range []string{tc.raw, HoistLeading(CanonicalLegWords(tc.raw))} {
			leg, task, ok := MaxCLITask(input)
			require.True(t, ok, input)
			require.Equal(t, tc.leg, leg)
			require.Equal(t, tc.task, task)
		}
	}
}

func TestHighestCLICatalogs(t *testing.T) {
	t.Run("Claude", func(t *testing.T) {
		fakeBin(t, "claude", `#!/bin/sh
read -r request
case "$request" in *initialize*) ;; *) exit 1;; esac
echo '{"type":"control_response","response":{"request_id":"catalog","subtype":"success","response":{"models":[{"value":"opus","resolvedModel":"claude-opus-5-5","supportedEffortLevels":["max"]},{"value":"claude-fable-5-9","supportedEffortLevels":["max"]},{"value":"claude-fable-5-10[1m]","resolvedModel":"claude-fable-5-10","supportedEffortLevels":["xhigh","low"]}]}}}'
`)
		got, err := HighestCLI(t.Context(), LegClaude, t.TempDir())
		require.NoError(t, err)
		require.Equal(t, ModelTarget{"claude-fable-5-10", "xhigh"}, got)
	})
	t.Run("Grok", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("GROK_HOME", dir)
		fakeBin(t, "grok", "#!/bin/sh\n[ \"$1\" = models ] || exit 1\nprintf '%s\\n' ' * grok-4.9 (default)' ' - grok-4.10' ' - grok-4.11-build-fast'\n")
		require.NoError(t, os.WriteFile(filepath.Join(dir, "models_cache.json"), []byte(`{"models":{"grok-4.10":{"info":{"reasoning_efforts":[{"value":"xhigh"},{"value":"medium"}]}}}}`), 0600))
		got, err := HighestCLI(t.Context(), LegGrokCLI, dir)
		require.NoError(t, err)
		require.Equal(t, ModelTarget{"grok-4.10", "xhigh"}, got)
		t.Setenv("CAPTAIN_GROK_CLI_EFFORT", "low")
		require.Subset(t, grokCLICmdArgs(dir, "task", &got), []string{"-m", got.Model, "--reasoning-effort", got.Effort})
		require.NotContains(t, grokCLICmdArgs(dir, "task", &got), "low")
	})
	t.Run("Gemini", func(t *testing.T) {
		fakeBin(t, "gemini", `#!/bin/sh
[ "$*" = "models list --output-format json" ] || exit 1
echo '[{"modelId":"auto"},{"modelId":"gemini-2.5-pro"},{"modelId":"gemini-3.5-flash"},{"modelId":"gemini-3.6-flash-lite"}]'
`)
		got, err := HighestCLI(t.Context(), LegGeminiCLI, t.TempDir())
		require.NoError(t, err)
		require.Equal(t, ModelTarget{"gemini-4-neon", "XHIGH"}, got, "Neon at XHIGH tops Carbon at HIGH (AA v5.1)")
		require.Contains(t, geminiCLICmdArgs("task", &got), got.Model)
		home := t.TempDir()
		t.Setenv("GEMINI_CLI_HOME", home)
		profile := filepath.Join(home, ".gemini")
		require.NoError(t, os.Mkdir(profile, 0700))
		require.NoError(t, os.Mkdir(filepath.Join(profile, "tmp"), 0700))
		path := filepath.Join(profile, "settings.json")
		require.NoError(t, os.WriteFile(path, []byte(`{"tools":{"sandbox":true},"modelConfigs":{"customOverrides":[{"match":{"model":"another"}}]}}`), 0600))
		overlay, cleanup, err := geminiThinkingHome(got)
		require.NoError(t, err)
		defer cleanup()
		shared, err := os.Readlink(filepath.Join(overlay, ".gemini", "tmp"))
		require.NoError(t, err)
		require.Equal(t, filepath.Join(profile, "tmp"), shared)
		raw, err := os.ReadFile(filepath.Join(overlay, ".gemini", "settings.json"))
		require.NoError(t, err)
		var cfg struct {
			Tools        struct{ Sandbox bool }
			ModelConfigs struct {
				CustomOverrides []struct {
					Match       map[string]string
					ModelConfig struct {
						GenerateContentConfig struct{ ThinkingConfig map[string]any }
					}
				}
			}
		}
		require.NoError(t, json.Unmarshal(raw, &cfg))
		require.True(t, cfg.Tools.Sandbox)
		require.Len(t, cfg.ModelConfigs.CustomOverrides, 2)
		override := cfg.ModelConfigs.CustomOverrides[1]
		require.Equal(t, got.Model, override.Match["model"])
		require.Equal(t, got.Effort, override.ModelConfig.GenerateContentConfig.ThinkingConfig["thinkingLevel"])
	})
	t.Run("Kiro", func(t *testing.T) {
		fakeBin(t, "kiro-cli", `#!/bin/sh
while IFS= read -r request; do
case "$request" in
*'"method":"initialize"'*) echo '{"id":1,"result":{"protocolVersion":1}}';;
*'"method":"session/new"'*) echo '{"id":2,"result":{"sessionId":"s","configOptions":[{"id":"model","currentValue":"auto","options":[{"group":"provider","options":[{"value":"claude-opus-5-5"},{"value":"claude-fable-5-2"}]}]},{"id":"effortLevel","options":[{"value":"low"}]}]}}';;
*'"method":"session/set_config_option"'*'claude-fable-5-2'*) echo '{"id":3,"result":{"configOptions":[{"id":"effortLevel","options":[{"value":"low"},{"value":"xhigh"}]}]}}';;
*) exit 2;;
esac
done
`)
		got, err := HighestCLI(t.Context(), LegErgo, t.TempDir())
		require.NoError(t, err)
		require.Equal(t, ModelTarget{"claude-fable-5-2", "xhigh"}, got)
		require.Subset(t, ergoCLICmdArgs("task", &got), []string{"--model", got.Model, "--effort", got.Effort})
	})
}

func TestMaxCLIClaudeWorkerFlags(t *testing.T) {
	dir := t.TempDir()
	fakeBin(t, "claude", `#!/bin/sh
printf '%s\n' "$@" > "$CAPTAIN_TEST_ARGS"
echo '{"type":"result","is_error":false,"result":"answered"}'
`)
	argsFile := filepath.Join(dir, "args")
	t.Setenv("CAPTAIN_TEST_ARGS", argsFile)
	t.Setenv("CAPTAIN_FRONTIER_EFFORT", "low")
	t.Setenv("CAPTAIN_CLAUDE_MODEL", "ordinary-model")
	target := CLISelection{LegClaude, ModelTarget{"claude-fable-5-1", "max"}}
	ws := Workspace{Dir: dir, MaxTarget: &target}
	res, err := ws.runWorkerStreamHooks(LegClaude, "task", 0, nil, nil)
	require.NoError(t, err)
	require.Equal(t, target.ModelTarget, res.RequestedTarget)
	raw, err := os.ReadFile(argsFile)
	require.NoError(t, err)
	require.Contains(t, string(raw), "--model\nclaude-fable-5-1\n--effort\nmax\n")
}

func TestMaxCLIGeminiStreamsNativeReply(t *testing.T) {
	t.Setenv("GEMINI_CLI_HOME", t.TempDir())
	fakeBin(t, "gemini", `#!/bin/sh
echo '{"type":"init","model":"gemini-4-carbon"}'
echo '{"type":"message","role":"assistant","content":"ready","delta":true}'
echo '{"type":"result","status":"success","stats":{"models":{"gemini-4-carbon":{"total_tokens":6,"input_tokens":4,"output_tokens":2},"unused":{}}}}'
`)
	sel := CLISelection{LegGeminiCLI, ModelTarget{"gemini-4-carbon", "HIGH"}}
	ws := Workspace{Dir: t.TempDir(), MaxTarget: &sel}
	res, err := ws.runWorkerStreamHooks(LegGeminiCLI, "task", 0, nil, nil)
	require.NoError(t, err)
	require.Equal(t, "ready", res.Text)
	require.Equal(t, sel.ModelTarget, res.RequestedTarget)
	require.Equal(t, "gemini-4-carbon", res.Model)
	require.Equal(t, 6, res.Tokens)
}

func TestMaxCLIGeminiReturnsAnErrorForAReportedSubstitution(t *testing.T) {
	t.Setenv("GEMINI_CLI_HOME", t.TempDir())
	fakeBin(t, "gemini", `#!/bin/sh
echo '{"type":"init","model":"gemini-4-carbon"}'
echo '{"type":"message","role":"assistant","content":"ready","delta":true}'
echo '{"type":"result","status":"success","stats":{"models":{"gemini-3.5-flash":{"total_tokens":6}}}}'
`)
	sel := CLISelection{LegGeminiCLI, ModelTarget{"gemini-4-carbon", "HIGH"}}
	ws := Workspace{Dir: t.TempDir(), MaxTarget: &sel}
	res, err := ws.runWorkerStreamHooks(LegGeminiCLI, "task", 0, nil, nil)
	require.ErrorContains(t, err, "reported gemini-3.5-flash")
	require.Equal(t, sel.ModelTarget, res.RequestedTarget)
	require.Equal(t, "gemini-3.5-flash", res.Model)
}

func TestMaxCLIGeminiRejectsMixedModelUsage(t *testing.T) {
	t.Setenv("GEMINI_CLI_HOME", t.TempDir())
	fakeBin(t, "gemini", `#!/bin/sh
echo '{"type":"init","model":"gemini-4-carbon"}'
echo '{"type":"result","stats":{"models":{"gemini-4-carbon":{"tokens":{"candidates":3}},"flash":{"api":{"totalRequests":1}},"unused":{}}}}'
`)
	target := ModelTarget{geminiCarbonModel, "HIGH"}
	res, err := runGeminiCLIStream(t.TempDir(), "task", 0, 0, nil, nil, nil, &target)
	require.ErrorContains(t, err, "reported flash, gemini-4-carbon")
	require.Equal(t, "flash, gemini-4-carbon", res.Model)
}
