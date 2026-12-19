/** @jsxImportSource @opentui/solid */
// Captain sidebar panel - the UI plugin that reshapes opencode's interface for
// captain-code. It renders captain's director, persistent worker legs with live
// status (idle/busy/cooling), hierarchical team scorecards, and a LIVE activity
// feed - all by polling the brain (`captain brain`, default http://127.0.0.1:14097).
import type { TuiPlugin, TuiPluginApi, TuiPluginModule } from "@opencode-ai/plugin/tui"
import { RGBA, TextAttributes } from "@opentui/core"
import { createSignal, createMemo, onCleanup, For, Show } from "solid-js"
import { existsSync } from "node:fs"
import { homedir, platform } from "node:os"
import { join } from "node:path"
import { hookEpilogue, logo, resumeCommand } from "./epilogue"
import { openInboxDialog } from "./inbox-dialog"
import { securityClient, securitySummary, type SecurityStatus } from "./security"

const id = "captain:sidebar"

const BRAIN = (globalThis as any).process?.env?.CAPTAIN_BRAIN_URL ?? "http://127.0.0.1:14097"
// The folder this TUI is open in. One brain serves every captain-code TUI on
// the machine, so each call names its workspace (?cwd=) or the panel shows
// another project's workers and memory (QMX showed "memory: ash", 2026-09-12).
// The launcher exports CAPTAIN_CWD to the TUI; a bare `opencode` run falls
// back to its cwd.
const CWD: string = (globalThis as any).process?.env?.CAPTAIN_CWD || (globalThis as any).process?.cwd?.() || ""
const brainURL = (path: string) => `${BRAIN}${path}${CWD ? (path.includes("?") ? "&" : "?") + "cwd=" + encodeURIComponent(CWD) : ""}`

const SPIN = ["⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"]

// Chrome profile: restyles the TUI to match the website demo without swapping
// live brain data. "demo" installs/selects the captain-demo theme and uses the
// demo cooling glyph; "default" restores the previous OpenCode theme.
type Chrome = "default" | "demo"
const DEMO_THEME = "captain-demo"
const DEMO_THEME_PATH = "themes/captain-demo.json"
const KV_CHROME = "captain.ui.chrome"
const KV_THEME_BEFORE = "captain.ui.theme.before_demo"
const envChrome = (): Chrome | undefined => {
  const v = String((globalThis as any).process?.env?.CAPTAIN_UI_CHROME ?? "").trim().toLowerCase()
  if (v === "demo" || v === "default") return v
  return undefined
}
const [chrome, setChrome] = createSignal<Chrome>("default")
const [chromeTick, setChromeTick] = createSignal(0)

type LegStat = { N: number; Scored: number; AvgQuality: number; AvgDurationMs: number; AvgTokens: number }
type TeamStat = { N: number; Scored: number; AvgQuality: number }
type WorkerStatus = "idle" | "busy" | "cooling"
type WorkerInfo = {
  leg: string
  status: WorkerStatus
  sessionID?: string
  title: string
  task?: string
  coolingUntil?: number
  runs: number
  elapsed_ms?: number
  from?: string // the TUI folder a run came from, when it is not this one
}
type Assignment = { leg: string; brief: string; team?: Assignment[] }
type LastRoute = {
  task: string
  leg: string
  model: string
  rationale: string
  at: string
  team?: string
  workers?: Assignment[]
}
type Stats = {
  director: string
  legs: Record<string, LegStat>
  teams?: Record<string, TeamStat>
  last: LastRoute | null
  workers?: WorkerInfo[]
}
type Activity = { at: string; kind: "route" | "run" | "done" | "feed"; leg: string; model: string; text: string; ms: number; effort?: string; label?: string }
// The roster (GET /v1/roster): each leg ranked by its perf index, its section
// (Frontier / Models), and a newer family member when one outscores it - plus
// the local agent CLIs with installed vs latest versions.
type RosterLeg = {
  leg: string
  label?: string
  model: string
  frontier: boolean
  perf?: number
  coding?: number
  slug?: string
  upgrade?: { slug: string; name: string; perf: number }
  subscription?: boolean
  open_weights?: boolean
  // What the leg runs at each effort (pkg harness.go EffortModels).
  models?: { model: string; efforts: string[] }[]
}
type CliStatus = { name: string; installed: string; latest?: string; outdated: boolean; legs: string }
type Roster = { perf_source: string; perf_as_of: string; perf_key?: boolean; legs: RosterLeg[]; cli: CliStatus[]; harness?: Record<string, string>; auto_upgrade?: string }
// The shield (GET /v1/proxy/stats): what never left the machine - secrets
// masked on the wire by the egress proxy and at the tool boundary.
type Shield = { mode: string; requests: number; secrets: number; identity: number; boundary?: { secrets: number; today: number } }

