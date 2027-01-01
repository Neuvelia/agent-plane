import { codeText, endingRedCheck, redCheck } from '../failureReason'
import type { MessageKey } from '../i18n'
import { attemptInRun, displayStatus, nodeView, type Attempt, type NodeStatus, type NodeView, type RunView } from '../reducer'
import type { GraphSummary } from '../types'

// The revised run inspector (F2.5g, ADR-0072) tells a run as a story: a verdict,
// one timeline of steps with loop attempts nested, and the selected moment.
// Everything here is a pure function of the reduced events and the graph
// summary; nothing decides run state and nothing parses incidental text.

export type AttemptState = 'passed' | 'failed' | 'running' | 'interrupted'

export interface AttemptStep {
  id: string
  number: number
  max: number
  state: AttemptState
  nodeRunId?: string
  /** The check's reason as the engine recorded it; absent until the check ran. */
  reason?: string
  durationMs?: number
  /** Duration relative to the node's longest attempt, 0..1; drives the bar. */
  share: number
}

export interface Step {
  id: string
  type: string
  status: NodeStatus
  durationMs?: number
  attempts: AttemptStep[]
  /** Attempt budget from the graph or the attempts; 0 for a node without a loop. */
  max: number
  /** The node failed with no attempt left: the run stopped here. */
  exhausted: boolean
  /** Number of the attempt that comes only if the running one fails. */
  upcoming?: number
}

export type Selection = { kind: 'node'; node: string } | { kind: 'attempt'; node: string; attempt: string } | { kind: 'overview' }

/** Graph nodes in dependency order (ties keep the file order), then nodes only the events named. */
export function stepOrder(run: RunView, graph: GraphSummary | null): string[] {
  if (!graph) return [...run.order]
  const ids = graph.nodes.map((n) => n.id)
  const indegree = new Map(ids.map((id) => [id, 0]))
  for (const e of graph.edges) if (indegree.has(e.to) && indegree.has(e.from)) indegree.set(e.to, (indegree.get(e.to) ?? 0) + 1)
  const done: string[] = []
  const left = new Set(ids)
  while (left.size > 0) {
    // A cycle cannot pass validation; if one ever arrives, the rest keep file order.
    const next = ids.find((id) => left.has(id) && (indegree.get(id) ?? 0) === 0) ?? ids.find((id) => left.has(id))!
    left.delete(next)
    done.push(next)
    for (const e of graph.edges) if (e.from === next && left.has(e.to)) indegree.set(e.to, (indegree.get(e.to) ?? 1) - 1)
  }
  return [...done, ...run.order.filter((id) => !indegree.has(id))]
}

const ms = (from?: string, to?: string): number | undefined => (from && to ? Math.max(0, Date.parse(to) - Date.parse(from)) : undefined)

function attemptState(a: Attempt, run: RunView): AttemptState {
  if (a.outcome === undefined) return run.status === 'running' && !a.nodeRunLost ? 'running' : 'interrupted'
  return a.outcome === 'accepted' ? 'passed' : 'failed'
}

function attemptSteps(n: NodeView, run: RunView): AttemptStep[] {
  const longest = Math.max(1, ...n.attempts.map((a) => a.durationMs ?? 0))
  return n.attempts.map((a) => ({
    id: a.id,
    number: a.number,
    max: a.max,
    state: attemptState(a, run),
    nodeRunId: a.nodeRunId,
    reason: a.check?.reason || undefined,
    durationMs: a.durationMs,
    share: (a.durationMs ?? 0) / longest,
  }))
}

export function steps(run: RunView, graph: GraphSummary | null): Step[] {
  return stepOrder(run, graph).map((id) => {
    const n = nodeView(run, id)
    const spec = graph?.nodes.find((g) => g.id === id)
    const attempts = attemptSteps(n, run)
    const last = attempts[attempts.length - 1]
    const max = last?.max || spec?.max_attempts || 0
    const status = displayStatus(n)
    return {
      id,
      type: spec?.type ?? '',
      status,
      durationMs: n.durationMs ?? ms(n.startedAt, n.finishedAt),
      attempts,
      max,
      // A check that could not run ends the loop for that reason, not for its budget.
      exhausted: status === 'failed' && n.failureKind !== 'check_broken' && last !== undefined && last.state === 'failed' && last.number >= max,
      upcoming: last?.state === 'running' && last.number < max ? last.number + 1 : undefined,
    }
  })
}

