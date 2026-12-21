package captaincode

// The leg registry (MM37, 2026-09-10): every leg is DATA - compiled defaults
// below plus an operator overlay at ~/.captaincode/legs.json - and everything
// that used to be a hand-maintained list derives from it: the ladder order
// (AllLegs, by prior), opencode provider/model pins, env overrides, display
// names, the vision set, the director's briefing, /init's config entries,
// the wrapper's model list and directive regex, the fork's prefix pattern.
// Adding a model is `captain legs add <id> <provider/model>`; no rebuild.
//
// Leg constants (LegClaude, LegGrok, …) remain as identifiers for code that
// special-cases a leg; the registry is the source of truth for its facts.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Transport is how a leg is driven.
type Transport string

const (
	TransportOpencode  Transport = "opencode"   // opencode serve session (provider/model pin)
	TransportClaudeCLI Transport = "claude-cli" // claude -p
	TransportCursorCLI Transport = "cursor-cli" // cursor-agent -p
	TransportCodexCLI  Transport = "codex-cli"  // codex exec
	TransportGrokCLI   Transport = "grok-cli"   // grok -p (Grok Build)
	// Gemini CLI and Kiro are named-only legs that run on this host with their
	// own credential stores. They never appear on automatic routing or in /oss.
	TransportGeminiCLI Transport = "gemini-cli" // gemini -p (Gemini CLI)
	TransportErgoCLI   Transport = "ergo-cli"   // kiro-cli chat (Amazon Ergo)
	// TransportSystemOne is TypeSafe's System One API (systemone.go): typed
	// questions in, calibrated answers out. A leg on it is a DECISION leg -
	// it can never take a task (ServesTasks), so it is no worker rung, no
	// model in the TUI's picker and no stage in a workflow.
	TransportLocal     Transport = "local"      // tool-free small calls only
	TransportSystemOne Transport = "system-one" // POST /v1/systemone
	// TransportOpencodeShell is NVIDIA OpenShell: a sandboxed edit–test–export
	// cycle executed inside MicroVMs, with Shield masking, Landlock and network
	// isolation, restart recovery, and a director tie-break on overlapping
	// changes. Requires CAPTAIN_OPENSHELL_PREPARED, CAPTAIN_OPENSHELL_PILOT,
	// CAPTAIN_OPENSHELL_ALLOWED and CAPTAIN_OPENSHELL_VERIFY.
	TransportOpencodeShell Transport = "opencode-shell"
)

// LegSpec is one registry entry.
type LegSpec struct {
	ID           Leg                `json:"id"`
	Transport    Transport          `json:"transport"`
	Provider     string             `json:"provider,omitempty"` // opencode provider id
	Model        string             `json:"model,omitempty"`    // opencode model id (or the CLI's model name, informational)
	AA           string             `json:"aa,omitempty"`       // Artificial Analysis slug for priors sync: exact slug wins, else substring (shortest slug = base variant)
	PriceIn      float64            `json:"price_in,omitempty"` // USD per 1M input tokens (0 for subscription legs)
	PriceOut     float64            `json:"price_out,omitempty"`
	Ctx          int                `json:"ctx,omitempty"` // context window, tokens
	Vision       bool               `json:"vision,omitempty"`
	Frontier     bool               `json:"frontier,omitempty"`     // frontier-class semantics (2× budget, never auto-assigned cheaply)
	Subscription bool               `json:"subscription,omitempty"` // billed by a quota window, not per token
	Prior        float64            `json:"prior"`                  // cold-start quality 0-10 (overall)
	DomainPrior  map[Domain]float64 `json:"domain_prior,omitempty"`
	Display      string             `json:"display,omitempty"`
	Note         string             `json:"note,omitempty"` // the director's briefing line
	Env          string             `json:"env,omitempty"`  // env prefix for <ENV>_PROVIDER/_MODEL overrides (default CAPTAIN_<ID>)
	// Caps overrides the transport's declared capability contract for this leg
	// (M2.2): an operator driving a patched CLI knows something this build does
	// not. Keys are Capability values, values yes/no/unknown.
	Caps     map[Capability]Support `json:"caps,omitempty"`
	Disabled bool                   `json:"disabled,omitempty"`
	// Open says whether the model's weights are open (the /oss pool, pool.go);
	// unset → guessed from the model family.
	Open *bool `json:"open,omitempty"`
	// Tiers names the sibling model this leg runs for the cheap and frontier
	// bands (tiers.go); quality is Model. A band left out runs Model at that
	// band's effort.
	Tiers map[Tier]string `json:"tiers,omitempty"`
	// Hosts is the OpenRouter `provider` routing block sent with each band's
	// model (openrouter_hosts.go): which hosts may serve it and at what
	// quantization. A band left out uses quality's; no entry leaves
	// OpenRouter's default, price-weighted across every host, 4-bit included.
	Hosts map[Tier]map[string]any `json:"hosts,omitempty"`
	// MaxClass caps the work routing gives this leg ("trivial" or "medium"):
	// a task classed above it never reaches the leg unless the user forces
	// it by name (ClassCap).
	MaxClass Class `json:"max_class,omitempty"`
	// NamedOnly keeps a leg off the router: it runs when a turn names it
	// (/grok-cli, `captain with grok-cli`, a workflow stage), never as a
	// rung, a failover or a lane member (AutoRoutes).
	NamedOnly bool `json:"named_only,omitempty"`
}