function View(props: { api: TuiPluginApi }) {
  const theme = () => {
    chromeTick()
    return props.api.theme.current
  }
  const [stats, setStats] = createSignal<Stats | null>(null)
  const [acts, setActs] = createSignal<Activity[]>([])
  const [workers, setWorkers] = createSignal<WorkerInfo[]>([])
  const [roster, setRoster] = createSignal<Roster | null>(null)
  const [shield, setShield] = createSignal<Shield | null>(null)
  const [security, setSecurity] = createSignal<SecurityStatus | null>(null)
  // This folder's held sent prompts and why its inbox is closed: kept on the
  // panel until the user acts, since a toast is gone before they look.
  const [inboxWait, setInboxWait] = createSignal<{ waiting: number; closed: string }>({ waiting: 0, closed: "" })
  // Q13: the last task this session started, and its outcome status.
  const [lastOutcome, setLastOutcome] = createSignal<{ task: string; status: string } | null>(null)
  // The last retarget's outcome, shown under Models for a few seconds.
  const [upgradeNote, setUpgradeNote] = createSignal("")
  const retarget = async (leg: string) => {
    setUpgradeNote(`${leg}: retargeting…`)
    try {
      const r = await fetch(brainURL("/v1/roster/upgrade"), { method: "POST", body: JSON.stringify({ leg }), signal: AbortSignal.timeout(30_000) })
      // A 404 is a brain older than this sidebar (loaded from source): it
      // never had the endpoint. Say what to do, not "404".
      if (r.status === 404) {
        setUpgradeNote(`✗ the running brain predates this control - captaincode.sh restart`)
      } else {
        const j = (await r.json()) as { result?: string; error?: string }
        setUpgradeNote(r.ok ? `✓ ${j.result ?? leg}` : `✗ ${j.error ?? r.status}`)
      }
      void pollRoster()
    } catch (e) {
      setUpgradeNote(`✗ ${leg}: ${String(e).slice(0, 60)}`)
    }
    setTimeout(() => setUpgradeNote(""), 12_000)
  }
  const [offline, setOffline] = createSignal(false)
  const [frame, setFrame] = createSignal(0)

  // One poll at a time, and a brain that stops answering is asked less
  // often: an abandoned fetch frees the TUI's socket but not the brain's
  // handler, so 16 TUIs polling a wedged brain every second left 116k
  // stuck handlers on it in 70 minutes (2026-10-18). Each failure doubles
  // the wait, up to 30s; the first answer brings back the 1s pace.
  let polling = false
  let fails = 0
  let nextPoll = 0
  const poll = async () => {
    if (polling || Date.now() < nextPoll) return
    polling = true
    try {
      // Every poll is bounded. Without a signal these three hung forever
      // against a brain that had stopped answering, and the panel opened a
      // NEW connection a second until the client pool capped out - one TUI
      // holding 256 sockets on a wedged brain (2026-09-23). A poll that is
      // late is a poll to abandon: the next one is a second away.
      const [rs, ra, rw] = await Promise.all([
        fetch(brainURL("/v1/stats"), { signal: AbortSignal.timeout(2500) }),
        fetch(brainURL("/v1/activity"), { signal: AbortSignal.timeout(2500) }),
        fetch(brainURL("/v1/workers"), { signal: AbortSignal.timeout(2500) }),
      ])
      if (!rs.ok) throw new Error(String(rs.status))
      const s = (await rs.json()) as Stats
      // Only touch a signal when its data changed: every set re-renders the
      // panel, and a panel re-rendering 8 times a second while the user scrolls
      // the sidebar is the one mechanism that could plausibly blank it.
      const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)
      if (!same(s, stats())) setStats(s)
      if (ra.ok) {
        const a = ((await ra.json()) as { activity: Activity[] }).activity ?? []
        if (!same(a, acts())) setActs(a)
      }
      let w: WorkerInfo[] | undefined
      if (rw.ok) w = ((await rw.json()) as { workers: WorkerInfo[] }).workers ?? []
      else if (s.workers) w = s.workers
      if (w && !same(w, workers())) setWorkers(w)
      if (offline()) setOffline(false)
      fails = 0
    } catch {
      setOffline(true)
      fails++
      nextPoll = Date.now() + Math.min(30_000, 1000 * 2 ** fails)
    } finally {
      polling = false
    }
  }
  void poll()
  const timer = setInterval(() => void poll(), 1000)
  // The inbox: prompts handed to this folder's TUI from outside it (`captain
  // send`, a watcher that saw the GPU come up). Submitted into the open
  // session as if typed - a user turn, the forced leg honoured, the answer
  // streaming - by the same SDK client the prompt box uses. Only a TUI
  // sitting in a session takes them; on the home screen they wait.
  const inboxTaken = new Set<string>()
  let inboxPolling = false
  const pollInbox = async () => {
    if (inboxPolling) return // its 3s timeout outlasts the 2s tick
    inboxPolling = true
    try {
      const cur = props.api.route.current as { name: string; params?: { sessionID?: string } }
      if (cur?.name !== "session" || !cur.params?.sessionID) {
        const r = await fetch(brainURL("/v1/inbox/held"), { signal: AbortSignal.timeout(3000) })
        if (r.ok) {
          const j = await r.json() as { held?: unknown[]; closed?: Record<string, string> }
          const wait = { waiting: j.held?.length ?? 0, closed: j.closed?.[CWD] ?? "" }
          if (wait.waiting !== inboxWait().waiting || wait.closed !== inboxWait().closed) setInboxWait(wait)
        }
        return
      }
      // The session id lets a worker's reply reach the session its turn came
      // from rather than whichever TUI is open in the folder (brain_reply.go).
      const r = await fetch(brainURL(`/v1/inbox?session=${encodeURIComponent(cur.params.sessionID)}`), { signal: AbortSignal.timeout(3000) })
      if (!r.ok) return
      const j = (await r.json()) as {
        items?: { id: string; text: string; leg?: string; from?: string; origin?: string }[]
        held?: { id: string; origin?: string; findings?: { kind: string; severity: string }[] }[]
        waiting?: number
        closed?: string
      }
      const wait = { waiting: j.waiting ?? 0, closed: j.closed ?? "" }
      if (wait.waiting !== inboxWait().waiting || wait.closed !== inboxWait().closed) setInboxWait(wait)
      // A sent prompt the injection screen held is never submitted: say so,
      // and how to review it (brain_inbox.go, captain inbox).
      for (const h of j.held ?? []) {
        const kinds = (h.findings ?? []).map((f) => f.kind)
        const why = kinds.includes("inbox closed")
          ? "this folder's inbox is closed, so every sent prompt waits for you"
          : kinds.includes("screening unavailable")
            ? "no screening model answered, so the message is still on hold"
            : `possible prompt injection (${kinds.join(", ")})`
        props.api.ui.toast({ title: "captain inbox held a message", message: `from ${h.origin || "an unnamed sender"}: ${why}. Click inbox in the sidebar to review.`, variant: "warning", duration: 15000 } as any)
      }
      for (const it of j.items ?? []) {
        if (!it?.text || inboxTaken.has(it.id)) continue
        inboxTaken.add(it.id)
        // The TUI's client is the v2 SDK (flat arguments): the v1 shape
        // {path, body} is silently dropped by its parameter builder and the
        // request goes to a literal "/session/{sessionID}/prompt_async".
        const body: any = { sessionID: cur.params.sessionID, parts: [{ type: "text", text: it.text }] }
        if (it.leg) body.model = { providerID: "captain", modelID: it.leg }
        const r = await (props.api.client as any).session.promptAsync(body)
        if (r?.error || (r?.response && !r.response.ok)) throw new Error(`inbox: ${r?.response?.status ?? ""}`)
        const who = it.origin || it.from
        props.api.ui.toast({ title: "captain inbox", message: `${who ? "from " + who + ": " : ""}${it.text.slice(0, 120)}`, variant: "info", duration: 8000 } as any)
      }
    } catch (e) {
      // A brain that is down is silence; a prompt that failed to land is not.
      if (!String(e).includes("abort") && !String(e).includes("fetch")) {
        props.api.ui.toast({ title: "captain inbox", message: String(e).slice(0, 160), variant: "error", duration: 8000 } as any)
      }
    } finally {
      inboxPolling = false
    }
  }
  const inboxTimer = setInterval(() => {
    void pollInbox()
    void pollOutcome()
  }, 2000)
  // The last task's outcome (Q13): pending, accepted, rejected or regressed,
  // for the session this TUI is in. GET /v1/outcome/last names the session by
  // its turn id; a session that started no task yet has no row.
  const pollOutcome = async () => {
    try {
      const cur = props.api.route.current as { name: string; params?: { sessionID?: string } }
      const id = cur?.name === "session" ? cur.params?.sessionID : ""
      if (!id) return
      const r = await fetch(brainURL(`/v1/outcome/last?turn=${encodeURIComponent(id)}`), { signal: AbortSignal.timeout(2500) })
      if (!r.ok) return
      const j = (await r.json()) as { task?: string; status?: string }
      if (j?.task && j?.status) {
        const next = { task: j.task, status: j.status }
        if (JSON.stringify(next) !== JSON.stringify(lastOutcome())) setLastOutcome(next)
      }
    } catch {
      /* brain down: the row keeps its last value */
    }
  }
  // The roster changes daily (a feed refresh, a CLI update), not per turn.
  const pollRoster = async () => {
    try {
      const r = await fetch(brainURL("/v1/roster"), { signal: AbortSignal.timeout(3000) })
      if (!r.ok) return
      const ro = (await r.json()) as Roster
      if (JSON.stringify(ro) !== JSON.stringify(roster())) setRoster(ro)
    } catch {}
    try {
      const r = await fetch(brainURL("/v1/proxy/stats"), { signal: AbortSignal.timeout(3000) })
      if (!r.ok) return
      const sh = (await r.json()) as Shield
      if (JSON.stringify(sh) !== JSON.stringify(shield())) setShield(sh)
    } catch {}
  }
  const pollSecurity = async () => {
    try {
      const next = await securityClient(brainURL("/v1/blackbox/status")).read()
      if (JSON.stringify(next) !== JSON.stringify(security())) setSecurity(next)
    } catch {}
  }
  void pollRoster()
  void pollSecurity()
  const securityTimer = setInterval(() => void pollSecurity(), 5000)
  const rosterTimer = setInterval(() => void pollRoster(), 60_000)
  // The spinner animates only while a leg is busy; an idle panel must not
  // repaint itself 8 times a second for nothing.
  const spin = setInterval(() => {
    if (workers().some((w) => w.status === "busy")) setFrame((f) => (f + 1) % SPIN.length)
  }, 120)
  onCleanup(() => {
    clearInterval(timer)
    clearInterval(inboxTimer)
    clearInterval(rosterTimer)
    clearInterval(securityTimer)
    clearInterval(spin)
  })

  // harness-provider for the list. Version and effort stay off this panel.
  // The map matches pkg/captaincode/harness.go and is used only when the
  // roster has not named the leg yet (a past run, or a brain from before
  // the harness field). Luna is always codex-cli: gpt-6-luna is a version
  // of that harness, not a row.
  const HARNESS_FALLBACK: Record<string, string> = {
    claude: "claude-cli", "codex-cli": "codex-cli", cursor: "cursor-cli", luna: "codex-cli",
    codex: "codex-cli", grok: "grok-xai", "grok-max": "grok-xai",
    kimi: "kimi-nim", glm: "glm-nim", "ds-flash": "deepseek-nim", "ds4-flash": "deepseek-hf",
    step: "step-hf", gemini: "gemini-openrouter", "gpt-oss": "gpt-oss-openrouter",
    qwen: "qwen-openrouter", minimax: "minimax-openrouter", deepseek: "deepseek-openrouter",
    mistral: "mistral-openrouter", carbon: "gemini-openrouter",
    free: "nemotron-opencode", openshell: "openshell-nvidia",
  }
  const harnessOf = (leg: string) => {
    if (leg === "luna") return "codex-cli"
    const named = roster()?.harness?.[leg]
    if (named && named.includes("-")) return named
    const label = roster()?.legs.find((r) => r.leg === leg)?.label
    if (label && label.includes("-")) return label
    return HARNESS_FALLBACK[leg] ?? leg
  }
  const modelAt = (leg: string, effort?: string) => {
    if (leg === "luna") return "gpt-6-luna"
    const ro = roster()?.legs.find((r) => r.leg === leg)
    if (!ro?.models?.length) return ro?.model
    return (ro.models.find((m) => effort && m.efforts.includes(effort)) ?? ro.models[Math.min(1, ro.models.length - 1)]).model
  }
  // How a run reads on Last Runs and in the session: harness:model@effort:x.
  const isLane = (name?: string) => !!name && /^(frontier|team|pool|director|context|workflow|auto)$/.test(name)
  const runLabel = (leg: string, effort?: string, model?: string) => {
    // frontier is a lane. The row names claude or codex-cli, not the lane.
    if (isLane(leg)) return ""
    const harness = harnessOf(leg)
    const version = model && model !== leg && !isLane(model) && model !== "openshell"
      ? model.split("/").pop()!.toLowerCase()
      : modelAt(leg, effort)
    const eff = effort || "default"
    return version ? `${harness}:${version}@effort:${eff}` : `${harness}@effort:${eff}`
  }
  const runLine = (a: Activity) => {
    if (a.kind === "feed") return a.leg
    if (a.label && !isLane(a.label)) return a.label
    // A workspace note (the task named another repo, or ran isolated) is not
    // a run: it names the folder, never harness:model@effort.
    if (a.leg === "workspace") return `workspace ${a.model}`
    if (a.kind === "route" || a.kind === "run" || a.kind === "done") return runLabel(a.leg, a.effort, a.model)
    return isLane(a.leg) ? "" : harnessOf(a.leg)
  }

  const feed = createMemo(() => acts().slice(0, 7))
  const running = createMemo(() => {
    const busy = workers().find((w) => w.status === "busy")
    if (busy) return harnessOf(busy.leg)
    const a = acts()[0]
    return a && a.kind === "run" ? harnessOf(a.leg) : null
  })

  // One row per leg: the roster's ranking (perf index, highest first) merged
  // with live state (busy / cooling / idle) and the scorecard. Two sections:
  // Frontier - the legs /frontier addresses, in its failover order - and
  // Models, everything else. The pseudo-legs (frontier, team, workflow) are
  // modes, not models: they never get a row (2026-09-13). Without a roster
  // (older brain) every leg lands in Models, most used first.
  type LegRow = { leg: string; w?: WorkerInfo; st?: LegStat; ro?: RosterLeg }
  const MODES = new Set(["frontier", "team", "workflow", "auto"])
  const allRows = createMemo<LegRow[]>(() => {
    const st = stats()?.legs ?? {}
    const live = new Map(workers().map((w) => [w.leg, w] as const))
    const ro = new Map((roster()?.legs ?? []).map((r) => [r.leg, r] as const))
    const ids = new Set([...ro.keys(), ...Object.keys(st), ...live.keys()])
    const pos = new Map((roster()?.legs ?? []).map((r, i) => [r.leg, i] as const))
    return [...ids]
      .filter((leg) => !MODES.has(leg))
      .map((leg) => ({ leg, w: live.get(leg), st: st[leg], ro: ro.get(leg) }))
      .sort((a, b) => (pos.get(a.leg) ?? 999) - (pos.get(b.leg) ?? 999) || (b.st?.N ?? 0) - (a.st?.N ?? 0) || a.leg.localeCompare(b.leg))
  })
  // One list, ranked by perf. Each row is a harness-provider (codex-cli,
  // grok-xai, kimi-nim). Version and effort are on Last Runs and on the
  // session header of the turn, not on this list.
  const modelRows = allRows
  // Local agent CLIs with an update available; hidden when all are current.
  const staleCLIs = createMemo(() => (roster()?.cli ?? []).filter((c) => c.outdated))
  const upgrades = createMemo(() => allRows().filter((r) => r.ro?.upgrade).length)
  // Where the ranking comes from, when it is not today's feed: the compiled
  // snapshot, or a cache with its date - and whether it can get fresher.
  const perfNote = () => {
    const r = roster()
    if (!r) return ""
    const src = r.perf_source === "snapshot" ? " (snapshot)" : r.perf_source === "cache" ? ` (cache ${r.perf_as_of})` : ""
    return src + (r.perf_key === false ? " · no AA key" : "")
  }
  const fmtElapsed = (ms: number) => {
    const s = Math.round(ms / 1000)
    return s < 60 ? `${s}s` : `${Math.floor(s / 60)}m${String(s % 60).padStart(2, "0")}s`
  }

  const teams = createMemo(() => {
    const s = stats()
    if (!s?.teams) return [] as [string, TeamStat][]
    return Object.entries(s.teams).sort((a, b) => b[1].N - a[1].N)
  })

  const lastTeam = createMemo(() => stats()?.last?.workers)

  const kindColor = (k: Activity["kind"]) =>
    k === "route" ? theme().accent : k === "done" ? theme().success : k === "feed" ? theme().warning : theme().text

  const statusColor = (status: WorkerStatus) => {
    if (status === "busy") return theme().accent
    if (status === "cooling") return theme().warning
    return theme().success
  }

  const statusGlyph = (w: WorkerInfo) =>
    w.status === "busy" ? SPIN[frame()] : w.status === "cooling" ? (chrome() === "demo" ? "❄" : "~") : "·"

  const statusLabel = (w: WorkerInfo) => {
    if (w.status === "busy") return `${SPIN[frame()]} busy`
    if (w.status === "cooling") {
      const left = w.coolingUntil ? Math.max(0, Math.ceil((w.coolingUntil - Date.now()) / 1000)) : 0
      return left > 0 ? `cooling ${left}s` : "cooling"
    }
    return "idle"
  }

  // One row per harness-provider. Version and effort are not on this list.
  // They are on Last Runs and on the session header of the turn.
  type HarnessRow = { label: string; legs: LegRow[] }
  const harnessRows = createMemo<HarnessRow[]>(() => {
    const groups = new Map<string, LegRow[]>()
    for (const r of modelRows()) {
      const label = harnessOf(r.leg)
      if (!label.includes("-")) continue
      groups.set(label, [...(groups.get(label) ?? []), r])
    }
    return [...groups.entries()].map(([label, legs]) => ({ label, legs }))
  })

  // One harness row: status glyph, harness-provider, perf, run count.
  // No model version and no effort. Those belong on the run line.
  const HarnessLine = (p: { h: HarnessRow }) => {
    const legs = () => p.h.legs
    const busy = () => legs().find((r) => r.w?.status === "busy")
    const cooling = () => legs().find((r) => r.w?.status === "cooling")
    const shown = () => busy() ?? cooling() ?? legs()[0]
    const perf = () => {
      const best = Math.max(...legs().map((r) => r.ro?.perf ?? 0))
      return best > 0 ? best.toFixed(0) : ""
    }
    const n = () => legs().reduce((s, r) => s + (r.st?.N ?? 0), 0)
    const detail = () => {
      const b = busy()
      if (b?.w) return `${fmtElapsed(b.w.elapsed_ms ?? 0)}${b.w.from ? " · from " + b.w.from : ""}${b.w.task ? " · " + b.w.task.slice(0, 26) : ""}`
      const c = cooling()
      if (c?.w) return statusLabel(c.w)
      return n() > 0 ? `n=${n()}` : ""
    }
    const upgrade = () => legs().find((r) => r.ro?.upgrade && r.w?.status !== "busy")
    const isDirector = () => legs().some((r) => r.leg === stats()?.director)
    return (
      <box>
        <box flexDirection="row" gap={1}>
          <text fg={shown().w ? statusColor(shown().w!.status) : theme().textMuted}>{shown().w ? statusGlyph(shown().w!) : "·"}</text>
          <text fg={isDirector() ? theme().accent : theme().text}>{(isDirector() ? "☸ " : "") + p.h.label}</text>
          <text fg={legs().some((r) => r.ro?.open_weights) ? theme().success : theme().textMuted}>{perf()}</text>
          <text fg={theme().textMuted} wrapMode="word">
            {detail()}
          </text>
        </box>
        <Show when={upgrade()}>
          {/* Click retargets now. CAPTAIN_AUTO_UPGRADE writes the same pin only while idle. */}
          <text fg={theme().warning} attributes={TextAttributes.UNDERLINE} onMouseUp={() => void retarget(upgrade()!.leg)}>
            {`  ⇡ ${upgrade()!.ro!.upgrade!.slug} (${upgrade()!.ro!.upgrade!.perf.toFixed(0)})`}
          </text>
        </Show>
      </box>
    )
  }

  return (
    <box>
      <Dashboards api={props.api} />
      <box flexDirection="row" gap={1}>
        <text fg={theme().text}>
          <b>Captain</b>
        </text>
        <Show when={stats()}>
          <text fg={theme().textMuted}> director: {stats()!.director}</text>
        </Show>
        <Show when={running()}>
          <text fg={theme().accent}>
            {" "}
            {SPIN[frame()]} {running()}…
          </text>
        </Show>
      </box>

      <Show when={offline()}>
        <text fg={theme().textMuted}>
          <i>brain offline - run `captain brain`</i>
        </text>
      </Show>

      {/* Models: every leg, ranked by perf. ☸ = director, ⇡ = a newer model in the family. */}
      <Show when={modelRows().length && !offline()}>
        <box>
          <text> </text>
          <text fg={theme().text}>
            <b>Models</b>
            <span style={{ fg: theme().textMuted }}> perf{perfNote()}</span>
            <Show when={upgrades() > 0}>
              <span style={{ fg: theme().warning }}> ⇡{upgrades()} newer</span>
            </Show>
          </text>
          <For each={harnessRows()}>{(h) => <HarnessLine h={h} />}</For>
          <Show when={upgradeNote()}>
            <text fg={theme().textMuted} wrapMode="word">
              {upgradeNote()}
            </text>
          </Show>
          <Show when={upgrades() > 0 && !upgradeNote()}>
            <text fg={theme().textMuted}>
              <i>{roster()?.auto_upgrade && roster()!.auto_upgrade !== "off" ? `auto-upgrade ${roster()!.auto_upgrade} when idle · click a ⇡ to retarget now` : "click a ⇡ to retarget that leg · `captain upgrade --models`"}</i>
            </text>
          </Show>
        </box>
      </Show>

      {/* The shield: secrets that never left the machine. */}
      <Show when={shield() && !offline()}>
        <text> </text>
        <box flexDirection="row" gap={1}>
          <text fg={shield()!.mode === "off" ? theme().warning : theme().success}>{shield()!.mode === "off" ? "○" : "●"}</text>
          <text fg={theme().text}>shield</text>
          <text fg={theme().textMuted}>
            {shield()!.mode === "off"
              ? "off (CAPTAIN_REDACT=off)"
              : `${shield()!.secrets + (shield()!.boundary?.secrets ?? 0)} secrets masked · ${shield()!.identity} identity · wire ${shield()!.requests}`}
          </text>
        </box>
      </Show>

      <Show when={security() && !offline()}>
        <box flexDirection="row" gap={1}>
          <text fg={security()!.snapshot_ok && security()!.mode_valid ? theme().success : theme().warning}>●</text>
          <text fg={theme().text}>security</text>
          <text fg={theme().textMuted} wrapMode="word">{securitySummary(security()!)}</text>
        </box>
      </Show>

      {/* Sent prompts held for the user, and a closed inbox. */}
      <Show when={!offline()}>
        <text> </text>
        <box flexDirection="row" gap={1}>
          <text fg={inboxWait().waiting || inboxWait().closed ? theme().warning : theme().textMuted}>✉</text>
          <text fg={theme().accent} attributes={TextAttributes.UNDERLINE} onMouseUp={() => openInboxDialog(props.api, brainURL("/v1/inbox/held"), (waiting) => setInboxWait((state) => ({ ...state, waiting })))}>inbox</text>
          <text fg={theme().textMuted} wrapMode="word">
            {[
              inboxWait().waiting ? `${inboxWait().waiting} held for you · click to review` : "no held messages · click to review",
              inboxWait().closed ? `closed: ${inboxWait().closed} · ! captain inbox open` : "",
            ]
              .filter(Boolean)
              .join(" · ")}
          </text>
        </box>
      </Show>

      {/* The last task's outcome (Q13) and the words that change it. */}
      <Show when={lastOutcome() && !offline()}>
        <box flexDirection="row" gap={1}>
          <text fg={lastOutcome()!.status === "accepted" ? theme().success : lastOutcome()!.status === "pending" ? theme().textMuted : theme().warning}>●</text>
          <text fg={theme().text}>outcome</text>
          <text fg={theme().textMuted} wrapMode="word">
            {lastOutcome()!.status === "pending" ? "pending · /accept /reject when you judge it" : `${lastOutcome()!.status} · ${lastOutcome()!.task}`}
          </text>
        </box>
      </Show>

      {/* Local agent CLIs behind on their published version. */}
      <Show when={staleCLIs().length && !offline()}>
        <box>
          <For each={staleCLIs()}>
            {(c) => (
              <box flexDirection="row" gap={1}>
                <text fg={theme().warning}>⇡</text>
                <text fg={theme().text}>{c.name}</text>
                <text fg={theme().textMuted}>
                  {c.installed} → {c.latest} · `captain upgrade`
                </text>
              </box>
            )}
          </For>
        </box>
      </Show>

      <PromptsLink api={props.api} />

      <Show when={showQuit}>
        <QuitLink api={props.api} />
      </Show>

      {/* Hierarchical team last assigned by the director. */}
      <Show when={lastTeam()?.length}>
        <box>
          <text> </text>
          <text fg={theme().text}>
            <b>Team</b>
            <Show when={stats()?.last?.team}>
              <span style={{ fg: theme().textMuted }}> {stats()!.last!.team}</span>
            </Show>
          </text>
          <For each={lastTeam()!}>
            {(node) => (
              <TeamNode
                node={node}
                depth={0}
                text={theme().text}
                muted={theme().textMuted}
                accent={theme().accent}
                name={harnessOf}
              />
            )}
          </For>
        </box>
      </Show>

      {/* Last Runs - routing picks + each worker start/finish. */}
      <Show
        when={feed().length}
        fallback={
          <Show when={stats() && !offline()}>
            <text fg={theme().textMuted}>
              <i>routing on - send a prompt</i>
            </text>
          </Show>
        }
      >
        <text> </text>
        <text fg={theme().text}>
          <b>Last Runs</b>
        </text>
        <For each={feed()}>
          {(a, i) => (
            <box>
              <box flexDirection="row" gap={1}>
                <text fg={theme().textMuted}>{a.at}</text>
                <text fg={kindColor(a.kind)}>
                  {a.kind === "run" && i() === 0 && running()
                    ? SPIN[frame()]
                    : a.kind === "route"
                      ? "→"
                      : a.kind === "done"
                        ? "✓"
                        : a.kind === "feed"
                          ? "⇡"
                          : "▶"}{" "}
                  {runLine(a)}
                </text>
                <Show when={a.ms > 0}>
                  <text fg={theme().textMuted}>{a.ms >= 1000 ? `${(a.ms / 1000).toFixed(1)}s` : `${a.ms}ms`}</text>
                </Show>
              </box>
              <Show when={a.text}>
                <text fg={theme().textMuted} wrapMode="word">
                  {a.text}
                </text>
              </Show>
            </box>
          )}
        </For>
      </Show>

      {/* Ensemble scorecards. */}
      <Show when={teams().length}>
        <For each={teams()}>
          {([team, st]) => (
            <box flexDirection="row" gap={1}>
              <text fg={theme().accent}>{team}</text>
              <text fg={theme().textMuted}>
                n={st.N} {st.Scored > 0 ? `q${st.AvgQuality.toFixed(1)}` : "-"}
              </text>
            </box>
          )}
        </For>
      </Show>

    </box>
  )
}