/** Where the inspector opens: a waiting approval, the running attempt, the failed attempt, else the first step. */
export function defaultSelection(list: readonly Step[]): Selection | null {
  const waiting = list.find((s) => s.status === 'waiting_human')
  if (waiting) return { kind: 'node', node: waiting.id }
  for (const s of list) {
    const running = s.attempts.find((a) => a.state === 'running')
    if (running) return { kind: 'attempt', node: s.id, attempt: running.id }
  }
  const failed = list.find((s) => s.status === 'failed')
  if (failed) {
    const last = failed.attempts[failed.attempts.length - 1]
    return last ? { kind: 'attempt', node: failed.id, attempt: last.id } : { kind: 'node', node: failed.id }
  }
  const running = list.find((s) => s.status === 'running' || s.status === 'retrying')
  if (running) return { kind: 'node', node: running.id }
  return list[0] ? { kind: 'node', node: list[0].id } : null
}

/** A selection that no longer names a step or attempt falls back to the default. */
export function resolveSelection(chosen: Selection | null, list: readonly Step[]): Selection | null {
  if (chosen?.kind === 'overview') return chosen
  if (chosen) {
    const s = list.find((x) => x.id === chosen.node)
    if (s && (chosen.kind === 'node' || s.attempts.some((a) => a.id === chosen.attempt))) return chosen
  }
  return defaultSelection(list)
}

export type VerdictTone = 'bad' | 'run' | 'ok' | 'warn' | 'mute'

export interface Verdict {
  tone: VerdictTone
  title: { key: MessageKey; params: Record<string, string | number> }
  /** The line under the title; absent when there is nothing to add. */
  why?: { key: MessageKey; params: Record<string, string | number> }
  /** Code shown after the why line: a check's reason, a diagnostic code or the failure kind, as recorded. */
  code?: string
}

function failedVerdict(run: RunView, list: readonly Step[]): Verdict {
  const failed = list.find((s) => s.status === 'failed')
  if (!failed) return { tone: 'bad', title: { key: 'ri.verdict.failed', params: {} }, why: run.failureKind === 'graph_output' ? { key: 'ri.verdict.graphOutput', params: {} } : undefined }
  const n = nodeView(run, failed.id)
  // Only the failing node run's attempts explain it: after a resume, a new node run can fail before
  // any attempt (its baseline is checked again) while an older run's attempts are still listed.
  const last = failed.attempts.filter((a) => a.nodeRunId === n.nodeRunId).pop()
  if (n.approval?.decision === 'rejected') return { tone: 'bad', title: { key: 'ri.verdict.rejected', params: { node: failed.id } }, why: n.approval.comment ? { key: 'ri.verdict.rejectedWhy', params: { comment: n.approval.comment } } : undefined }
  // A loop is out of attempts for its check only when that check rejected the last one.
  const check = redCheck(n.attempts.find((a) => a.id === last?.id)?.check)?.checkId
  if (failed.exhausted && last && check) {
    return { tone: 'bad', title: { key: 'ri.verdict.exhausted', params: { node: failed.id, check, count: last.number, max: failed.max } }, why: last.reason ? { key: 'ri.verdict.lastAttempt', params: {} } : undefined, code: last.reason }
  }
  // ADR-0042: an attempt's check that exited 126 or 127. A baseline's check_broken has no attempt.
  if (n.failureKind === 'check_broken' && last) return { tone: 'bad', title: { key: 'ri.verdict.nodeFailed', params: { node: failed.id } }, why: { key: 'ri.verdict.checkBroken', params: {} }, code: last.reason }
  const red = endingRedCheck(n)?.reason || undefined
  const reason = red ?? n.diagnosticCodes[0] ?? n.failureKind
  const sentence = red ? undefined : codeText(reason)
  return { tone: 'bad', title: { key: 'ri.verdict.nodeFailed', params: { node: failed.id } }, why: reason ? { key: sentence ?? 'ri.verdict.reason', params: {} } : undefined, code: reason }
}