// EnvPrefix returns the env prefix for this leg's provider/model overrides.
func (s LegSpec) EnvPrefix() string {
	if s.Env != "" {
		return s.Env
	}
	return "CAPTAIN_" + strings.ToUpper(strings.ReplaceAll(string(s.ID), "-", "_"))
}

// defaultLegSpecs are the compiled legs, in cold-start prior order (ties keep
// this order: grok before codex splits on cost, not quality).
var defaultLegSpecs = []LegSpec{
	{ID: LegLocal, Transport: TransportLocal, Provider: "loopback", Model: "operator-selected", Prior: 0, Display: "Local helper", Note: "Qualified tool-free small calls only; never a coding worker"},
	// jev carries no worker prior (0): it is not a worker. Priced per input
	// token only - output is free - so the registry estimate runs a little
	// under the bill (EstimateCost assumes a 3:1 split); cents per thousand
	// classifications.
	{ID: LegJev, Transport: TransportSystemOne, Provider: "typesafe", Model: "jev-latest",
		PriceIn: 0.042, Open: boolp(false), Display: "Jev (captain · TypeSafe System One)",
		Note: "TypeSafe Jev 1.13, a System One model: typed decisions (choice/score/noul) with calibrated probabilities in ~100-500ms, $0.042/M input, output free (2026-09-17). NOT a worker - it generates no text and runs no tools; captain asks it the triage questions (class, domain) when TYPESAFE_API_KEY is set, and `captain jev` asks it anything"},
	{ID: LegFree, Transport: TransportOpencode, Provider: "opencode", Model: "nemotron-3.5-lightning-free", AA: "nemotron-3-5-lightning",
		Ctx: 131072, Subscription: true, Prior: 6.0, Display: "Free (captain · opencode)",
		Note: "zero cost (opencode zen free roster, rotates); fine for simple/boilerplate work; benchmark claims unverified - don't trust with architecture"},
	{ID: LegQwen, Transport: TransportOpencode, Provider: "openrouter", Model: "qwen/qwen3.5-397b-a17b", AA: "qwen3-5-397b-a17b",
		PriceIn: 0.26, PriceOut: 1.0, Ctx: 262144, Prior: 6.8, Display: "Qwen (captain · opencode)",
		// Cheap only: qwen3.6-flash and -max-preview are served solely by
		// endpoints without zero data retention, which OpenRouter refuses
		// under a ZDR account setting (probed 2026-09-22).
		Tiers: map[Tier]string{TierCheap: "qwen/qwen3.6-35b-a3b"},
		Note:  "Qwen 3.5 (OpenRouter, paid per token); cheap durable capacity for routine code edits and refactors; not the architecture apex"},
	{ID: LegStep, Transport: TransportOpencode, Provider: "huggingface", Model: "stepfun-ai/Step-3.5-Flash",
		PriceIn: 0.1, PriceOut: 0.3, Ctx: 262144, Prior: 6.8, Open: boolp(true), Display: "Step 3.5 Flash (captain · Hugging Face)",
		Note: "Step 3.5 Flash via Hugging Face router (~$0.10/M in, 256k ctx); cheap open-weight reasoning worker, tool-calling, no vision"},
	{ID: LegGPTOSS, Transport: TransportOpencode, Provider: "openrouter", Model: "openai/gpt-oss-120b", AA: "gpt-oss-120b",
		PriceIn: 0.15, PriceOut: 0.6, Ctx: 131072, Prior: 6.9, Display: "gpt-oss 120B (captain · OpenRouter, Cerebras)",
		Note: "gpt-oss-120b (OpenAI open weights) via OpenRouter, pinned to Cerebras when that tuple is green; ADI scored it byte-exact on 19 reference runs from 2026-09-07 through 2026-09-26, then not green on 2026-09-27, so /deterministic does not pick it until the feed is green again; a capable mid-tier coder, not a frontier reasoner"},
	{ID: LegGrok, Transport: TransportOpencode, Provider: "xai", Model: "grok-build-0.1", AA: "grok-build-0-1-06-16",
		Ctx: 262144, Vision: true, Subscription: true, Prior: 7.0, Display: "Grok (captain · opencode)",
		Tiers: map[Tier]string{TierFrontier: "grok-4.7"},
		Note:  "grok-build-0.1, SuperGrok sub, resets daily (cheapest marginal - burn first); fast agentic coding, ~71% SWE-bench Verified"},
	{ID: LegLuna, Transport: TransportCodexCLI, Model: "gpt-6-luna", AA: "gpt-6-luna",
		Ctx: 1050000, Vision: true, Subscription: true, Prior: 7.0, Display: "Luna (captain · codex exec, gpt-6-luna)",
		Note: "GPT-6 Luna through the Codex CLI on the ChatGPT sub (the login and quota codex and codex-cli share): OpenAI's cheap fast tier (reads the GPT-5.6 Luna AA row, index 37 / coding 71 at ~150 tok/s, until AA scores 6 Luna) - routine edits, boilerplate, summaries and extraction at volume; not for architecture or hard bugs (that is codex, then codex-cli)"},
	{ID: LegDS4Flash, Transport: TransportOpencode, Provider: "huggingface", Model: "deepseek-ai/DeepSeek-V4-Flash",
		PriceIn: 0.14, PriceOut: 0.28, Ctx: 1048576, Prior: 7.2, Open: boolp(true), Display: "DeepSeek V4 Flash (captain · Hugging Face)",
		Note: "DeepSeek V4 Flash via Hugging Face router (~$0.14/M in, 1M ctx); the cheap V4 lane under the OpenRouter V4 Pro leg; tool-calling, no vision"},
	{ID: LegDSFlash, Transport: TransportOpencode, Provider: "nim", Model: "deepseek-ai/deepseek-v4.1-flash", AA: "deepseek-v4-1-flash",
		Ctx: 1048576, Prior: 7.4, Open: boolp(true), Display: "DeepSeek V4.1 Flash (captain · NIM)",
		Note: "DeepSeek V4.1 Flash via NVIDIA NIM (free with the NVIDIA key, deepseek-ai/deepseek-v4.1-flash); cheap open-weight generalist, no vision; single-host, watch for NIM stalls"},
	{ID: LegMiniMax, Transport: TransportOpencode, Provider: "openrouter", Model: "minimax/minimax-m3", AA: "minimax-m3",
		PriceIn: 0.3, PriceOut: 1.2, Ctx: 131072, Prior: 7.5, Display: "MiniMax M3 (captain · opencode)",
		Note: "MiniMax M3 via OpenRouter (~$0.30/M in); strong OSS agentic worker a notch below GLM-5.3; overflow lane when subscription legs are cooling. NIM retired every MiniMax model on 2026-09-09 (410 Gone), so the free lane is gone"},
	{ID: LegDeepSeek, Transport: TransportOpencode, Provider: "openrouter", Model: "deepseek/deepseek-v4-pro", AA: "deepseek-v4-pro",
		PriceIn: 0.52, PriceOut: 1.6, Ctx: 1048576, Prior: 7.6, Display: "DeepSeek V4 Pro (captain · opencode)",
		Tiers: map[Tier]string{TierCheap: "deepseek/deepseek-v4-flash"},
		Note:  "DeepSeek V4 Pro (OpenRouter, ~$0.52/M in); strong cheap coder/reasoner with 1M context; good grok alternative when xAI wobbles"},
	// No Artificial Analysis row yet, so no AA slug and a conservative prior:
	// 7.7 sits below Gemini and above DeepSeek until the leg has a scorecard.
	// The price below is the two-week 50% launch discount; list is $1.36 in /
	// $4.18 out (cached $0.14/M). OpenRouter lists 512k context here, not the
	// post's 1M. Recheck the price when the discount ends (2026-10-20).
	{ID: LegMistral, Transport: TransportOpencode, Provider: "openrouter", Model: "mistralai/mistral-large-4-0",
		PriceIn: 0.68, PriceOut: 2.09, Ctx: 524288, Vision: true, Open: boolp(true), Prior: 7.7, Display: "Mistral Large 4 (captain · opencode)",
		Note: "Mistral Large 4 (Le Chonk), 1T params / 49B active, open weights, natively multimodal via OpenRouter; 512k context here and 256k max output (the launch post claims 1M); $0.68/M in, $2.09/M out during the two-week 50% launch discount, list $1.36/$4.18, cached $0.07/M; public preview, no scorecard or Artificial Analysis row yet - benchmark claims unverified"},
	// MiMo V2.6 Pro (2026-10-07): Xiaomi's open-weight 1M-context model.
	// OpenRouter catalogues: context 1,050,000 (not 1M). BenchLM coding #12
	// (63.9) on 6 Oct with 4 published category rows. Artificial Analysis
	// coding index is absent on the 22 Sep snapshot, so no AA slug.
	{ID: LegMimo, Transport: TransportOpencode, Provider: "openrouter", Model: "xiaomi/mimo-v2.6-pro",
		PriceIn: 0.435, PriceOut: 0.87, Ctx: 1050000, Open: boolp(true), Prior: 7.0,
		Display: "MiMo V2.6 Pro (captain · opencode)",
		Note:    "Xiaomi MiMo V2.6 Pro, open weights, 1M context via OpenRouter ($0.435/M in); BenchLM coding #12 (63.9, 6 Oct, partial coverage 4/613 categories); Artificial Analysis coding index absent - cold prior 7.0 until a scorecard lands or 3 local passes clear"},
	// Kolibri-1 (2026-10-07): Aleph Alpha Kolibri-1, Apache 2.0 license, ~78B
	// total / 3B active per token, 128K context. Local-only: no hosted API
	// exists on OpenRouter. Marked as OpenRouter transport with a local note;
	// the opencode provider must point at ollama/llama.cpp on 127.0.0.1.
	{ID: LegKolibri, Transport: TransportOpencode, Provider: "openrouter", Model: "aleph-alpha/kolibri-1",
		Ctx: 131072, Open: boolp(true), Prior: 7.0, Vision: true,
		Display: "Kolibri-1 (captain · opencode)",
		Note:    "Aleph Alpha Kolibri-1, Apache 2.0, ~78B/3B active, 128K context, local-only via ollama/llama.cpp (no hosted endpoint on OpenRouter); vision-capable; cold prior 7.0 until a scorecard lands or 3 local passes clear"},
	{ID: LegGLM, Transport: TransportOpencode, Provider: "nim", Model: "z-ai/glm-5.3", AA: "glm-5-3",
		Ctx: 1310720, Prior: 8.2, Open: boolp(true), Display: "GLM-5.3 (captain · NIM)",
		Tiers: map[Tier]string{TierCheap: "z-ai/glm-5.3-flash"},
		Note:  "GLM-5.3 via NVIDIA NIM (free with the NVIDIA key; cheap tier z-ai/glm-5.3-flash on the same key); near-frontier open-weights coder; single-host, watch for NIM stalls. NIM listed both models again on 2026-09-26 (the 2026-08-24 410 was the 5.2 line)"},
	{ID: LegGemini, Transport: TransportOpencode, Provider: "openrouter", Model: "google/gemini-3.7-flash", AA: "gemini-3-7-flash",
		PriceIn: 0.38, PriceOut: 2.0, Ctx: 1048576, Vision: true, Prior: 7.8, Display: "Gemini 3.7 Flash (captain · opencode)",
		Tiers: map[Tier]string{TierCheap: "google/gemini-3.5-flash-lite", TierFrontier: "google/gemini-3.8-flash"},
		Note:  "Gemini 3.7 Flash (OpenRouter, ~$0.38/M in); vision-capable, 1M context, fast; the compaction leg; good for multimodal or long-context tasks"},
	// Kimi K3.1 Pro (2026-10-23). OpenRouter serves one standard endpoint
	// (Moonshot AI, mxfp4, $2/M in, $10/M out, 1,048,576 tokens, text plus
	// image and video) and a Highspeed tier at $4/$20 that standard routing
	// does not use. Weights are not public until 2026-11-04, so /oss skips
	// this leg. The prior stays 8.0 and reads the K3 scorecard until
	// Artificial Analysis scores K3.1.
	{ID: LegKimi, Transport: TransportOpencode, Provider: "openrouter", Model: "moonshotai/kimi-k3.1-pro", AA: "kimi-k3-1-pro",
		PriceIn: 2, PriceOut: 10, Ctx: 1048576, Vision: true, Open: boolp(false), Prior: 8.0,
		Display: "Kimi K3.1 Pro (captain · OpenRouter)",
		Hosts: map[Tier]map[string]any{TierQuality: {
			"order": []any{"moonshotai"}, "quantizations": []any{"mxfp4"}, "require_parameters": true,
		}},
		Note: "Kimi K3.1 Pro via OpenRouter ($2/M in, $10/M out, cache read $0.20/M), pinned to Moonshot's mxfp4 endpoint; 1,048,576 context, image and video in; Highspeed is $4/$20 and is not this pin; weights ship by 2026-11-04 so this leg is not open; reads the Kimi K3 scorecard until K3.1 is scored"},
	{ID: LegCursor, Transport: TransportCursorCLI, Model: "grok-4.7", AA: "cursor-composer",
		Ctx: 262144, Vision: true, Subscription: true, Prior: 8.0, Display: "Cursor (captain · cursor-agent)",
		Tiers: map[Tier]string{TierCheap: "composer-2.5", TierFrontier: "grok-4.7-xhigh"},
		Note:  "cursor-agent on the Cursor plan: Grok 4.7 at the request's effort rung (grok-4.7-low to -high, -xhigh under /frontier), Cursor Composer 2.5 for cheap work; near-frontier agentic coding at a fraction of frontier cost; strong default for repo-touching work"},
	{ID: LegCodex, Transport: TransportCodexCLI, Model: "gpt-6.1-sol", AA: "gpt-6-1-sol",
		Ctx: 1050000, Vision: true, Subscription: true, Prior: 8.4, Display: "Codex (captain · codex exec, gpt-6.1-sol)",
		Tiers: map[Tier]string{TierCheap: "gpt-6-luna", TierFrontier: "gpt-6-astra"},
		Note:  "GPT-6.1 Sol through the Codex CLI on the ChatGPT sub (5h+weekly windows, the codex login codex-cli and luna share): OpenAI's quality tier, close to GPT-6 Astra on agentic coding at a fifth of its price (OpenAI, 2026-09-29; reads the GPT-6 Sol AA row until AA scores 6.1 Sol) - real features, refactors and debugging. The CLI refuses the -fast variant on a ChatGPT login, so Sol runs at standard speed (2026-11-10). The cheap OpenAI lane is luna, the frontier one codex-cli"},
	{ID: LegGrokMax, Transport: TransportOpencode, Provider: "xai", Model: "grok-4.7", AA: "grok-4-7",
		PriceIn: 2, PriceOut: 6, Ctx: 500000, Vision: true, Frontier: true, Subscription: true, Prior: 8.7, Display: "Grok Max (captain · opencode, grok-4.7)",
		Note: "grok-4.7 on the SuperGrok credential; frontier-class with 2× time budget. The performance index sets its /frontier order. The grok leg handles routine edits"},
	{ID: LegCodexCLI, Transport: TransportCodexCLI, Model: "gpt-6-astra", AA: "gpt-6-3-astra-xhigh",
		Ctx: 1050000, Vision: true, Frontier: true, Subscription: true, Prior: 9.3, Display: "Codex CLI (captain · codex exec, gpt-6-astra)",
		Tiers: map[Tier]string{TierCheap: "gpt-6-sol"},
		Note:  "gpt-6-astra via the Codex CLI (reasoning effort follows the request: /frontier xhigh, /quality high, else the difficulty rating), ChatGPT sub quota (5h+weekly windows); frontier-class like claude and SLOW (minutes per turn, double time budget) - reserve for the hardest architecture/debugging/reasoning, never routine edits; a second frontier opinion with a different refusal profile than claude. Stays on astra: codex exec refused gpt-6.1-sol for ChatGPT accounts on 2026-09-30, while opencode (the codex leg) serves it"},
	{ID: LegClaude, Transport: TransportClaudeCLI, Model: "claude-opus", AA: "claude-opus-5-5",
		Ctx: 1000000, Vision: true, Subscription: true, Prior: 9.5, Display: "Claude (captain · claude -p)",
		Tiers: map[Tier]string{TierCheap: "sonnet", TierFrontier: "opus"},
		Note:  "Claude Opus 5.5 via Max sub (the `opus` alias on Claude Code 2.1.280+; 5h+weekly windows, no extra-usage spend); Anthropic's go-to for long-running agentic coding, /frontier runs it at xhigh (reads the Opus 5 AA row when the feed lacks 5.5; CAPTAIN_FRONTIER_MODEL=fable brings Fable 5.1 back); architecture, gnarly debugging, escalation apex. /frontier runs it at xhigh since 2026-12-21; max is /max's"},
	// The route pins (legwords.go): one model on one named route, run only
	// when named. Like openshell they carry no worker prior: no rung needs
	// one, and their scorecards start from their own runs.
	{ID: LegGrokCLI, Transport: TransportGrokCLI, Model: "grok-4.7", AA: "grok-4-7",
		Ctx: 262144, Vision: true, Subscription: true, NamedOnly: true, Display: "Grok CLI (captain · grok -p, Grok Build)",
		Note: "xAI's own Grok Build CLI on this host (grok -p, grok-4.7 - its default once signed in, the model grok-max runs; grok-4.7-build-fast and grok-4.6 are also offered, CAPTAIN_GROK_CLI_MODEL pins one), on its own login (~/.grok/auth.json, `grok login`) or XAI_API_KEY; runs only when named (/grok-cli). The grok and grok-max legs are xAI through opencode"},
	{ID: LegCarbon, Transport: TransportOpencode, Provider: "openrouter", Model: "google/" + geminiCarbonModel, AA: geminiCarbonModel,
		PriceIn: 4, PriceOut: 20, Ctx: 1048576, Vision: true, Open: boolp(false), Prior: 9.5,
		// Medium work at most: the high-complexity pick sent it every long
		// task, and nine of those failed with nothing kept (stall kills, and
		// Google's 400 on a request ending with a model turn, 11-14 Nov).
		MaxClass: ClassMedium,
		Display:  "Gemini 4 Carbon (captain · OpenRouter)",
		Note:     "Gemini 4 Carbon via OpenRouter, paid per token ($4/M in, $20/M out; the $2/$10 introductory price ended). Out of /frontier since 2026-12-21: Neon scores higher (AA v5.1: 59 at xhigh against Carbon's 55 at high) for less ($7.52 a task against $8.80). /carbon forces it; /max /gemini-cli runs Carbon at its highest effort through the Gemini CLI"},
	{ID: LegNeon, Transport: TransportOpencode, Provider: "openrouter", Model: "google/" + geminiNeonModel, AA: geminiNeonModel, // the plain row is Neon at its top effort, xhigh
		PriceIn: 3, PriceOut: 15, Ctx: 1048576, Vision: true, Open: boolp(false), Frontier: true, Prior: 9.3,
		MaxClass: ClassMedium, // Carbon's long-run stalls (11-14 Nov) until Neon has its own record
		Display:  "Gemini 4 Neon (captain · OpenRouter)",
		Note:     "Gemini 4 Neon via OpenRouter, paid per token ($3/M in, $15/M out). Google's /frontier leg from 2026-12-21: AA v5.1 scores it 59 at xhigh, above Opus 5.5 at max (55), for $7.52 per index task - inside the price band (frontier_band.go). Medium work at most until it has a record on long runs; /neon forces it"},
	// gemini-cli and ergo are named-only CLI legs that run on this host with
	// their own credential stores. They never appear on automatic routing or
	// in /oss.
	{ID: LegGeminiCLI, Transport: TransportGeminiCLI, Model: "auto", AA: "",
		Ctx: 1048576, Vision: true, NamedOnly: true, Display: "Gemini CLI (captain · gemini -p, auto)",
		MaxClass: ClassHigh,
		Note:     "Google's Gemini CLI on this host (gemini -p --output-format stream-json, defaults to `auto`; CAPTAIN_GEMINI_CLI_MODEL pins one), on its own login (gcloud auth application-default login) or GOOGLE_GENAI_API_KEY; runs only when named (/gemini-cli). Not multimodal here because the headless JSON mode sends text prompts over a pipe. Uses --approval-mode yolo for typed turns."},
	{ID: LegErgo, Transport: TransportErgoCLI, Model: "amazon-ergo", AA: "amazon-ergo",
		Ctx: 131072, NamedOnly: true, Open: boolp(true), Display: "Ergo (captain · kiro-cli chat, amazon-ergo)",
		MaxClass: ClassHigh,
		Note:     "Amazon Ergo through Kiro CLI on this host (kiro-cli chat --v3 --no-interactive --model amazon-ergo; CAPTAIN_ERGO_MODEL and CAPTAIN_ERGO_EFFORT pin model and effort), via https://kiro.dev/docs/cli/. Ergo has no coding-agent binary of its own; Kiro is the agent. Runs only when named (/ergo, /ergo-cli). Not multimodal because Kiro does not support vision flags in headless mode."},
	// openshell carries no prior (0): it is a sandbox around a worker, not a
	// model, so it sits at the foot of AllLegs and AutoRoutes keeps it off the
	// ladder and the failover chain.
	{ID: LegOpenShell, Transport: TransportOpencodeShell, Provider: "openshell", Model: "team",
		Note: "NVIDIA OpenShell sandboxed execution (requires CAPTAIN_OPENSHELL_PREPARED, CAPTAIN_OPENSHELL_PILOT, CAPTAIN_OPENSHELL_ALLOWED and CAPTAIN_OPENSHELL_VERIFY env vars; runs one task in a MicroVM with Landlock, Shield and verified patch export)"},
}