function TeamNode(props: { node: Assignment; depth: number; text: RGBA; muted: RGBA; accent: RGBA; name: (leg: string) => string }) {
  const pad = "  ".repeat(props.depth)
  return (
    <box>
      <box flexDirection="row" gap={1}>
        <text fg={props.text}>
          {pad}
          {props.depth > 0 ? "↳ " : "• "}
          {props.name(props.node.leg)}
        </text>
        <Show when={props.node.team?.length}>
          <text fg={props.accent}>team/{props.node.team!.length}</text>
        </Show>
      </box>
      <Show when={props.node.brief}>
        <text fg={props.muted} wrapMode="word">
          {pad}  {props.node.brief.slice(0, 48)}
        </text>
      </Show>
      <Show when={props.node.team?.length}>
        <For each={props.node.team!}>
          {(child) => (
            <TeamNode
              node={child}
              depth={props.depth + 1}
              text={props.text}
              muted={props.muted}
              accent={props.accent}
              name={props.name}
            />
          )}
        </For>
      </Show>
    </box>
  )
}



// ── clickable dashboards ─────────────────────────────────────────────────────
// Two things worth a click from inside a session: the captain dashboard
// (~/.captaincode/dashboard, rebuilt every 5 min by the LaunchAgent) and the
// Euclid dashboard of the brain this project reads - shown only when the
// euclid MCP is actually registered in this TUI and a built dashboard exists.
// Click = onMouseUp, the same mechanism as the TUI's own Link component; the
// URL is opened with the platform opener rather than an npm dependency.
function openInBrowser(url: string) {
  // CAPTAIN_UI_OPEN_LOG: record instead of opening (tests drive the TUI on a
  // pty and must not pop browser windows on the machine running them).
  const logTo = (globalThis as any).process?.env?.CAPTAIN_UI_OPEN_LOG
  if (logTo) {
    try {
      require("node:fs").appendFileSync(logTo, `${new Date().toISOString()} open ${url}\n`)
    } catch {}
    return
  }
  const cmd = platform() === "darwin" ? ["open", url] : platform() === "win32" ? ["cmd", "/c", "start", "", url] : ["xdg-open", url]
  try {
    ;(globalThis as any).Bun?.spawn(cmd, { stdout: "ignore", stderr: "ignore" })
  } catch {
    /* a link that cannot open is not worth a crash */
  }
}

