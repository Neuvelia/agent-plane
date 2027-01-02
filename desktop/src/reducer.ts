import { attemptInput, checkView, decode, num, str } from './eventPayloads'
import { applyActivity, emptyActivity, NORMALIZED_PROGRESS, progressOmitted, type Activity, type ProgressOmitted } from './activity'
import { readAttemptTier, type AttemptTierView } from './attemptTier'
import { readBaselineCheck, type BaselineCheckView } from './baselineCheck'
import { readBlastRadius, type BlastRadiusView } from './blastRadius'
import { readUsage, type CallUsage } from './usage'
import type { MessageKey } from './i18n'
import { unfinishedSearch } from './secretSearch'
import type { ApEvent } from './types'

// All run state shown by the UI is a pure function of the event stream. No
// component keeps node status of its own, and nothing here uses timers: a
// stored run and a live run reduce to the same state (F2.5).

export type NodeStatus =
  | 'pending'
  | 'ready'
  | 'running'
  | 'retrying'
  | 'waiting_human'
  | 'succeeded'
  | 'failed'
  | 'skipped'
  | 'cancelled'
  /** Derived for a node that started and never finished in a run that was interrupted (F3.2). Never in an event. */
  | 'interrupted'

export type RunStatus = 'running' | 'succeeded' | 'failed' | 'cancelled' | 'interrupted'

export interface Evidence {
  kind: string
  source: string
  path?: string
  exitCode?: number
  stdout?: string
  stderr?: string
  omitted?: number
  /** Typed reference to evidence held elsewhere, e.g. a diff that is `unavailable`. */
  reference?: EvidenceReference
}

export interface EvidenceReference {
  kind: string
  state: string
  reason?: string
}

/** The authored policy and Git observation of a changed_files_scope check, as the engine recorded them. */
export interface ChangedFilesScopeView {
  mode: string
  allowedPaths: string[]
  /** The engine withheld the allowed paths (they named a secret); they are not shown. */
  scopeRedacted: boolean
  observedCount: number
}

export interface CheckView {
  checkId: string
  kind: string
  verdict: string
  reason: string
  evidence: Evidence[]
  durationMs: number
  /** Machine names of the inputs the check read (scope.checked_inputs). */
  checkedInputs: string[]
  changedFilesScope?: ChangedFilesScopeView
}

/** What attempt_input says about the input of one attempt (F2.7 FR15). Never the task itself. */
export interface AttemptInputView {
  /** Hash of the task; equality says the task was the same, nothing about its content. */
  taskFingerprint: string
  intendedScope: string[]
  scopePresent: boolean
  scopeOmitted: boolean
  contextRefsPresent: boolean
  environmentRefsPresent: boolean
  referencesOmitted: boolean
}

/** Adapter that executed an Agent node, from node_evidence. */
export interface AdapterView {
  id: string
  version: string
}

export interface Attempt {
  id: string
  number: number
  max: number
  outcome?: string
  check?: CheckView
  log: string
  /** Event timestamps (ISO) of attempt_started / attempt_finished. */
  startedAt?: string
  finishedAt?: string
  /**
   * The attempt's own time: attempt_finished.duration_ms (event schema 26, ADR-0093), which can
   * be 0. An older log falls back to the timestamps, which include the wait for the batch.
   * Undefined while unfinished, and when a later process closed an attempt without recording it.
   */
  durationMs?: number
  /** The node run of attempt_started. A resumed node starts a new one, and attempt numbers begin again. */
  nodeRunId?: string
  /**
   * Derived, never in an event: a run_resumed (F3.3) did not continue this node run. An attempt
   * without an outcome then never ends: it is interrupted, not running.
   */
  nodeRunLost?: boolean
  /**
   * Sorted Git-observed paths from this attempt's node_evidence. Undefined means
   * not observed (no evidence event), which is different from an empty list.
   */
  changedFiles?: string[]
  /** Feedback linkage from attempt_input: the attempt and check whose result this attempt received. */
  previousAttemptId?: string
  previousCheckId?: string
  /** Summary of the attempt's input; undefined when no attempt_input was recorded. */
  input?: AttemptInputView
  /**
   * What this attempt changed, from its attempt_diff events (schema 12, ADR-0026). Undefined means
   * not recorded: recording was off, the stream predates schema 12, or the node is not a loop Agent.
   */
  diff?: AttemptDiffView
  /** Tier, adapter and escalation reason from attempt_started (F1.6b, schema 22); undefined: the loop has no tiers or the stream is older. */
  tier?: AttemptTierView
  /** What the attempt's usage_recorded event states (ADR-0107); undefined: nothing was recorded. */
  usage?: CallUsage
}