// specs is the ACTIVE registry (defaults + overlay), keyed by id; specOrder
// keeps the insertion order that breaks prior ties.
var (
	specs     = map[Leg]LegSpec{}
	specOrder []Leg
)

// Spec returns the active entry for a leg.
func Spec(l Leg) (LegSpec, bool) {
	s, ok := specs[l]
	return s, ok
}

// ServesTasks reports whether a leg can take a task: its transport runs an
// agent. A decision leg (TransportSystemOne) answers typed questions and is
// never a worker rung, a model in the TUI's picker, a forced leg or a
// workflow stage - the brain asks it questions instead.
func ServesTasks(l Leg) bool {
	s, ok := specs[l]
	return ok && l != LegLocal && s.Transport != TransportSystemOne && s.Transport != TransportLocal
}

// AutoRoutes reports whether the router may hand a leg work on its own: a
// worker rung, a /frontier failover link, a leg on Jev's menu. An OpenShell
// leg serves tasks but only when named ("captain with openshell"): it is an
// execution backend, not a model with a benchmark prior, and it needs an
// operator-prepared sandbox (CAPTAIN_OPENSHELL_PREPARED) that a cold
// escalation cannot assume.
func AutoRoutes(l Leg) bool {
	s, ok := specs[l]
	return ok && ServesTasks(l) && s.Transport != TransportOpencodeShell && !s.NamedOnly
}

