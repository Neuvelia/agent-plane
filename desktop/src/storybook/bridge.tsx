import type { OpenResponse, ValidateResponse } from '../editor/types'
import type { ResumeAvailability } from '../resumeModel'
import type { AgentChangeResult, AgentSettings, ApEvent, ApiResponse, ArtifactRead, ExecutionSaveResult, ExecutionSettings, GraphSummary, PendingApproval, RecentGraph, RecordingSettings, RepositoryAddResult, RepositoryEntry, RunArtifact, RunSummary } from '../types'

// In-memory stand-in for the Electron preload bridge (window.tarmind).
// It replays recorded fixtures: no sidecar, no network, no filesystem.

export type StreamEnding = 'open' | 'end' | 'lost'

export interface BridgeRun {
  summary: RunSummary
  graph: GraphSummary
  yaml: string
  events: ApEvent[]
  /** open: stream stays live; end: server's normal end; lost: connection drops. */
  ending: StreamEnding
  /** The run is listed but cannot be read (GET /runs/{id} answers 404), as for a run the store lost. */
  unreadable?: boolean
  /** Recorded events the engine appends after a decision on this run (approval_decided onward); delivered to live subscribers. */
  afterDecision?: ApEvent[]
  /** `artifacts[]` of GET /runs/{id} (F3.5); default none. */
  artifacts?: RunArtifact[]
  /** What readArtifact answers per artifact id; an unlisted id reads as unknown. */
  artifactReads?: Record<string, ArtifactRead>
  /** How POST /runs/{id}/cancel answers (ADR-0079); default 202. */
  cancel?: CancelStory
  /** What the engine says about resuming this run and how POST /runs/{id}/resume answers (F3.3a). */
  resume?: ResumeStory
}

export interface ResumeStory {
  /** The `resume` member of GET /runs/{id} while the run is interrupted; absent: the engine says nothing. */
  availability?: ResumeAvailability
  /** The answers in order; past the last one a resume is accepted. */
  answers?: { status: number; body: unknown }[]
  /** What the engine says of the run once an answer was not an acceptance: it moved on. */
  moved?: { status: string; events?: ApEvent[] }
  /** An accepted resume that ends as interrupted again, with this reason. */
  stopsAgain?: string
  /** run_resumed onward, part of the log once a resume is accepted; the stream then stays open. */
  after?: ApEvent[]
}

/** A cancel in a story: the engine's answer and the recorded events that follow it on the live stream. */
export interface CancelStory {
  /** Never answers: the "sending" state. */
  hang?: boolean
  status?: number
  body?: unknown
  /** cancel_requested onward, delivered to live subscribers after the answer. */
  after?: ApEvent[]
}

/** What the graph document API answers in a story (ADR-0021). Responses are recorded from the real API. */
export interface GraphStory {
  /** The graph openGraph() chooses; its recorded open response. */
  opened?: OpenResponse
  /** Answers a validation of typed text. */
  validate?: (text: string) => ValidateResponse
  /** The recorded answer of POST /graphs/permissions for a grant; without it the engine has no such route (404). */
  permissions?: (grant: string) => unknown
  /** Answers an operation batch with a recorded response; undefined means "the engine could not be reached". */
  edit?: (ops: { op: string }[], text: string) => { status: number; body: unknown } | undefined
  /** Validation of typed text never answers (the "validating" state). */
  validateHang?: boolean
  /** Validation of typed text cannot reach the engine. */
  validateFails?: boolean
  /**
   * How starting a run from the grant ends. Default: ok. `concurrencyAboveLimit` is the engine's typed 422 (ADR-0064);
   * the others are the Agent start refusals of ADR-0060 decision 4 (F2.14), with the engine's message texts.
   */
  run?: 'ok' | 'error' | 'concurrencyAboveLimit' | keyof typeof AGENT_REFUSALS
  /** How a save ends. Default: ok. */
  save?: 'ok' | 'conflict' | 'gone' | 'exists' | 'error'
  /** Makes openGraph() fail with this message. */
  openError?: string
  recent?: RecentGraph[]
}