/** One changed file of an attempt. Without `patch`, `omittedReason` says why (binary, too_large, ignored, budget, unreadable). */
export interface DiffFileView {
  path: string
  change: string
  binary: boolean
  /** Configured secrets were masked before diffing, so a secret-to-secret edit can show no line change. */
  redacted: boolean
  truncated: boolean
  addedLines: number
  deletedLines: number
  patch?: string
  omittedReason?: string
}

/** The attempt summary event: totals, files beyond the listed ones, and a capture diagnostic. */
export interface DiffSummaryView {
  files: number
  omittedFiles: number
  addedLines: number
  deletedLines: number
  /** Set when capture was incomplete (E_DIFF_*); the listed files may then be partial. */
  diagnosticCode?: string
}

export interface AttemptDiffView {
  files: DiffFileView[]
  /** Absent until the summary event arrives (it is emitted last), or if the stream ended before it. */
  summary?: DiffSummaryView
  /** Listed files the view did not keep because it already held MAX_DIFF_FILES. */
  droppedFiles?: number
}

export interface ApprovalView {
  prompt: string
  context: { name: string; value: string; truncated?: boolean }[]
  /** The level the engine recorded on approval_requested (F3.9d, schema 20); undefined: not computed. Never derived here. */
  blastRadius?: BlastRadiusView
  decision?: string
  comment?: string
}

export interface NodeView {
  id: string
  nodeRunId?: string
  status: NodeStatus
  attempts: Attempt[]
  /** Every node run that started, in order, with the usage recorded outside a loop. */
  nodeRuns?: { id: string; usage?: CallUsage }[]
  /** The check of a standalone Gate node: its gate_check carries no attempt ID, so it has no Attempt. */
  check?: CheckView
  /** The loop's check before attempt 1 (baseline_check, F1.4c); it is no attempt. Undefined: no baseline, or an older stream. */
  baseline?: BaselineCheckView
  log: string
  /** Characters of the node log dropped from its head by the MAX_LOG_CHARS bound (F2.7 FR16). */
  logDroppedChars?: number
  /** Normalized agent and tool activity (F2.7 FR8); undefined until the first such event. */
  activity?: Activity
  /** Adapter ID and version from the node's node_evidence. */
  adapter?: AdapterView
  approval?: ApprovalView
  failureKind?: string
  /** Sorted Git-observed paths of a non-loop node: its node_evidence carries no attempt ID. Undefined: not observed. */
  changedFiles?: string[]
  /** Sequence of the newest run_resumed that did not continue this node's run: what it left unfinished before that stays so. */
  lostAtSequence?: number
  /** The ignored cancel reason of an abandoned executor (executor_abandoned, ADR-0044): it may still be running. */
  abandoned?: string
  diagnosticCodes: string[]
  durationMs?: number
  startedSeq?: number
  finishedSeq?: number
  /** Event timestamps (ISO) of node_started / node_finished, for the timeline. */
  startedAt?: string
  finishedAt?: string
  /** Event timestamp (ISO) of node_ready: when the scheduler could first start the node (F2.6 FR1). */
  readyAt?: string
  /** Event timestamps (ISO) of approval_requested / approval_decided of a human node. */
  approvalRequestedAt?: string
  approvalDecidedAt?: string
}