func boolp(b bool) *bool { return &b }

// Registry lists the active (non-disabled) legs in ladder order.
func Registry() []LegSpec {
	out := make([]LegSpec, 0, len(AllLegs))
	for _, l := range AllLegs {
		out = append(out, specs[l])
	}
	return out
}

// registryOverlay is the on-disk shape of ~/.captaincode/legs.json.
type registryOverlay struct {
	Legs    []LegSpec `json:"legs"`
	Disable []Leg     `json:"disable,omitempty"`
}

// RegistryOverlayPath is where operator-added legs live.
func RegistryOverlayPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".captaincode", "legs.json")
}

func resetRegistry() {
	specs = map[Leg]LegSpec{}
	specOrder = specOrder[:0]
	for _, s := range defaultLegSpecs {
		specs[s.ID] = s
		specOrder = append(specOrder, s.ID)
	}
}

// LoadRegistry (re)builds the active registry from the compiled defaults and
// the overlay at path ("" → the default path; a missing file is normal), then
// re-derives every table that depends on it. Returns how many overlay entries
// were added or changed.
func LoadRegistry(path string) (int, error) {
	resetRegistry()
	n := 0
	if path == "" {
		path = RegistryOverlayPath()
	}
	var loadErr error
	if path != "" {
		data, err := os.ReadFile(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			loadErr = err
		default:
			var ov registryOverlay
			if err := json.Unmarshal(data, &ov); err != nil {
				loadErr = fmt.Errorf("parse %s: %w", path, err)
			} else {
				for _, s := range ov.Legs {
					// An overlay entry for a compiled leg only carries the fields
					// it changes: validate the MERGED spec.
					merged := s
					if cur, ok := specs[s.ID]; ok {
						merged = mergeSpec(cur, s)
					}
					if err := validateSpec(merged); err != nil {
						loadErr = fmt.Errorf("%s: leg %q: %w", path, s.ID, err)
						continue
					}
					if _, ok := specs[s.ID]; !ok {
						specOrder = append(specOrder, s.ID)
					}
					specs[s.ID] = merged
					n++
				}
				for _, l := range ov.Disable {
					if s, ok := specs[l]; ok {
						s.Disabled = true
						specs[l] = s
						n++
					}
				}
			}
		}
	}
	applyRegistry()
	return n, loadErr
}