type BuildPlan = { host: string; steps: string[][]; env: Record<string, string>; staticFrom?: string }
type DashLink = { label: string; url: string; build?: BuildPlan }

// euclidEngine locates a Euclid checkout that can build a dashboard for ANY
// brain when explicitly configured via CAPTAIN_EUCLID_ENGINE. A vendored copy
// inside a brain's bin/ is preferred when present, because it matches that
// brain's format.
function euclidEngine(): string | undefined {
  const env = (globalThis as any).process?.env ?? {}
  const candidate = env.CAPTAIN_EUCLID_ENGINE
  if (!candidate) return undefined
  if (existsSync(join(candidate, "dashboard", "build-dashboard.py")) && existsSync(join(candidate, "engine", "build-catalog.py"))) {
    return candidate
  }
  return undefined
}

// buildPlan says how to build the dashboard of a brain rooted at <host>/.euclid.
// The dashboard needs the relation index first (build-catalog.py writes
// .euclid/index/graph.json; without it build-dashboard.py dies on an empty
// JSON read - found on a copy of the main brain, 2026-09-11), then the data,
// then the static page copied beside the data when the brain has none.
function captainBin(): string {
  const env = (globalThis as any).process?.env ?? {}
  if (env.CAPTAIN_BIN) return env.CAPTAIN_BIN
  const local = join(homedir(), ".local", "bin", "captain")
  return existsSync(local) ? local : "captain"
}