/** Which EventLog filter an event belongs to. Decided here, once, from the event itself. */
export type EventKind = 'failed' | 'retried' | 'human'

export interface EventSummary {
  sequence: number
  timestamp: string
  type: string
  node?: string
  detail?: string
  /** A sentence to show in place of `detail`. */
  detailKey?: MessageKey
  kind?: EventKind
}

/** The EventLog never needs more than this many rows, so the view keeps no more. */
export const MAX_EVENT_ROWS = 200

export interface RunView {
  runId?: string
  graphId?: string
  /** Semantic version of the graph the run executed, from the events' graph_version (F2.6 FR1). */
  graphVersion?: string
  status: RunStatus
  nodeCount: number
  nodes: Record<string, NodeView>
  order: string[]
  lastSequence: number
  eventCount: number
  startedAt?: string
  finishedAt?: string
  /** Timestamp of the newest applied event: "now" for a run that is still going. */
  lastEventAt?: string
  /** The newest MAX_EVENT_ROWS events, oldest first. log_chunk (Log view), value_recorded (edge values) and attempt_diff (diff view) are excluded. */
  tail: EventSummary[]
  failureKind?: string
  /** Event schema version of the newest event (event_schema_version). */
  schemaVersion?: number
  /** Event schema version of run_started; undefined until it arrives. */
  startedSchema?: number
  /** run_started.max_concurrency as received (schema 19, ADR-0064); read it through `recordedConcurrency` in concurrency.ts. */
  maxConcurrency?: number
  /** The engine's progress_omitted marker: part of the run's progress was not recorded. */
  progressOmitted?: ProgressOmitted
  /** The first run-scoped cancel_requested (F3.4, ADR-0028/0079): the run is being stopped until run_finished. */
  cancelRequested?: CancelRequestView
  /** run_finished.reason as recorded (F3.4), e.g. user_cancel for a cancelled run. */
  finishReason?: string
}

/** A run-scoped stop request as cancel_requested recorded it: closed-enum reason and source. */
export interface CancelRequestView {
  reason: string
  source: string
}

export const MAX_LOG_CHARS = 64 * 1024

export function initialRun(): RunView {
  return { status: 'running', nodeCount: 0, nodes: {}, order: [], lastSequence: 0, eventCount: 0, tail: [] }
}

function node(state: RunView, id: string): NodeView {
  let n = state.nodes[id]
  if (!n) {
    n = { id, status: 'pending', attempts: [], log: '', diagnosticCodes: [] }
    state.nodes[id] = n
    state.order.push(id)
  }
  return n
}

function bounded(text: string): string {
  return text.length <= MAX_LOG_CHARS ? text : text.slice(text.length - MAX_LOG_CHARS)
}

function appendLog(n: NodeView, text: string): void {
  const joined = n.log + text
  if (joined.length > MAX_LOG_CHARS) n.logDroppedChars = (n.logDroppedChars ?? 0) + joined.length - MAX_LOG_CHARS
  n.log = bounded(joined)
}

// The engine lists at most 256 files per attempt (ADR-0026 Q3); the view never keeps more.
export const MAX_DIFF_FILES = 256

function diffEntry(a: Attempt, p: Record<string, unknown>): void {
  const diff = (a.diff ??= { files: [] })
  if (str(p.path) === '') {
    diff.summary = {
      files: num(p.files),
      omittedFiles: num(p.omitted_files),
      addedLines: num(p.added_lines),
      deletedLines: num(p.deleted_lines),
      diagnosticCode: str(p.diagnostic_code) || undefined,
    }
    return
  }
  if (diff.files.length >= MAX_DIFF_FILES) {
    diff.droppedFiles = (diff.droppedFiles ?? 0) + 1
    return
  }
  diff.files.push({
    path: str(p.path),
    change: str(p.change),
    binary: p.binary === true,
    redacted: p.redacted === true,
    truncated: p.truncated === true,
    addedLines: num(p.added_lines),
    deletedLines: num(p.deleted_lines),
    patch: str(p.patch) || undefined,
    omittedReason: str(p.omitted_reason) || undefined,
  })
}