// reservedLegName: a new leg may not take a word the command language
// reserves. A compiled leg that shares one (openshell) may still be
// re-pointed by an overlay.
func reservedLegName(id string) bool {
	for _, d := range defaultLegSpecs {
		if string(d.ID) == id {
			return false
		}
	}
	if id == "auto" || IsFrontier(Leg(id)) {
		return true
	}
	for _, w := range slashControlWords {
		if w == id {
			return true
		}
	}
	return false
}

// validateSpec rejects entries that cannot run.
func validateSpec(s LegSpec) error {
	id := string(s.ID)
	if id == "" || strings.ContainsAny(id, " /\\\t\n") || strings.ToLower(id) != id {
		return errors.New("id must be a lowercase word (letters, digits, '-')")
	}
	if s.MaxClass != "" && s.MaxClass != ClassTrivial && s.MaxClass != ClassMedium {
		return fmt.Errorf("max_class is %q or %q", ClassTrivial, ClassMedium)
	}
	if reservedLegName(id) {
		return fmt.Errorf("/%s is a reserved word of the command language (docs/LANGUAGE.md §9)", id)
	}
	if s.ID == LegLocal && s.Transport != TransportLocal {
		return errors.New("local helper transport cannot be changed")
	}
	switch s.Transport {
	case "", TransportOpencode:
		if s.Provider == "" || s.Model == "" {
			return errors.New("opencode legs need provider and model")
		}
	case TransportLocal:
		if s.ID != LegLocal {
			return errors.New("local transport is reserved for the local helper")
		}
	case TransportSystemOne:
		if s.Provider == "" || s.Model == "" {
			return errors.New("system-one legs need provider and model")
		}
	case TransportClaudeCLI, TransportCursorCLI, TransportCodexCLI, TransportGrokCLI, TransportGeminiCLI, TransportErgoCLI:
	default:
		return fmt.Errorf("unknown transport %q", s.Transport)
	}
	return nil
}