export interface BridgeData {
  graph?: GraphStory
  runs: BridgeRun[]
  approvals?: PendingApproval[]
  /** After the first answer to GET /approvals, the list becomes this one (a new approval arriving). */
  laterApprovals?: PendingApproval[]
  validate?: { status: string; diagnostics: unknown[]; node_info?: unknown }
  /** File name the "Choose…" dialog picks on New run (answered as a grant). */
  pickedGraph?: string | null
  /** Every request rejects, as when the sidecar is not running. */
  unreachable?: boolean
  /** Every request stays pending forever: the loading state. */
  hang?: boolean
  /** Makes every approval decision fail with this HTTP status and message. */
  decisionFailure?: { status: number; message: string }
  /** The "Record run values" preference and engine session. Default: off. */
  recording?: RecordingSettings
  /** Reading the recording preference fails as when the main process cannot answer. */
  recordingLoadFails?: boolean
  /** Saving the recording preference fails as when user data cannot be written. */
  recordingSaveFails?: boolean
  /** The system browser cannot be opened for a billing page (F3.10b). */
  billingFails?: boolean
  /** Saving the recording preference rejects, as when the main process does not answer. */
  recordingSaveThrows?: boolean
  /** F2.11 capability routes: the report both routes answer, an HTTP failure, or a check that never answers. */
  capabilities?: { report?: unknown; status?: number; checkHangs?: boolean; getHangs?: boolean }
  /** F2.13 repository list: the stored entries, the one-time "reset" notice, what the folder dialog answers and what "Check again" returns. */
  repositories?: { items?: RepositoryEntry[]; notice?: 'reset'; add?: RepositoryAddResult; recheck?: RepositoryEntry[] }
  /** F2.14 Settings, Agents: main's view and what every change answers (default: the dialog is cancelled). Restart answers ok with the view. */
  agents?: { settings?: AgentSettings; change?: AgentChangeResult; reportAfterConnect?: unknown }
  /**
   * F2.5i Settings, Execution: main's view, what a save answers (default: restarted with the value
   * applied) and whether reading the view fails. Restart engine answers ok and clears `pending`.
   */
  execution?: { settings?: ExecutionSettings; save?: ExecutionSaveResult; loadFails?: boolean }
}

const noAgents: AgentSettings = { catalogue: 'ok', ignored: false, pending: false, adapters: [] }
const noExecution: ExecutionSettings = { saved: null, file: 'none', cores: 4, used: null, clamped: false, pending: false }

// The bodies `tarmind serve` answers for a refused Agent start (cmd/tarmind/agentchecks.go, workspacecheck.go).
const AGENT_REFUSALS = {
  notRedacted: { error: { code: 'agent_environment_not_redacted', message: "agent environment_refs deliver ANTHROPIC_API_KEY without redaction; add the name to the adapter's extra environment names in Settings, Agents, or start serve with --redact-env NAME, then restart the engine (ADR-0058)" } },
  workspaceNotRegistered: { error: { code: 'workspace_not_registered', message: "an Agent node's workspace is not a registered repository; add the folder in Settings, Repositories, or choose a listed repository on New run" }, nodes: ['fix'] },
  adapterNotRegistered: { error: { code: 'adapter_not_registered', message: 'adapter claude is not registered: the engine was started without --claude-bin; in the desktop, choose the Claude Code CLI in Settings, Agents' }, nodes: ['fix'] },
  adapterUnavailable: { error: { code: 'adapter_unavailable', message: 'Claude Code is not available (missing, not_executable): check that the Claude Code CLI named by --claude-bin is installed and runs' }, nodes: ['fix'] },
}