function attemptFor(n: NodeView, attemptId: string | undefined): Attempt | undefined {
  if (attemptId) {
    const found = n.attempts.find((a) => a.id === attemptId)
    if (found) return found
  }
  return n.attempts[n.attempts.length - 1]
}

// A run_resumed (F3.3) is a new process. Only a waiting node continues its node run; every other
// unfinished node run ended with the old process. A finishing resume may still close it
// (attempt_finished, node_finished), and a retry starts a new node run.
function loseNodeRuns(state: RunView, waiting: unknown, sequence: number): void {
  const continued = new Set(Array.isArray(waiting) ? waiting : [])
  for (const n of Object.values(state.nodes)) {
    if (continued.has(n.id) || (n.status !== 'running' && n.status !== 'waiting_human')) continue
    n.status = 'interrupted'
    n.lostAtSequence = sequence
    for (const a of n.attempts) a.nodeRunLost = true
  }
}

function attemptDuration(a: Attempt, recorded: unknown): number | undefined {
  if (typeof recorded === 'number') return recorded
  // A node run that a resume did not continue was closed by another process.
  if (a.nodeRunLost || !a.startedAt || !a.finishedAt) return undefined
  return Math.max(0, Date.parse(a.finishedAt) - Date.parse(a.startedAt))
}

// reduce returns a new state; it never mutates its input. An event whose
// sequence is not newer than the last applied one is ignored, which makes
// replay-then-follow (and reconnects) idempotent.
export function reduce(previous: RunView, event: ApEvent): RunView {
  if (event.sequence <= previous.lastSequence) return previous
  return apply(structuredClone(previous), event)
}