// mergeSpec overlays non-zero fields of o onto base (an overlay entry for a
// compiled leg only needs the fields it changes).
func mergeSpec(base, o LegSpec) LegSpec {
	out := base
	if o.Transport != "" {
		out.Transport = o.Transport
	}
	if o.Provider != "" {
		out.Provider = o.Provider
	}
	if o.Model != "" {
		out.Model = o.Model
	}
	if o.AA != "" {
		out.AA = o.AA
	}
	if o.PriceIn != 0 {
		out.PriceIn = o.PriceIn
	}
	if o.PriceOut != 0 {
		out.PriceOut = o.PriceOut
	}
	if o.Ctx != 0 {
		out.Ctx = o.Ctx
	}
	if o.Vision {
		out.Vision = true
	}
	if o.NamedOnly {
		out.NamedOnly = true
	}
	if o.Frontier {
		out.Frontier = true
	}
	if o.Subscription {
		out.Subscription = true
	}
	if o.Prior != 0 {
		out.Prior = o.Prior
	}
	if len(o.DomainPrior) > 0 {
		out.DomainPrior = o.DomainPrior
	}
	if o.Display != "" {
		out.Display = o.Display
	}
	if o.Note != "" {
		out.Note = o.Note
	}
	if o.Env != "" {
		out.Env = o.Env
	}
	if len(o.Caps) > 0 {
		merged := map[Capability]Support{}
		for c, s := range out.Caps {
			merged[c] = s
		}
		for c, s := range o.Caps {
			merged[c] = s
		}
		out.Caps = merged
	}
	if o.Disabled {
		out.Disabled = true
	}
	if len(o.Hosts) > 0 {
		out.Hosts = o.Hosts
	}
	if o.MaxClass != "" {
		out.MaxClass = o.MaxClass
	}
	if len(o.Tiers) > 0 {
		merged := map[Tier]string{}
		for t, m := range out.Tiers {
			merged[t] = m
		}
		for t, m := range o.Tiers {
			merged[t] = m
		}
		out.Tiers = merged
	}
	return out
}