function buildPlan(root: string, opts: { create?: boolean } = {}): BuildPlan | undefined {
  const host = join(root, "..")
  const vendored = join(root, "bin")
  if (opts.create) {
    const engine = euclidEngine()
    if (!engine) return undefined
    return {
      host,
      steps: [
        // init --repo also bootstraps VISION/MAP/BRAIN from the repo's docs
        // when the brain is up; the explicit step covers a brain that was down.
        [captainBin(), "euclid", "init", "--repo"],
        [captainBin(), "euclid", "bootstrap", "--apply"],
        ["python3", join(engine, "engine", "build-catalog.py")],
        ["python3", join(engine, "dashboard", "build-dashboard.py")],
      ],
      env: { EUCLID_ROOT: host, CAPTAIN_CWD: host },
      staticFrom: join(engine, "dashboard"),
    }
  }
  if (existsSync(join(vendored, "build-dashboard.py"))) {
    const steps = [["python3", join(vendored, "build-dashboard.py")]]
    if (existsSync(join(vendored, "build-catalog.py"))) steps.unshift(["python3", join(vendored, "build-catalog.py")])
    return { host, steps, env: { EUCLID_ROOT: host } }
  }
  const engine = euclidEngine()
  if (!engine) return undefined
  return {
    host,
    steps: [
      ["python3", join(engine, "engine", "build-catalog.py")],
      ["python3", join(engine, "dashboard", "build-dashboard.py")],
    ],
    env: { EUCLID_ROOT: host },
    staticFrom: join(engine, "dashboard"),
  }
}

