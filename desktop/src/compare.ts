import type { UpstreamDiff } from './approvalContext'
import type { Attempt, CheckView, NodeView, RunView } from './reducer'

// F2.8a Attempt Compare: a pure view over two attempts that the reducer already
// holds. Nothing here is recorded or decided by the UI. Unknown stays unknown:
// an attempt without node_evidence is "not observed", never "0 files", and the
// scope badge comes only from the engine's changed_files_scope check result, so
// the UI never evaluates allowed_paths itself.

/** Why an attempt has no changed-file list. */
export type NotObserved = 'shell' | 'failed' | 'running' | 'not_recorded'

export interface FileRow {
  path: string
  /** Listed here and not in the other attempt's observed list (both observed). */
  isNew: boolean
  /** Listed as out of scope by this attempt's changed_files_scope check. */
  outsideScope: boolean
}

export type ScopeView =
  | { kind: 'not_checked' }
  /** The check ran but could not inspect the workspace (its scope evidence is unavailable); it says nothing about scope. */
  | { kind: 'indeterminate' }
  /** `paths` are the out-of-scope paths the check listed; `omitted` counts paths beyond its evidence limit. */
  | { kind: 'checked'; paths: string[]; omitted: number }

export interface CompareSide {
  attempt: Attempt
  /** The engine's outcome, `interrupted` for an unfinished attempt of a run that is no longer running, or undefined while running. */
  outcome?: string
  /** attempt_started to attempt_finished, from event timestamps. Undefined when either is missing. */
  attemptMs?: number
  check?: CheckView
  files?: FileRow[]
  notObserved?: NotObserved
  scope: ScopeView
  /** Number of the attempt whose check result started this one; 0 when that attempt is not in the stream. */
  feedbackFrom?: number
  accepted: boolean
  /** What this attempt changed, as the engine recorded it (attempt_diff, ADR-0026). Undefined: not recorded. */
  diff?: UpstreamDiff
}

/** An attempt between the compared ones, listed with its own recorded diff instead of a composed one (F2.8 FR17). */
export interface BetweenAttempt {
  attempt: Attempt
  diff?: UpstreamDiff
}

export interface FeedbackView {
  /** Number of the previous attempt, or undefined when it is not in the stream. */
  fromNumber?: number
  previousCheckId: string
  /** The referenced check result; undefined when it is missing from the stream. */
  check?: CheckView
}

/** F2.7 FR15: whether two attempts received the same task, by fingerprint equality only. */
export type TaskInputComparison = 'same' | 'different' | 'unknown'

export interface CompareModel {
  from: CompareSide
  to: CompareSide
  taskInput: TaskInputComparison
  /** Feedback that started the To attempt, when it had any. */
  feedback?: FeedbackView
  /** Attempts strictly between From and To by number, nearest to From first. Empty for consecutive attempts. */
  between: BetweenAttempt[]
}

export const canCompare = (n: NodeView): boolean => n.attempts.length >= 2

/** From = the first rejected attempt (else the first), To = the last (FR2). */
export function defaultPair(n: NodeView): { from: string; to: string } | undefined {
  if (!canCompare(n)) return undefined
  const from = n.attempts.find((a) => a.outcome === 'rejected') ?? n.attempts[0]!
  return { from: from.id, to: n.attempts[n.attempts.length - 1]!.id }
}

const ms = (iso: string | undefined): number | undefined => {
  if (!iso) return undefined
  const t = Date.parse(iso)
  return Number.isNaN(t) ? undefined : t
}

/** The engine's changed_files_scope result of a check, as a view; the UI never evaluates allowed paths itself. */
export function scopeOf(check: CheckView | undefined): ScopeView {
  if (!check || check.kind !== 'changed_files_scope') return { kind: 'not_checked' }
  const items = check.evidence.filter((e) => e.kind === 'changed_files_scope')
  // An unavailable reference with neither a path nor an omitted count is the
  // engine's "Git inspection failed" item (a warn-mode green that checked
  // nothing). The evidence-limit item also has an unavailable reference, but it
  // carries the omitted count, so that scope was checked.
  if (items.some((e) => e.reference?.state === 'unavailable' && !e.path && !e.omitted)) return { kind: 'indeterminate' }
  const paths = items.flatMap((e) => (e.path ? [e.path] : []))
  const omitted = items.reduce((sum, e) => sum + (e.omitted ?? 0), 0)
  return { kind: 'checked', paths, omitted }
}