// applyRegistry re-derives every registry-dependent table.
func applyRegistry() {
	// Priors: compiled defaults come from the registry; priors.json overrides
	// are re-applied by the caller (LoadPriorOverrides) after this.
	qualityPriorDefaults = map[Leg]float64{}
	qualityPriors = map[Leg]float64{}
	domainPriors = map[Leg]map[Domain]float64{}
	legModels = map[Leg]struct{ Provider, Model string }{}
	active := make([]Leg, 0, len(specOrder))
	for _, id := range specOrder {
		s := specs[id]
		if s.Disabled {
			continue
		}
		if s.Transport == "" {
			s.Transport = TransportOpencode
			specs[id] = s
		}
		active = append(active, id)
		qualityPriorDefaults[id] = s.Prior
		qualityPriors[id] = s.Prior
		if len(s.DomainPrior) > 0 {
			dp := map[Domain]float64{}
			for d, p := range s.DomainPrior {
				dp[d] = p
			}
			domainPriors[id] = dp
		}
		if s.Transport == TransportOpencode {
			legModels[id] = struct{ Provider, Model string }{s.Provider, s.Model}
		}
	}
	AllLegs = active
	applyLegModelEnv()
	rebuildLadder()
	reloadVisionLegs()
}

// rebuildLadder orders AllLegs by active prior (stable: registry order breaks
// ties) and rebuilds the worker ladder for the current director. Called after
// any prior change so the ladder never escalates DOWN in quality.
func rebuildLadder() {
	sort.SliceStable(AllLegs, func(i, j int) bool { return QualityPrior(AllLegs[i]) < QualityPrior(AllLegs[j]) })
	Rungs = workerLadder(Director)
}