// apply folds one event into `state` in place and returns it. Callers own
// `state` (a fresh clone); only reduce and reduceAll call it.
function apply(state: RunView, event: ApEvent): RunView {
  state.lastSequence = event.sequence
  state.eventCount += 1
  state.runId = event.run_id
  state.graphId = event.graph_id
  state.graphVersion = event.graph_version || state.graphVersion
  state.lastEventAt = event.timestamp
  if (typeof event.event_schema_version === 'number') state.schemaVersion = event.event_schema_version
  const p = event.payload
  const id = event.node_id

  switch (event.type) {
    case 'run_started':
      state.nodeCount = num(p.node_count)
      state.startedAt = event.timestamp
      state.startedSchema = event.event_schema_version
      if (typeof p.max_concurrency === 'number') state.maxConcurrency = p.max_concurrency
      break
    case 'run_finished':
      state.status = (str(p.status) as RunStatus) || 'failed'
      state.finishedAt = event.timestamp
      if (p.failure_kind) state.failureKind = str(p.failure_kind)
      if (p.reason) state.finishReason = str(p.reason)
      break
    case 'run_resumed':
      loseNodeRuns(state, p.waiting, event.sequence)
      break
    case 'cancel_requested':
      // The first run-scoped request wins (F3.4 precedence); a node-scoped one stops only its node.
      if (p.scope === 'run' && !state.cancelRequested) state.cancelRequested = { reason: str(p.reason), source: str(p.source) }
      break
    case 'node_ready':
      if (id) {
        const n = node(state, id)
        n.status = 'ready'
        n.readyAt = event.timestamp
      }
      break
    case 'node_started':
      if (id) {
        const n = node(state, id)
        n.status = 'running'
        n.nodeRunId = event.node_run_id
        n.startedSeq = event.sequence
        n.startedAt = event.timestamp
        const runId = event.node_run_id ?? ''
        n.nodeRuns = [...(n.nodeRuns ?? []), { id: runId }]
      }
      break
    case 'node_finished':
    case 'node_terminated':
      if (id) {
        const n = node(state, id)
        n.status = (str(p.status) as NodeStatus) || 'failed'
        n.nodeRunId = event.node_run_id
        n.finishedSeq = event.sequence
        n.finishedAt = event.timestamp
        n.failureKind = p.failure_kind ? str(p.failure_kind) : undefined
        n.diagnosticCodes = Array.isArray(p.diagnostic_codes) ? (p.diagnostic_codes as string[]) : []
        if (typeof p.duration_ms === 'number') n.durationMs = p.duration_ms
      }
      break
    case 'baseline_check':
      if (id) node(state, id).baseline = readBaselineCheck(p)
      break
    case 'attempt_started':
      if (id && event.attempt_id) {
        const n = node(state, id)
        n.attempts.push({ id: event.attempt_id, number: num(p.number), max: num(p.max_attempts), log: '', startedAt: event.timestamp, nodeRunId: event.node_run_id, tier: readAttemptTier(p) })
      }
      break
    case 'attempt_finished':
      if (id) {
        const a = attemptFor(node(state, id), event.attempt_id)
        if (a) {
          a.outcome = str(p.outcome)
          a.finishedAt = event.timestamp
          a.durationMs = attemptDuration(a, p.duration_ms)
        }
      }
      break
    case 'attempt_input':
      // Only an exact attempt match: feedback must never be attached to the wrong attempt.
      if (id && event.attempt_id) {
        const a = node(state, id).attempts.find((x) => x.id === event.attempt_id)
        if (a) {
          a.previousAttemptId = str(p.previous_attempt_id) || undefined
          a.previousCheckId = str(p.previous_check_id) || undefined
          a.input = attemptInput(p)
        }
      }
      break
    case 'attempt_diff':
      // Only an exact attempt match: a diff must never be shown under another attempt.
      if (id && event.attempt_id) {
        const a = node(state, id).attempts.find((x) => x.id === event.attempt_id)
        if (a) diffEntry(a, p)
      }
      break
    case 'usage_recorded':
      // Exact matches only: usage must never be shown under another call.
      if (id) {
        const n = node(state, id)
        const call = event.attempt_id ? n.attempts.find((a) => a.id === event.attempt_id) : n.nodeRuns?.find((r) => r.id === event.node_run_id)
        if (call) call.usage = readUsage(p)
      }
      break
    case 'node_evidence':
      // Evidence without an attempt ID belongs to a non-loop node: it is kept on the node.
      if (id) {
        const files = (Array.isArray(p.changed_files) ? p.changed_files : []) as Record<string, unknown>[]
        // Only Git-observed paths: a provider-reported entry is a claim (F2.7 FR7) and never counts as observed.
        const observed = files.filter((f) => f.provenance !== 'reported')
        const paths = [...new Set(observed.map((f) => str(f.path)).filter((path) => path !== ''))].sort()
        const n = node(state, id)
        if (typeof p.adapter_id === 'string' && p.adapter_id !== '') n.adapter = { id: p.adapter_id, version: str(p.adapter_version) }
        if (!event.attempt_id) n.changedFiles = paths
        const a = event.attempt_id ? n.attempts.find((x) => x.id === event.attempt_id) : undefined
        if (a) a.changedFiles = paths
      }
      break
    case 'gate_check':
      if (id) {
        const n = node(state, id)
        const a = attemptFor(n, event.attempt_id)
        const view = checkView(p)
        if (a) a.check = view
        // A standalone Gate (no loop) emits its check without an attempt ID.
        else if (!event.attempt_id) n.check = view
      }
      break
    case 'log_chunk':
      if (id) {
        const n = node(state, id)
        const text = decode(p.data)
        appendLog(n, text)
        const a = attemptFor(n, event.attempt_id)
        if (a && event.attempt_id) a.log = bounded(a.log + text)
      }
      break
    case 'executor_abandoned':
      if (id) node(state, id).abandoned = str(p.reason)
      break
    case 'approval_requested':
      if (id) {
        const n = node(state, id)
        n.nodeRunId = event.node_run_id
        n.status = 'waiting_human'
        n.approvalRequestedAt = event.timestamp
        // A retried node asks again (F3.3): the decision time of the abandoned request is not this one's.
        delete n.approvalDecidedAt
        n.approval = {
          prompt: str(p.prompt),
          context: (Array.isArray(p.context) ? p.context : []) as ApprovalView['context'],
          blastRadius: readBlastRadius(p.blast_radius),
        }
      }
      break
    case 'approval_decided':
      if (id) {
        const n = node(state, id)
        n.approvalDecidedAt = event.timestamp
        n.approval = { ...(n.approval ?? { prompt: '', context: [] }), decision: str(p.decision), comment: str(p.comment) || undefined }
        // The node is no longer waiting; node_finished carries its terminal status.
        if (n.status === 'waiting_human') n.status = 'running'
      }
      break
    case 'progress_omitted':
      state.progressOmitted = progressOmitted(p)
      break
    default:
      if (id && NORMALIZED_PROGRESS.has(event.type)) {
        const n = node(state, id)
        n.activity ??= emptyActivity()
        applyActivity(n.activity, event)
      }
      break
  }
  const row = summarize(event)
  if (row) {
    state.tail.push(row)
    if (state.tail.length > MAX_EVENT_ROWS) state.tail.shift()
  }
  return state
}