function runningVerdict(list: readonly Step[]): Verdict {
  const waiting = list.find((s) => s.status === 'waiting_human')
  if (waiting) return { tone: 'warn', title: { key: 'ri.verdict.waiting', params: { node: waiting.id } }, why: { key: 'ri.verdict.waitingWhy', params: {} } }
  const done = list.filter((s) => s.status === 'succeeded').length
  const progress = { key: 'ri.verdict.progress' as const, params: { done, total: list.length } }
  for (const s of list) {
    const a = s.attempts.find((x) => x.state === 'running')
    if (!a) continue
    const previous = attemptInRun(s.attempts, a, a.number - 1)
    const why = previous ? { key: 'ri.verdict.previousLeft' as const, params: { n: previous.number } } : progress
    return { tone: 'run', title: { key: 'ri.verdict.runningAttempt', params: { node: s.id, n: a.number, max: a.max } }, why, code: previous?.reason }
  }
  const active = list.filter((s) => s.status === 'running' || s.status === 'retrying').map((s) => s.id)
  if (active.length > 0) return { tone: 'run', title: { key: 'ri.verdict.running', params: { nodes: active.join(', ') } }, why: progress }
  return { tone: 'run', title: { key: 'ri.verdict.starting', params: {} }, why: progress }
}

export function verdict(run: RunView, list: readonly Step[], lost: boolean): Verdict {
  if (lost && run.status === 'running') return { tone: 'mute', title: { key: 'ri.verdict.lost', params: {} }, why: { key: 'ri.verdict.lostWhy', params: {} } }
  switch (run.status) {
    case 'failed':
      return failedVerdict(run, list)
    case 'succeeded':
      return { tone: 'ok', title: { key: 'ri.verdict.succeeded', params: { count: list.length } } }
    case 'cancelled':
      return { tone: 'mute', title: { key: 'ri.verdict.cancelled', params: {} }, why: run.finishReason ? { key: 'ri.verdict.reason', params: {} } : undefined, code: run.finishReason }
    case 'interrupted': {
      const at = list.find((s) => s.status === 'interrupted')
      return { tone: 'mute', title: at ? { key: 'ri.verdict.interruptedAt', params: { node: at.id } } : { key: 'ri.verdict.interrupted', params: {} }, why: { key: 'ri.verdict.interruptedWhy', params: {} } }
    }
    default:
      // A recorded stop request (cancel_requested) is shown until run_finished arrives.
      if (run.cancelRequested) return { tone: 'run', title: { key: 'ri.verdict.stopping', params: {} }, why: { key: 'ri.verdict.reason', params: {} }, code: run.cancelRequested.reason }
      return runningVerdict(list)
  }
}

/** "A retry reruns only X; Y keeps its output": a loop node that retried, and the succeeded nodes it reads from. */
export function retryNote(list: readonly Step[], graph: GraphSummary | null): { node: string; kept: string[] } | undefined {
  const looped = list.find((s) => s.attempts.length > 1)
  if (!looped || !graph) return undefined
  const kept = graph.edges.filter((e) => e.to === looped.id).map((e) => e.from).filter((id) => list.find((s) => s.id === id)?.status === 'succeeded')
  return kept.length > 0 ? { node: looped.id, kept: [...new Set(kept)] } : undefined
}

/** Durations read like a clock (6:25, 1:02:03), as the design draws them. Under a second reads <0:01. */
export function clock(durationMs: number | undefined): string | undefined {
  if (durationMs === undefined) return undefined
  if (durationMs < 1000) return '<0:01'
  const s = Math.floor(durationMs / 1000)
  const two = (v: number) => String(v).padStart(2, '0')
  if (s >= 3600) return `${Math.floor(s / 3600)}:${two(Math.floor((s % 3600) / 60))}:${two(s % 60)}`
  return `${Math.floor(s / 60)}:${two(s % 60)}`
}

/** Run time: the run's own start and end, else start to the newest event for a running run. */
export function runDuration(run: RunView): number | undefined {
  return ms(run.startedAt, run.finishedAt ?? run.lastEventAt)
}

/** The adapter of the first node that reported one (id and version from node_evidence). */
export function runAdapter(run: RunView): string | undefined {
  for (const id of run.order) {
    const a = run.nodes[id]?.adapter
    if (a) return `${a.id} ${a.version}`.trim()
  }
  return undefined
}

/** Display word for a node type from the graph; unknown types stay as received. */
export const TYPE_KEYS: Record<string, MessageKey> = { shell: 'ri.type.shell', agent: 'ri.type.agent', gate: 'ri.type.gate', human: 'ri.type.human' }