// SaveRegistryOverlay writes an overlay file.
func SaveRegistryOverlay(path string, ov registryOverlay) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(ov, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// ReadRegistryOverlay reads the overlay (empty when absent).
func ReadRegistryOverlay(path string) (registryOverlay, error) {
	var ov registryOverlay
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ov, nil
	}
	if err != nil {
		return ov, err
	}
	return ov, json.Unmarshal(data, &ov)
}

// AddLeg adds or updates an overlay entry and reloads the registry.
func AddLeg(path string, s LegSpec) error {
	if path == "" {
		path = RegistryOverlayPath()
	}
	ov, err := ReadRegistryOverlay(path)
	if err != nil {
		return err
	}
	// Validate what the entry will BE: merged over the existing overlay entry
	// and/or the compiled spec, so an update may carry only the changed fields.
	merged := s
	for _, cur := range ov.Legs {
		if cur.ID == s.ID {
			merged = mergeSpec(cur, s)
		}
	}
	for _, cur := range defaultLegSpecs {
		if cur.ID == s.ID {
			merged = mergeSpec(mergeSpec(cur, merged), s)
		}
	}
	if err := validateSpec(merged); err != nil {
		return err
	}
	replaced := false
	for i := range ov.Legs {
		if ov.Legs[i].ID == s.ID {
			ov.Legs[i] = mergeSpec(ov.Legs[i], s)
			replaced = true
		}
	}
	if !replaced {
		ov.Legs = append(ov.Legs, s)
	}
	keep := ov.Disable[:0]
	for _, l := range ov.Disable {
		if l != s.ID {
			keep = append(keep, l)
		}
	}
	ov.Disable = keep
	if err := SaveRegistryOverlay(path, ov); err != nil {
		return err
	}
	_, err = LoadRegistry(path)
	return err
}

// RemoveLeg drops an overlay-defined leg, or disables a compiled one.
func RemoveLeg(path string, id Leg) error {
	if path == "" {
		path = RegistryOverlayPath()
	}
	ov, err := ReadRegistryOverlay(path)
	if err != nil {
		return err
	}
	kept := ov.Legs[:0]
	found := false
	for _, s := range ov.Legs {
		if s.ID == id {
			found = true
			continue
		}
		kept = append(kept, s)
	}
	ov.Legs = kept
	if !found {
		compiled := false
		for _, s := range defaultLegSpecs {
			if s.ID == id {
				compiled = true
			}
		}
		if !compiled {
			return fmt.Errorf("unknown leg %q", id)
		}
		already := false
		for _, l := range ov.Disable {
			if l == id {
				already = true
			}
		}
		if !already {
			ov.Disable = append(ov.Disable, id)
		}
	}
	if err := SaveRegistryOverlay(path, ov); err != nil {
		return err
	}
	_, err = LoadRegistry(path)
	return err
}

func init() {
	resetRegistry()
	applyRegistry()
}

// classRank orders classes; an unknown class ranks as high.
func classRank(c Class) int {
	switch c {
	case ClassTrivial:
		return 0
	case ClassMedium:
		return 1
	}
	return 2
}

// ClassCap says why routing may not give a task of class c to leg l, or "".
func ClassCap(l Leg, c Class) string {
	sp, ok := specs[l]
	if !ok || sp.MaxClass == "" || classRank(c) <= classRank(sp.MaxClass) {
		return ""
	}
	return fmt.Sprintf("capped at %s work (legs.json max_class)", sp.MaxClass)
}