// summarize is the one place that decides what an event looks like in the EventLog.
// Unknown event types are kept (by type) and simply have no detail or filter kind.
// value_recorded (schema 10, ADR-0023) carries user data for the edge inspector
// (F2.3 E5b) and attempt_diff (schema 12, ADR-0026) carries file contents for
// the diff view; like log_chunk they have their own view and never become EventLog rows.
// Normalized progress (F2.7 FR9) belongs to the Activity view; progress_omitted
// stays a row so the omission is visible in the log as well.
function summarize(event: ApEvent): EventSummary | null {
  if (event.type === 'log_chunk' || event.type === 'value_recorded' || event.type === 'attempt_diff' || NORMALIZED_PROGRESS.has(event.type)) return null
  const p = event.payload
  const row: EventSummary = { sequence: event.sequence, timestamp: event.timestamp, type: event.type, node: event.node_id }
  switch (event.type) {
    case 'gate_check':
      row.detail = str(p.verdict) || undefined
      row.detailKey = unfinishedSearch({ kind: str(p.kind), verdict: str(p.verdict), reason: str(p.reason) })
      if (p.verdict === 'red') row.kind = 'failed'
      break
    case 'baseline_check': {
      // F1.4c: the check before attempt 1. Every classification but red stops the
      // node, and so does a golden proof that is not green.
      const golden = readBaselineCheck(p)?.golden?.classification
      const failedProof = golden && golden !== 'green' ? golden : undefined
      row.detail = failedProof ?? (str(p.classification) || undefined)
      if (p.classification !== 'red' || failedProof) row.kind = 'failed'
      break
    }
    case 'attempt_started':
      row.detail = `attempt ${num(p.number)}/${num(p.max_attempts)}`
      if (num(p.number) > 1) row.kind = 'retried'
      break
    case 'attempt_finished':
      row.detail = str(p.outcome) || undefined
      if (p.outcome === 'rejected') row.kind = 'retried'
      break
    case 'node_finished':
    case 'node_terminated':
    case 'run_finished':
      row.detail = str(p.status) || undefined
      if (p.status === 'failed') row.kind = 'failed'
      break
    case 'executor_abandoned':
      row.detail = str(p.reason) || undefined
      row.kind = 'failed'
      break
    case 'cancel_requested':
      row.detail = str(p.reason) || undefined
      break
    case 'approval_requested':
      row.kind = 'human'
      break
    case 'approval_decided':
      row.detail = str(p.decision) || undefined
      row.kind = 'human'
      break
    default:
      break
  }
  return row
}