export function createBridge(input: BridgeData): Window['tarmind'] {
  // A decision or a saved setting changes this copy, never the story's own parameters, so a story
  // looks the same each time it is rendered. Functions in `graph` are shared, data is copied.
  const data: BridgeData = {
    ...input,
    runs: input.runs.map((r) => ({ ...r, events: [...r.events] })),
    approvals: input.approvals && [...input.approvals],
    recording: input.recording && structuredClone(input.recording),
    execution: input.execution && structuredClone(input.execution),
  }
  let approvalReads = 0
  const repos: { items: RepositoryEntry[]; notice: 'reset' | null } = { items: structuredClone(input.repositories?.items ?? []), notice: input.repositories?.notice ?? null }
  // Live subscribers per run, so a decision can append the recorded events that follow it.
  const listeners = new Map<string, Set<(e: ApEvent) => void>>()
  const decided = (runId: string, nodeRunId: string) => {
    data.approvals = (data.approvals ?? []).filter((a) => a.node_run_id !== nodeRunId)
    const r = data.runs.find((x) => x.summary.run_id === runId)
    if (!r?.afterDecision) return
    const events = r.afterDecision
    r.events = [...r.events, ...events]
    r.afterDecision = undefined
    queueMicrotask(() => listeners.get(runId)?.forEach((on) => events.forEach(on)))
  }
  const respond = <T,>(status: number, body: T): ApiResponse<T> => ({ status, body })
  // The engine's answer to a cancel; the run's own events then say what happened (ADR-0079).
  const cancelled = (runId: string): Promise<ApiResponse<unknown>> => {
    const r = data.runs.find((x) => x.summary.run_id === runId)
    const story = r?.cancel ?? {}
    if (story.hang) return new Promise(() => undefined)
    if (!r) return Promise.resolve(respond(404, { error: { code: 'not_found', message: 'run not found' } }))
    const events = story.after ?? []
    r.cancel = { ...story, after: [] }
    r.events = [...r.events, ...events]
    queueMicrotask(() => listeners.get(runId)?.forEach((on) => events.forEach(on)))
    return Promise.resolve(respond(story.status ?? 202, story.body ?? { cancel: { run_id: runId, reason: 'user_cancel', already_requested: false } }))
  }
  // The engine's answer to a resume (F3.3a): once accepted the run is running and its log goes on.
  const resumed = (runId: string): ApiResponse<unknown> => {
    const r = data.runs.find((x) => x.summary.run_id === runId)
    if (!r) return respond(404, { error: { code: 'not_found', message: 'unknown run' } })
    const answer = r.resume?.answers?.shift()
    if (answer && answer.status !== 202) {
      const moved = r.resume?.moved
      if (moved) {
        r.summary = { ...r.summary, status: moved.status }
        r.events = [...r.events, ...(moved.events ?? [])]
        r.ending = moved.status === 'running' ? 'open' : 'end'
      }
      return respond(answer.status, answer.body)
    }
    r.events = [...r.events, ...(r.resume?.after ?? [])]
    const again = r.resume?.stopsAgain
    r.summary = { ...r.summary, status: again === undefined ? 'running' : 'interrupted', error: again }
    r.ending = again === undefined ? 'open' : 'end'
    return respond(202, answer?.body ?? { run_id: runId, warnings: [] })
  }
  return {
    appVersion: '0.0.0-story',
    request: async <T,>(method: 'GET' | 'POST' | 'PUT', path: string, body?: unknown): Promise<ApiResponse<T>> => {
      if (data.hang) return new Promise<ApiResponse<T>>(() => undefined)
      if (data.unreachable) throw new Error('the tarmind sidecar is not running')
      const caps = data.capabilities
      if (caps && ((method === 'GET' && path === '/capabilities') || (method === 'POST' && path === '/capabilities/check'))) {
        if ((method === 'GET' && caps.getHangs) || (method === 'POST' && caps.checkHangs)) return new Promise<ApiResponse<T>>(() => undefined)
        if (caps.status && caps.status !== 200) return respond(caps.status, { error: { code: 'capabilities_unavailable', message: 'capability detection did not finish' } }) as ApiResponse<T>
        return respond(200, structuredClone(caps.report)) as ApiResponse<T>
      }
      const run = /^\/runs\/([^/]+)$/.exec(path)
      const g = data.graph
      if (method === 'POST' && path === '/graphs/open' && g?.opened) return respond(200, g.opened) as ApiResponse<T>
      if (method === 'POST' && path === '/graphs/validate' && body && typeof (body as { text?: unknown }).text === 'string' && g) {
        const text = (body as { text: string }).text
        if (g.validateHang) return new Promise<ApiResponse<T>>(() => undefined)
        if (g.validateFails) throw new Error('the tarmind sidecar is not running')
        return respond(200, g.validate ? g.validate(text) : { status: 'valid', diagnostics: [] }) as ApiResponse<T>
      }
      if (method === 'POST' && path === '/graphs/permissions' && g?.permissions) return respond(200, g.permissions((body as { grant: string }).grant)) as ApiResponse<T>
      if (method === 'POST' && path === '/graphs/edit' && g) {
        const b = body as { ops?: { op: string }[]; text?: string }
        const answer = g.edit?.(b.ops ?? [], b.text ?? '')
        if (!answer) throw new Error('the engine could not be reached')
        return respond(answer.status, answer.body) as ApiResponse<T>
      }
      if (method === 'POST' && path === '/runs' && g) {
        if (g.run === 'error') return respond(422, { error: { code: 'invalid_graph', message: 'the graph file is not valid' }, diagnostics: [{ severity: 'error', code: 'E_NODE_CONFIG_INVALID', message: 'shell node "work": config.command must not be empty' }] }) as ApiResponse<T>
        if (g.run === 'concurrencyAboveLimit') return respond(422, { error: { code: 'max_concurrency_above_limit', message: 'max_concurrency must be at most 1 (serve --max-concurrency)' } }) as ApiResponse<T>
        if (g.run && g.run in AGENT_REFUSALS) return respond(422, AGENT_REFUSALS[g.run as keyof typeof AGENT_REFUSALS]) as ApiResponse<T>
        return respond(202, { run_id: 'story-run' }) as ApiResponse<T>
      }
      if (method === 'POST' && path === '/graphs/stat' && g?.opened) return respond(200, { exists: true, hash: g.opened.hash, size: g.opened.text.length }) as ApiResponse<T>
      if (method === 'PUT' && path === '/graphs/save' && g) {
        const how = g.save ?? 'ok'
        if (how === 'ok') return respond(200, { hash: `saved-${Math.abs((body as { text?: string })?.text?.length ?? 0)}` }) as ApiResponse<T>
        if (how === 'conflict') return respond(409, { error: { code: 'conflict', message: 'the file changed on disk since you last saw it' }, current_hash: 'on-disk-hash' }) as ApiResponse<T>
        if (how === 'error') return respond(500, { error: { code: 'write_failed', message: 'the file could not be written; the previous version is unchanged' } }) as ApiResponse<T>
        return respond(409, { error: { code: how, message: how } }) as ApiResponse<T>
      }
      if (method === 'GET' && path === '/runs') return respond(200, { runs: data.runs.map((r) => r.summary) }) as ApiResponse<T>
      if (method === 'GET' && run) {
        const r = data.runs.find((x) => x.summary.run_id === decodeURIComponent(run[1]!))
        return (r && !r.unreadable ? respond(200, { run: r.summary, graph: r.yaml, graph_summary: r.graph, artifacts: r.artifacts ?? [], ...(r.summary.status === 'interrupted' && r.resume?.availability ? { resume: r.resume.availability } : {}) }) : respond(404, null)) as ApiResponse<T>
      }
      if (method === 'GET' && path === '/approvals') {
        approvalReads += 1
        if (approvalReads > 1 && data.laterApprovals) {
          data.approvals = data.laterApprovals
          data.laterApprovals = undefined
        }
        return respond(200, { approvals: data.approvals ?? [] }) as ApiResponse<T>
      }
      if (method === 'POST' && path === '/graphs/validate') return respond(200, data.validate ?? { status: 'valid', diagnostics: [] }) as ApiResponse<T>
      if (method === 'POST' && path === '/runs') return respond(202, { run_id: data.runs[0]?.summary.run_id ?? 'story' }) as ApiResponse<T>
      const resume = /^\/runs\/([^/]+)\/resume$/.exec(path)
      if (method === 'POST' && resume) return resumed(decodeURIComponent(resume[1]!)) as ApiResponse<T>
      const cancel = /^\/runs\/([^/]+)\/cancel$/.exec(path)
      if (method === 'POST' && cancel) return cancelled(decodeURIComponent(cancel[1]!)) as Promise<ApiResponse<T>>
      if (method === 'POST' && path.startsWith('/runs/') && data.decisionFailure) return respond(data.decisionFailure.status, { error: { message: data.decisionFailure.message } }) as ApiResponse<T>
      const decision = /^\/runs\/([^/]+)\/decisions\/([^/]+)$/.exec(path)
      if (method === 'POST' && decision) {
        decided(decodeURIComponent(decision[1]!), decodeURIComponent(decision[2]!))
        return respond(200, {}) as ApiResponse<T>
      }
      if (method === 'POST' && path.startsWith('/runs/')) return respond(200, {}) as ApiResponse<T>
      return respond(404, null) as ApiResponse<T>
    },
    subscribe: (runId, onEvent, onEnd) => {
      let alive = true
      const r = data.runs.find((x) => x.summary.run_id === runId)
      const live = (e: ApEvent) => alive && onEvent(e)
      queueMicrotask(() => {
        if (!alive || !r) return
        for (const e of r.events) onEvent(e)
        if (r.ending === 'end') onEnd('end')
        else if (r.ending === 'lost') onEnd('eof')
        else listeners.set(runId, (listeners.get(runId) ?? new Set()).add(live))
      })
      return () => {
        alive = false
        listeners.get(runId)?.delete(live)
      }
    },
    openGraph: async () => {
      const g = data.graph
      if (g?.openError) return { ok: false, code: 'not_found', message: g.openError }
      if (g?.opened) return { ok: true, grant: 'story-grant', label: g.opened.label, exists: true }
      return data.pickedGraph ? { ok: true, grant: 'story-picked', label: data.pickedGraph, exists: true } : { canceled: true }
    },
    newGraph: async () => (data.graph ? { ok: true, grant: 'story-new', label: 'new-graph.yaml', exists: false } : { canceled: true }),
    recentGraphs: async () => data.graph?.recent ?? [],
    openRecentGraph: async () => (data.graph?.opened ? { ok: true, grant: 'story-grant', label: data.graph.opened.label, exists: true } : { ok: false, code: 'not_found', message: 'that graph is no longer in the list' }),
    touchRecent: async () => true,
    closeGraph: async () => true,
    onGraphsLost: () => () => undefined,
    setUnsaved: () => undefined,
    onSaveBeforeLeave: () => () => undefined,
    // Repository list (F2.13): a copy of the story's entries; add and remove change it, never the story's parameters.
    repositories: async () => ({ items: structuredClone(repos.items), notice: repos.notice }),
    addRepository: async () => {
      const result = data.repositories?.add ?? { ok: false, reason: 'cancelled' }
      if (result.ok && !repos.items.some((e) => e.id === result.entry.id)) repos.items.push(structuredClone(result.entry))
      if (result.ok) repos.notice = null
      return structuredClone(result)
    },
    removeRepository: async (id) => {
      const before = repos.items.length
      repos.items = repos.items.filter((e) => e.id !== id)
      return repos.items.length < before ? { ok: true } : { ok: false, reason: 'not_found' }
    },
    recheckRepositories: async () => {
      if (data.repositories?.recheck) repos.items = structuredClone(data.repositories.recheck)
      return { items: structuredClone(repos.items), notice: repos.notice }
    },
    recordingSettings: async () => {
      if (data.recordingLoadFails) throw new Error('the recording preference could not be read')
      return structuredClone(data.recording ?? { enabled: false, redactEnv: [], diffs: false, shellLogs: false, resumable: false, active: false, diffsActive: false, shellLogsActive: false, resumableActive: false, resumableSupported: true, missing: [] })
    },
    // Settings, Agents (F2.14): the story's view; every change answers the story's result. No path, no value.
    agentSettings: async () => structuredClone(data.agents?.settings ?? noAgents),
    chooseAgentBinary: async () => structuredClone(data.agents?.change ?? { ok: false, reason: 'cancelled' }),
    connectFoundAgent: async () => {
      const result = data.agents?.change
      if (result?.ok) {
        data.agents = { ...data.agents, settings: result.settings }
        if (result.applied === 'restarted' && data.agents.reportAfterConnect) {
          data.capabilities = { report: data.agents.reportAfterConnect }
        }
      }
      return structuredClone(result ?? { ok: false, reason: 'cancelled' })
    },
    clearAgentBinary: async () => structuredClone(data.agents?.change ?? { ok: false, reason: 'cancelled' }),
    setAgentModel: async () => structuredClone(data.agents?.change ?? { ok: false, reason: 'cancelled' }),
    setAgentExtraNames: async () => structuredClone(data.agents?.change ?? { ok: false, reason: 'cancelled' }),
    engineState: async () => 'running' as const,
    onEngineState: () => () => undefined,
    onFullScreen: () => () => undefined,
    restartEngine: async () => {
      if (data.execution?.settings) data.execution.settings = { ...data.execution.settings, used: data.execution.settings.saved, pending: false }
      return { ok: true, settings: structuredClone({ ...(data.agents?.settings ?? noAgents), pending: false }) }
    },
    // Settings, Execution (F2.5i): a number only; the story's answer, else the value applied at once.
    executionSettings: async () => {
      if (data.execution?.loadFails) throw new Error('the execution settings could not be read')
      return structuredClone(data.execution?.settings ?? noExecution)
    },
    setMaxConcurrency: async (value) => {
      const answer = data.execution?.save
      if (answer) return structuredClone(answer)
      const settings: ExecutionSettings = { ...(data.execution?.settings ?? noExecution), saved: value, file: 'ok', used: value, clamped: false, pending: false }
      data.execution = { ...data.execution, settings }
      return { ok: true, applied: 'restarted', settings: structuredClone(settings) }
    },
    setRecordingSettings: async (s) => {
      if (data.recordingSaveThrows) throw new Error('the main process did not answer')
      if (data.recordingSaveFails) return { ok: false, code: 'save_failed' }
      const bad = s.redactEnv.find((n) => !/^[A-Za-z_][A-Za-z0-9_]*$/.test(n))
      if (bad !== undefined) return { ok: false, code: 'invalid', name: bad }
      const current = data.recording ?? { enabled: false, redactEnv: [], diffs: false, shellLogs: false, resumable: false, active: false, diffsActive: false, shellLogsActive: false, resumableActive: false, resumableSupported: true, missing: [] }
      data.recording = { ...current, enabled: s.enabled, redactEnv: [...s.redactEnv], diffs: s.diffs, shellLogs: s.shellLogs, resumable: s.resumable }
      return { ok: true, settings: structuredClone(data.recording) }
    },
    openBillingPage: async () => !data.billingFails,
    exportRun: async (runId, format) => ({ ok: true, name: `run-${runId}.${format}` }),
    readArtifact: async (runId, artifactId) => {
      const r = data.runs.find((x) => x.summary.run_id === runId)
      return structuredClone(r?.artifactReads?.[artifactId] ?? { state: 'unknown', status: 404 })
    },
  }
}