export function notObserved(a: Attempt, kind: string | undefined, runActive: boolean): NotObserved {
  if (kind === 'shell') return 'shell'
  if (a.outcome === 'execution_error' || a.outcome === 'cancelled') return 'failed'
  if (a.outcome === undefined && runActive) return 'running'
  return 'not_recorded'
}

/** One attempt's recorded diff, all listed files; the renderer never derives a diff between attempts. */
export function attemptDiff(a: Attempt): UpstreamDiff | undefined {
  const d = a.diff
  if (!d) return undefined
  return {
    files: d.files,
    moreFiles: (d.droppedFiles ?? 0) + (d.summary?.omittedFiles ?? 0),
    complete: d.summary !== undefined,
    diagnosticCode: d.summary?.diagnosticCode,
  }
}

function betweenAttempts(n: NodeView, a: Attempt, b: Attempt): BetweenAttempt[] {
  const lo = Math.min(a.number, b.number)
  const hi = Math.max(a.number, b.number)
  const mid = n.attempts.filter((x) => x.number > lo && x.number < hi).sort((x, y) => x.number - y.number)
  if (a.number > b.number) mid.reverse()
  return mid.map((x) => ({ attempt: x, diff: attemptDiff(x) }))
}

function side(run: RunView, n: NodeView, a: Attempt, other: Attempt, kind: string | undefined): CompareSide {
  const runActive = run.status === 'running'
  const start = ms(a.startedAt)
  const end = ms(a.finishedAt)
  const scope = scopeOf(a.check)
  const outside = new Set(scope.kind === 'checked' ? scope.paths : [])
  const otherFiles = other.changedFiles ? new Set(other.changedFiles) : undefined
  const s: CompareSide = {
    attempt: a,
    outcome: a.outcome ?? (runActive ? undefined : 'interrupted'),
    attemptMs: start !== undefined && end !== undefined ? Math.max(0, end - start) : undefined,
    check: a.check,
    scope,
    accepted: a.outcome === 'accepted' && n.status === 'succeeded',
    diff: attemptDiff(a),
  }
  if (a.changedFiles) s.files = a.changedFiles.map((path) => ({ path, isNew: otherFiles !== undefined && !otherFiles.has(path), outsideScope: outside.has(path) }))
  else s.notObserved = notObserved(a, kind, runActive)
  if (a.previousAttemptId) s.feedbackFrom = n.attempts.find((x) => x.id === a.previousAttemptId)?.number ?? 0
  return s
}

/** Equality of the recorded task fingerprints; unknown when either attempt has none. */
export function taskInput(a: Attempt, b: Attempt): TaskInputComparison {
  const x = a.input?.taskFingerprint
  const y = b.input?.taskFingerprint
  if (!x || !y) return 'unknown'
  return x === y ? 'same' : 'different'
}

/** The compare model for two attempts of a node, or undefined when either ID is unknown. */
export function compareModel(run: RunView, n: NodeView, fromId: string, toId: string, kind?: string): CompareModel | undefined {
  const a = n.attempts.find((x) => x.id === fromId)
  const b = n.attempts.find((x) => x.id === toId)
  if (!a || !b) return undefined
  const model: CompareModel = { from: side(run, n, a, b, kind), to: side(run, n, b, a, kind), taskInput: taskInput(a, b), between: betweenAttempts(n, a, b) }
  if (b.previousAttemptId) {
    const prev = n.attempts.find((x) => x.id === b.previousAttemptId)
    const check = prev?.check && prev.check.checkId === b.previousCheckId ? prev.check : undefined
    model.feedback = { fromNumber: prev?.number, previousCheckId: b.previousCheckId ?? '', check }
  }
  return model
}