// reduceAll replays events over `from` with a single clone, so a replay is
// linear in the event count. Same result as events.reduce(reduce, from),
// including identity: `from` itself comes back when no event is newer (a stale
// or empty batch), otherwise a state that shares nothing with `from`.
export function reduceAll(events: ApEvent[], from: RunView = initialRun()): RunView {
  if (!events.some((e) => e.sequence > from.lastSequence)) return from
  const state: RunView = structuredClone(from)
  for (const event of events) {
    if (event.sequence > state.lastSequence) apply(state, event)
  }
  return state
}

// nodeView is how the UI reads a node: a node that no event has mentioned yet
// is pending by definition. The graph (not the stream) says which nodes exist.
export function nodeView(run: RunView, id: string): NodeView {
  return run.nodes[id] ?? { id, status: 'pending', attempts: [], log: '', diagnosticCodes: [] }
}

/** The attempt with that number in the node run of `of`: numbers repeat when a resume starts a new node run. */
export function attemptInRun<T extends { number: number; nodeRunId?: string }>(attempts: readonly T[], of: { nodeRunId?: string }, number: number): T | undefined {
  return attempts.find((a) => a.number === number && a.nodeRunId === of.nodeRunId)
}

// displayStatus turns a retried, still-running node into "retrying" without
// storing anything: it is derived from attempts that already exist.
export function displayStatus(n: NodeView): NodeStatus {
  if (n.status === 'running') {
    const last = n.attempts[n.attempts.length - 1]
    if (last && last.number > 1 && last.outcome === undefined && !last.nodeRunLost) return 'retrying'
  }
  return n.status
}

// classifyEnd interprets why an event stream ended. Only the server's explicit
// "end" means the run's stored events are complete; anything else is a lost
// connection, and the UI must say so instead of inventing a run status.
/** `code` is what the UI translates; `message` is the English text, kept for logs and tests. */
export type StreamEnd = { kind: 'complete' } | { kind: 'lost'; code: 'storage' | 'connection'; message: string }

export function classifyEnd(reason: string): StreamEnd {
  if (reason === 'end') return { kind: 'complete' }
  if (reason === 'server_error') return { kind: 'lost', code: 'storage', message: 'The engine stopped this run because it could not be stored.' }
  return { kind: 'lost', code: 'connection', message: 'The connection to the engine ended unexpectedly.' }
}

// A run that has no terminal event and is not being followed is interrupted, and
// so is every node that started and never finished (running, retrying or waiting
// for a human). A finished node keeps the status its events gave it.
export function settle(run: RunView, live: boolean): RunView {
  if (run.status !== 'running' || live || run.eventCount === 0) return run
  const nodes: Record<string, NodeView> = {}
  for (const [id, node] of Object.entries(run.nodes)) {
    nodes[id] = node.status === 'running' || node.status === 'waiting_human' ? { ...node, status: 'interrupted' } : node
  }
  return { ...run, status: 'interrupted', nodes }
}

// presentRun is what the inspector shows for a stream in a given end state:
// a normally ended log without a terminal event is "interrupted"; a stream that
// is still followed, or whose connection was lost, keeps the reduced status.
// storeStatus is the status the store reported for the run: "running" means a
// writer in another process still holds it, so a log without a terminal event is
// live there, not interrupted.
export function presentRun(run: RunView, endedNormally: boolean, lost: boolean, storeStatus?: string): RunView {
  return settle(run, !endedNormally || lost || storeStatus === 'running')
}

// streamLost is the lost-connection message worth showing, or null. Once the
// reduced events contain the run's terminal event there is nothing left to
// follow, so a later drop (before the server's end marker) is not a problem.
export function streamLost(run: RunView, lost: string | null): string | null {
  return run.status === 'running' ? lost : null
}

export function pendingApprovals(run: RunView): NodeView[] {
  return run.order.map((id) => run.nodes[id]!).filter((n) => n.status === 'waiting_human')
}