// openDashboard opens a built dashboard, or builds it first and opens it when
// the build finishes. The brain does the building (POST /v1/euclid/reindex:
// scaffold + bootstrap on ?create=1, then catalog + dashboard) - the same
// engine the launch-time `captain euclid ensure` and the dashboard's own
// Regenerate button use. Spawning python from the TUI is the fallback for a
// brain that is down.
async function openDashboard(l: DashLink, refresh: () => Promise<void>) {
  if (!l.build) return openInBrowser(l.url)
  const target = l.url.replace(/^file:\/\//, "")
  try {
    const which = l.label.includes("main brain") ? "main" : "local"
    const create = l.label.includes("(create)") ? "&create=1" : ""
    const r = await fetch(brainURL(`/v1/euclid/reindex?brain=${which}${create}`), { method: "POST", signal: AbortSignal.timeout(10 * 60_000) })
    if (r.ok) {
      await refresh()
      if (existsSync(target)) openInBrowser(l.url)
      return
    }
  } catch {
    /* brain down: build locally below */
  }
  try {
    const env = { ...((globalThis as any).process?.env ?? {}), ...l.build.env }
    for (const step of l.build.steps) {
      const proc = (globalThis as any).Bun?.spawn(step, { cwd: l.build.host, env, stdout: "ignore", stderr: "ignore" })
      await proc?.exited
    }
    if (l.build.staticFrom) {
      const { copyFileSync } = await import("node:fs")
      const dir = join(target, "..")
      for (const f of ["index.html", "app.js", "style.css"]) {
        if (!existsSync(join(dir, f)) && existsSync(join(l.build.staticFrom, f))) copyFileSync(join(l.build.staticFrom, f), join(dir, f))
      }
    }
  } catch {
    /* no python, or a step failed: the link stays a "(build)" link */
  }
  await refresh()
  if (existsSync(target)) openInBrowser(l.url)
}

// quitTui asks the app to exit the way ctrl+d would; if the keymap will not
// take it, exit the process. Exists because a click still lands when keys do
// not (2026-09-11: tab, ctrl+x and ctrl+p dead, mouse fine).
function quitTui(api: TuiPluginApi) {
  try {
    ;(api as any).keymap?.dispatchCommand?.("app.exit")
  } catch {}
  setTimeout(() => {
    try {
      ;(globalThis as any).process?.exit?.(0)
    } catch {}
  }, 800)
}

// The quit control exists for when keys are dead. That was the prompt-side
// tag stealing input (confirmed 2026-09-11: with the tag off, ctrl+c works
// again), so it is hidden unless CAPTAIN_UI_QUIT_LINK=1 asks for it.
const showQuit = (globalThis as any).process?.env?.CAPTAIN_UI_QUIT_LINK === "1"

// The one place a mouse can reach prompt editing (see openPromptsDialog).
function PromptsLink(props: { api: TuiPluginApi }) {
  return (
    <box>
      <text fg={CAPTAIN_BLUE} attributes={TextAttributes.UNDERLINE} onMouseUp={() => openPromptsDialog(props.api, false, "prompts")}>
        {"edit or delete a prompt ✎"}
      </text>
    </box>
  )
}

function QuitLink(props: { api: TuiPluginApi }) {
  return (
    <box marginTop={1}>
      <text fg={RGBA.fromHex("#e06c75")} attributes={TextAttributes.UNDERLINE} onMouseUp={() => quitTui(props.api)}>
        {"quit captain-code ✕"}
      </text>
    </box>
  )
}

function Dashboards(props: { api: TuiPluginApi }) {
  const [links, setLinks] = createSignal<DashLink[]>([])
  const captainDash = join(homedir(), ".captaincode", "dashboard", "index.html")

  const refresh = async () => {
    try {
      await refreshLinks()
    } catch {
      /* a broken link check must never take the panel down */
    }
  }
  const refreshLinks = async () => {
    const out: DashLink[] = []
    if (existsSync(captainDash)) out.push({ label: "captain dashboard", url: "file://" + captainDash })
    // Euclid: only when this TUI has the euclid MCP, and only for a brain that
    // actually built a dashboard (build-dashboard.py writes <root>/dashboard).
    const hasEuclidMcp = (props.api.state as any)?.mcp?.()?.some?.((m: { id?: string; name?: string }) => (m.id ?? m.name) === "euclid") ?? false
    if (hasEuclidMcp) {
      try {
        const r = await fetch(brainURL("/v1/euclid/status"), { signal: AbortSignal.timeout(2000) })
        if (r.ok) {
          const st = (await r.json()) as {
            cwd?: string
            brains?: { Root: string; Label: string; Kind: string }[]
            checks?: { kind: string; root: string; present: boolean; journal: number; attention: string }[]
          }
          // The launch check, one short hint per brain: what waits for a
          // distill, or what is still a template. Long phrases are cut to the
          // first clause so the row stays on one sidebar line.
          const hint = (kind: "main" | "local") => {
            const c = (st.checks ?? []).find((x) => x.kind === kind)
            if (!c || !c.present) return ""
            if (c.attention) return " · " + c.attention.split(";")[0].split(",")[0]
            if (c.journal > 0) return ` · ${c.journal} to distill`
            return ""
          }
          // Two brains matter here: the main brain (~/.euclid) and the brain of
          // the folder captain-code was opened in. Linked repositories and other
          // developers' subtrees are search-only and would only add rows.
          const cwd = st.cwd ?? ""
          const seen = new Set<string>()
          // Kind "repo" is <repo>/.euclid, the brain a dashboard is built for;
          // "developer" is a subtree inside it and has no dashboard of its own.
          const mine = (st.brains ?? []).filter((b) => b.Kind === "main" || (b.Kind === "repo" && cwd && b.Root.startsWith(cwd)))
          for (const b of mine) {
            if (seen.has(b.Root)) continue
            seen.add(b.Root)
            // A dashboard is built per BRAIN (the memory in <repo>/.euclid) by
            // the engine vendored in that brain's bin/. Three states:
            //   built             -> link opens it
            //   buildable         -> "(build)": first click builds, then opens
            //   no engine anywhere -> nothing to show
            const idx = join(b.Root, "dashboard", "index.html")
            const who = b.Kind === "main" ? "main brain" : b.Label.replace(/^repo:/, "")
            const h = hint(b.Kind === "main" ? "main" : "local")
            if (existsSync(idx)) {
              out.push({ label: `memory: ${who}${h}`, url: "file://" + idx })
              continue
            }
            const plan = buildPlan(b.Root)
            if (plan) out.push({ label: `memory: ${who} (build)${h}`, url: "file://" + idx, build: plan })
          }
          // No repo brain for the folder captain-code was opened in: offer to
          // create one (listed after the main brain). `captain euclid init --repo` scaffolds <repo>/.euclid
          // (it honours CAPTAIN_CWD), then the engine builds the dashboard.
          if (cwd && !mine.some((b) => b.Kind === "repo") && existsSync(join(cwd, ".git"))) {
            const root = join(cwd, ".euclid")
            const plan = buildPlan(root, { create: true })
            if (plan) {
              const name = cwd.split("/").filter(Boolean).pop() ?? "local"
              out.push({ label: `memory: ${name} (create)`, url: "file://" + join(root, "dashboard", "index.html"), build: plan })
            }
          }
        }
      } catch {
        /* brain down: no euclid link this round */
      }
    }
    if (JSON.stringify(out) !== JSON.stringify(links())) setLinks(out)
  }
  void refresh()
  const timer = setInterval(() => void refresh(), 30_000)
  onCleanup(() => clearInterval(timer))

  return (
    <Show when={links().length}>
      {/* One link per line: the sidebar is 42 columns, two links do not fit. */}
      <box flexDirection="column" marginTop={1} marginBottom={1}>
        <For each={links()}>
          {(l) => (
            <text fg={CAPTAIN_BLUE} attributes={TextAttributes.UNDERLINE} onMouseUp={() => openDashboard(l, refresh)}>
              {`${l.label} ↗`}
            </text>
          )}
        </For>
      </box>
    </Show>
  )
}

// ── home_logo ────────────────────────────────────────────────────────────────
// The wordmark, lifted out of the fork. This slot is why Captain Code no longer
// needs a fork for branding: opencode 1.17.20 renders whatever a plugin puts
// here instead of its own logo. EDIT THE GLYPHS in epilogue.ts: the launcher
// runs stock opencode, so packages/tui/src/logo.ts (the fork) only shows under
// CAPTAIN_USE_FORK=1 (a logo edit there changed nothing on screen, 2026-09-13).
// The exit screen draws the same glyphs.

const CAPTAIN_BLUE = RGBA.fromHex("#5c9cf5")
const CODE_WHITE = RGBA.fromHex("#ffffff")
const CAPTAIN_SHADOW = RGBA.fromHex("#28508c")
const CODE_SHADOW = RGBA.fromHex("#3a3a3a")

// The wordmark uses four marks: `_` a shadowed blank, `^` a lit half block,
// `~` a shadowed half block, `,` a shadowed lower half block.
function renderLine(line: string, fg: RGBA, shadow: RGBA, bold: boolean) {
  return Array.from(line).map((char) => {
    if (char === "_") return <text fg={fg} bg={shadow} attributes={bold ? TextAttributes.BOLD : undefined} selectable={false}>{" "}</text>
    if (char === "^") return <text fg={fg} bg={shadow} attributes={bold ? TextAttributes.BOLD : undefined} selectable={false}>▀</text>
    if (char === "~") return <text fg={shadow} attributes={bold ? TextAttributes.BOLD : undefined} selectable={false}>▀</text>
    if (char === ",") return <text fg={shadow} attributes={bold ? TextAttributes.BOLD : undefined} selectable={false}>▄</text>
    return <text fg={fg} attributes={bold ? TextAttributes.BOLD : undefined} selectable={false}>{char}</text>
  })
}

function Wordmark() {
  return (
    <box>
      <For each={logo.left}>
        {(line, index) => (
          <box flexDirection="row" gap={1}>
            <box flexDirection="row">{renderLine(line, CAPTAIN_BLUE, CAPTAIN_SHADOW, false)}</box>
            <box flexDirection="row">{renderLine(logo.right[index()] ?? "", CODE_WHITE, CODE_SHADOW, true)}</box>
          </box>
        )}
      </For>
    </box>
  )
}

// ── session_prompt_right ─────────────────────────────────────────────────────
// Pre-route, the session's nominal model says nothing useful: what is about to
// handle the prompt is the DIRECTOR. Label it honestly.
function DirectorTag(props: { api: TuiPluginApi }) {
  const [director, setDirector] = createSignal<string | null>(null)
  const pull = () =>
    fetch(`${BRAIN}/v1/health`)
      .then((r) => (r.ok ? r.json() : null))
      .then((h: { director?: string } | null) => setDirector(h?.director ?? null))
      .catch(() => setDirector(null))
  pull()
  const timer = setInterval(pull, 15_000)
  onCleanup(() => clearInterval(timer))
  return (
    <Show when={director()}>
      <text fg={CAPTAIN_BLUE} selectable={false}>{`director ${director()}`}</text>
    </Show>
  )
}

async function applyChrome(api: TuiPluginApi, next: Chrome, opts?: { toast?: boolean }) {
  if (next === "demo") {
    if (api.theme.selected !== DEMO_THEME) api.kv.set(KV_THEME_BEFORE, api.theme.selected)
    try {
      if (!api.theme.has(DEMO_THEME)) await api.theme.install(DEMO_THEME_PATH)
      api.theme.set(DEMO_THEME)
    } catch (e) {
      api.ui.toast({ title: "captain chrome", message: `demo theme failed: ${String(e).slice(0, 120)}`, variant: "error", duration: 6000 })
      return
    }
  } else if (api.theme.selected === DEMO_THEME) {
    const restore = String(api.kv.get(KV_THEME_BEFORE, "opencode") ?? "opencode")
    if (restore !== DEMO_THEME && api.theme.has(restore)) api.theme.set(restore)
    else if (api.theme.has("opencode")) api.theme.set("opencode")
  }
  setChrome(next)
  setChromeTick((n) => n + 1)
  api.kv.set(KV_CHROME, next)
  if (opts?.toast === false) return
  api.ui.toast({
    title: "captain chrome",
    message: next === "demo" ? "demo look · live brain data unchanged" : "default chrome restored",
    variant: "info",
    duration: 4000,
  })
}

function registerChromeCommands(api: TuiPluginApi) {
  const pick = () => {
    api.ui.dialog.replace(() => (
      <api.ui.DialogSelect<Chrome>
        title="Captain chrome"
        current={chrome()}
        skipFilter
        options={[
          { title: "default", value: "default", description: "OpenCode theme · ~ cooling" },
          { title: "demo", value: "demo", description: "Website demo colors · ❄ cooling · live data" },
        ]}
        onSelect={(opt) => void applyChrome(api, opt.value)}
      />
    ))
  }
  api.keymap.registerLayer({
    commands: [
      { name: "captain.chrome", title: "Captain chrome…", category: "Captain", namespace: "palette", run: pick },
      { name: "captain.chrome.demo", title: "Captain chrome: demo", category: "Captain", namespace: "palette", run: () => void applyChrome(api, "demo") },
      { name: "captain.chrome.default", title: "Captain chrome: default", category: "Captain", namespace: "palette", run: () => void applyChrome(api, "default") },
    ],
    bindings: [...api.tuiConfig.keybinds.gather("captain.chrome", ["captain.chrome", "captain.chrome.demo", "captain.chrome.default"])],
  })
}

const tui: TuiPlugin = async (api) => {
  // CAPTAIN_UI_TEST_QUIT_MS: exercise the quit path from a pty test.
  const testQuit = Number((globalThis as any).process?.env?.CAPTAIN_UI_TEST_QUIT_MS ?? "0")
  if (testQuit > 0) setTimeout(() => quitTui(api), testQuit)
  // CAPTAIN_UI_SLOTS=sidebar,logo,tag (default all) - lets one slot be run
  // alone to attribute a rendering problem to it; CAPTAIN_UI_SLOTS=none turns
  // the whole plugin off for a launch without touching the config.
  const enabled = new Set(
    // "tag" (a label inside the prompt component) is off by default and should
    // stay off: a renderable in session_prompt_right takes keyboard focus from
    // the text input, so tab, ctrl+x, ctrl+p and ctrl+c all die. Confirmed
    // 2026-09-11 by turning it off: ctrl+c worked again. The sidebar header
    // already names the director.
    ((globalThis as any).process?.env?.CAPTAIN_UI_SLOTS ?? "sidebar,logo").split(",").map((s: string) => s.trim()),
  )
  // CAPTAIN_UI_CHROME=demo|default overrides the persisted chrome profile.
  const initial: Chrome = envChrome() ?? (api.kv.get(KV_CHROME, "default") === "demo" ? "demo" : "default")
  setChrome(initial)
  if (initial === "demo") void applyChrome(api, "demo", { toast: false })
  const slots: Record<string, () => any> = {}
  if (enabled.has("sidebar")) slots.sidebar_content = () => <View api={api} />
  if (enabled.has("logo")) slots.home_logo = () => <Wordmark />
  if (enabled.has("tag")) slots.session_prompt_right = () => <DirectorTag api={api} />
  api.slots.register({ order: 150, slots })
  registerPromptCommands(api)
  registerChromeCommands(api)
  api.keymap.registerLayer({
    commands: [
      { name: "captain.inbox", title: "Inbox: release or drop messages…", category: "Captain", namespace: "palette", run: () => openInboxDialog(api, brainURL("/v1/inbox/held")) },
    ],
    bindings: [...api.tuiConfig.keybinds.gather("captain.inbox", ["captain.inbox"])],
  })
  // The exit screen: stock opencode prints its own wordmark and
  // "opencode -s <id>" after the plugins are gone (see epilogue.ts).
  const proc = (globalThis as any).process
  if (proc?.stdout) hookEpilogue(proc.stdout, resumeCommand(proc.env ?? {}))
}

// ── prompt commands ──────────────────────────────────────────────────────────
//
// Editing or deleting a prompt - queued or already in the transcript - from
// the palette and a leader key. Verified against opencode 1.18.31
// (2026-09-20): the right-click "Message Actions" dialog is a fixed list
// (revert / copy / fork) with no plugin hook; a prompt typed while a turn
// runs is an ordinary user message on the server, shown with a QUEUED badge
// because it sits after the unfinished assistant message; and the
// `session.queued_prompts` keybind has no implementation in the TUI at all -
// the first version of this dispatched it and did nothing visible. What the
// server does offer is a per-message delete and a per-part update, so this
// dialog lists the session's prompts and edits or deletes one in place. A
// queued prompt edited here runs with the new text; a queued prompt deleted
// here never runs; deleting an answered prompt leaves its answer in place
// (stock revert is the one that also drops everything after it).
type PromptRow = { id: string; partID?: string; text: string; queued: boolean; answered: boolean; when: string }

// opencode refuses to delete a message while its session is busy (409
// "Session is busy", 1.18.34) - and a prompt is only queued while the
// session is busy, so Delete on a queued prompt always failed (2026-10-03).
// A queued prompt is blanked to this marker instead, which the brain never
// runs (brain_queue.go deletedPrompt - keep the two in step), and removed
// for real once the session is idle.
const DELETED_PROMPT = "[captain: this queued prompt was deleted]"
const IDLE_RETRY_MS = 5_000
const IDLE_RETRY_FOR_MS = 2 * 60 * 60 * 1000

// openPromptsDialog is the entry both the palette command and the sidebar
// link use. It is a module function, not a closure inside the command
// registration, precisely so the sidebar can open it: stock opencode's
// right-click "Message Actions" is a fixed list (revert / copy / fork) with
// no plugin hook and no slot, in 1.18.31 and 1.18.32 alike - so the only
// place captain can put "edit" and "delete" where a mouse finds them is its
// own sidebar ("I STILL CANNOT EDIT OR REMOVE a prompt", 2026-09-23).
export function openPromptsDialog(api: TuiPluginApi, onlyQueued: boolean, why: string) {
  promptCommands(api).open(onlyQueued, why)
}

function promptCommands(api: TuiPluginApi) {
  const sessionID = () => {
    const cur = api.route.current as { name: string; params?: { sessionID?: string } }
    return cur?.name === "session" ? cur.params?.sessionID : undefined
  }
  const needSession = () => {
    const sid = sessionID()
    if (!sid) api.ui.toast({ title: "captain", message: "open a session first", variant: "warning", duration: 4000 })
    return sid
  }
  const fail = (title: string, e: unknown) =>
    api.ui.toast({ title, message: String((e as any)?.message ?? e).slice(0, 200), variant: "error", duration: 7000 })
  // The SDK answers {data, error, response}; an HTTP failure is an error here.
  const unwrap = (what: string, r: any) => {
    if (r?.error || (r?.response && !r.response.ok)) {
      throw new Error(`${what}: ${r?.response?.status ?? ""} ${JSON.stringify(r?.error ?? "").slice(0, 120)}`)
    }
    return r?.data
  }
  const rows = (sid: string): PromptRow[] => {
    const msgs = api.state.session.messages(sid) as any[]
    const lastDone = msgs.findLastIndex((m) => m.role === "assistant" && m.time?.completed)
    const pending = msgs.findLastIndex((m, i) => i > lastDone && m.role === "assistant" && !m.time?.completed)
    const out: PromptRow[] = []
    msgs.forEach((m, i) => {
      if (m.role !== "user") return
      const parts = api.state.part(m.id) as any[]
      const textPart = parts.find((p) => p.type === "text" && !p.synthetic)
      const text = parts
        .filter((p) => p.type === "text" && !p.synthetic)
        .map((p) => String(p.text ?? ""))
        .join("\n")
        .trim()
      const answered = msgs.slice(i + 1).some((x) => x.role === "assistant")
      const t = m.time?.created ? new Date(m.time.created) : undefined
      if (text === DELETED_PROMPT) return // deleted while queued: gone from the list
      out.push({
        id: m.id,
        partID: textPart?.id,
        text,
        queued: pending !== -1 && i > pending,
        answered,
        when: t ? `${String(t.getHours()).padStart(2, "0")}:${String(t.getMinutes()).padStart(2, "0")}` : "",
      })
    })
    return out.reverse() // latest first: the queued ones, then the answered ones
  }
  const peek = (s: string, n = 72) => s.replace(/\s+/g, " ").slice(0, n) + (s.length > n ? "…" : "")
  const client = api.client as any

  const edit = (sid: string, row: PromptRow) => {
    api.ui.dialog.replace(() => (
      <api.ui.DialogPrompt
        title={row.queued ? "Edit queued prompt" : "Edit prompt"}
        value={row.text}
        placeholder="prompt text"
        onConfirm={async (value) => {
          const text = value.trim()
          if (!text || text === row.text) return
          try {
            if (!row.partID) throw new Error("this prompt has no text part to edit")
            const part = (api.state.part(row.id) as any[]).find((p) => p.id === row.partID)
            unwrap("update part", await client.part.update({ sessionID: sid, messageID: row.id, partID: row.partID, part: { ...part, text } }))
            api.ui.toast({
              title: "prompt edited",
              message: row.queued ? "it runs with the new text" : "text replaced in the transcript",
              variant: "success",
              duration: 5000,
            })
          } catch (e) {
            fail("edit prompt", e)
          }
        }}
        onCancel={() => {}}
      />
    ))
  }
  const remove = (sid: string, row: PromptRow) => {
    api.ui.dialog.replace(() => (
      <api.ui.DialogConfirm
        title={row.queued ? "Delete queued prompt" : "Delete prompt"}
        message={`Delete "${peek(row.text, 80)}"?${row.queued ? " It will not run." : row.answered ? " Its answer stays." : ""}`}
        onConfirm={async () => {
          try {
            const r = await client.session.deleteMessage({ sessionID: sid, messageID: row.id })
            if (row.queued && busy(r)) {
              await blank(sid, row)
              removeWhenIdle(sid, row.id)
              api.ui.toast({ title: "prompt deleted", message: "it will not run · " + peek(row.text, 48), variant: "success", duration: 5000 })
              return
            }
            unwrap("delete message", r)
            api.ui.toast({ title: "prompt deleted", message: peek(row.text, 60), variant: "success", duration: 5000 })
          } catch (e) {
            fail("delete prompt", e)
          }
        }}
        onCancel={() => {}}
      />
    ))
  }
  // busy: the server refused because a turn is running.
  const busy = (r: any) => r?.response?.status === 409 || /busy/i.test(JSON.stringify(r?.error ?? ""))
  // blank writes the marker over every text part of a queued prompt (the
  // first carries it, the rest go empty), so nothing of it reaches a worker.
  const blank = async (sid: string, row: PromptRow) => {
    const texts = (api.state.part(row.id) as any[]).filter((p) => p.type === "text" && !p.synthetic)
    if (texts.length === 0) throw new Error("this prompt has no text part to blank")
    for (const [i, part] of texts.entries()) {
      unwrap("blank queued prompt", await client.part.update({
        sessionID: sid, messageID: row.id, partID: part.id, part: { ...part, text: i === 0 ? DELETED_PROMPT : "" },
      }))
    }
  }
  // removeWhenIdle deletes the blanked message once the session stops being
  // busy, retrying for up to two hours; a 404 means it is already gone.
  const removeWhenIdle = (sid: string, messageID: string) => {
    const until = Date.now() + IDLE_RETRY_FOR_MS
    const timer = setInterval(async () => {
      try {
        const r = await client.session.deleteMessage({ sessionID: sid, messageID })
        if (!busy(r) || Date.now() > until) clearInterval(timer)
      } catch {
        if (Date.now() > until) clearInterval(timer)
      }
    }, IDLE_RETRY_MS)
  }
  const revert = (sid: string, row: PromptRow) => {
    api.ui.dialog.replace(() => (
      <api.ui.DialogConfirm
        title="Revert to this prompt"
        message={`Remove "${peek(row.text, 60)}" and everything after it, undoing file changes? (session.unrevert brings it back)`}
        onConfirm={async () => {
          try {
            unwrap("revert", await client.session.revert({ sessionID: sid, messageID: row.id }))
            api.ui.toast({ title: "reverted", message: "session.unrevert brings it back", variant: "success", duration: 5000 })
          } catch (e) {
            fail("revert", e)
          }
        }}
        onCancel={() => {}}
      />
    ))
  }
  const actions = (sid: string, row: PromptRow) => {
    api.ui.dialog.replace(() => (
      <api.ui.DialogSelect<string>
        title={(row.queued ? "Queued prompt · " : "Prompt · ") + peek(row.text, 48)}
        skipFilter
        options={[
          { title: "Edit", value: "edit", description: row.queued ? "change the text; it runs with the new text" : "replace the text in the transcript", onSelect: () => edit(sid, row) },
          { title: "Delete", value: "delete", description: row.queued ? "remove it; it never runs" : "remove this prompt only; its answer stays", onSelect: () => remove(sid, row) },
          { title: "Revert here", value: "revert", description: "stock revert: this prompt and everything after it, files included", onSelect: () => revert(sid, row) },
        ]}
      />
    ))
  }
  const openPrompts = (onlyQueued: boolean, why: string) => {
    const sid = needSession()
    if (!sid) return
    let list = rows(sid)
    if (onlyQueued) {
      const q = list.filter((r) => r.queued)
      if (q.length === 0) {
        api.ui.toast({ title: why, message: "nothing is queued - showing every prompt of the session", variant: "info", duration: 4000 })
      } else list = q
    }
    if (list.length === 0) {
      api.ui.toast({ title: why, message: "no prompt in this session", variant: "info", duration: 4000 })
      return
    }
    api.ui.dialog.replace(() => (
      <api.ui.DialogSelect<string>
        title={onlyQueued && list.every((r) => r.queued) ? "Queued prompts" : "Prompts"}
        placeholder="filter…"
        options={list.map((r) => ({
          title: (r.queued ? "QUEUED  " : r.answered ? "        " : "        ") + peek(r.text),
          value: r.id,
          description: r.when + (r.queued ? " · waits for the current turn" : r.answered ? " · answered" : " · unanswered"),
          onSelect: () => actions(sid, r),
        }))}
      />
    ))
  }
  const deleteLast = () => {
    const sid = needSession()
    if (!sid) return
    const last = rows(sid)[0]
    if (!last) {
      api.ui.toast({ title: "delete last prompt", message: "no prompt in this session", variant: "info", duration: 4000 })
      return
    }
    remove(sid, last)
  }
  return { open: openPrompts, deleteLast }
}

function registerPromptCommands(api: TuiPluginApi) {
  const { open: openPrompts, deleteLast } = promptCommands(api)
  api.keymap.registerLayer({
    commands: [
      { name: "captain.prompt.manage", title: "Prompts: edit or delete…", category: "Captain", namespace: "palette", run: () => openPrompts(false, "prompts") },
      { name: "captain.prompt.edit_queued", title: "Edit queued prompt", category: "Captain", namespace: "palette", run: () => openPrompts(true, "edit queued") },
      { name: "captain.prompt.delete_queued", title: "Delete queued prompt", category: "Captain", namespace: "palette", run: () => openPrompts(true, "delete queued") },
      { name: "captain.prompt.delete_last", title: "Delete last prompt", category: "Captain", namespace: "palette", run: deleteLast },
    ],
    // Leader keys declared here, not in opencode.json: the config's keybinds
    // table rejects names it does not know, so a plugin's commands can only
    // be bound by the plugin. <leader>p and <leader>d are free in 1.18.31
    // (stock takes a b c e g h l m n q r s t u x y and the digits).
    bindings: [
      { key: "<leader>p", cmd: "captain.prompt.manage", desc: "Prompts: edit or delete" },
      { key: "<leader>d", cmd: "captain.prompt.delete_last", desc: "Delete last prompt" },
      ...api.tuiConfig.keybinds.gather("captain.prompt", ["captain.prompt.manage", "captain.prompt.edit_queued", "captain.prompt.delete_queued", "captain.prompt.delete_last"]),
    ],
  })
}

const plugin: TuiPluginModule = {
  id,
  tui,
}

export default plugin
