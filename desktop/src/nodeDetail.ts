import { reportedFiles, type ActivityItem } from './activity'
import { notObserved, scopeOf, type NotObserved, type ScopeView } from './compare'
import { interval } from './eventTime'
import type { Attempt, NodeView, RunView } from './reducer'

// F2.7 node detail: pure views over the reduced run, so components only render.
// Unknown stays unknown: no node_evidence is "not observed" with a reason, never
// "0 files"; a running node has no duration.

/** Why a node without a loop has no changed-file list. Worded per node, never "this attempt". */
export type NodeNotObserved = 'shell' | 'no_files' | 'not_started' | 'failed' | 'running' | 'not_recorded'

/** Observed (Git) and reported (provider) changed files of one attempt or of a node without a loop. */
export interface FilesModel {
  /** Sorted Git-observed paths; undefined when no node_evidence was recorded. */
  observed?: string[]
  /** Set for an attempt without evidence. */
  notObserved?: NotObserved
  /** Set for a node without a loop and without evidence. */
  nodeNotObserved?: NodeNotObserved
  /** The engine's changed_files_scope result for the same attempt or node. */
  scope: ScopeView
  /** Provider claims, never merged into or counted with `observed`. */
  reported: Extract<ActivityItem, { kind: 'file' }>[]
}

const NOT_STARTED = new Set(['pending', 'ready'])
const UNFINISHED = new Set(['running', 'retrying', 'waiting_human'])
const NOT_SUCCEEDED = new Set(['failed', 'skipped', 'cancelled'])
/** Node types that never change files, so they never have changed-file evidence. */
const NO_FILES = new Set(['gate', 'human'])

function nodeNotObserved(run: RunView, n: NodeView, kind: string | undefined): NodeNotObserved {
  if (kind === 'shell') return 'shell'
  if (kind !== undefined && NO_FILES.has(kind)) return 'no_files'
  if (NOT_SUCCEEDED.has(n.status)) return 'failed'
  if (run.status === 'running' && NOT_STARTED.has(n.status)) return 'not_started'
  if (run.status === 'running' && UNFINISHED.has(n.status)) return 'running'
  return 'not_recorded'
}

/** Files of the shown attempt, or of the node when it has no attempts. */
export function filesModel(run: RunView, n: NodeView, attempt: Attempt | undefined, kind: string | undefined): FilesModel {
  if (attempt) {
    const model: FilesModel = { scope: scopeOf(attempt.check), reported: reportedFiles(n.activity, attempt.id) }
    if (attempt.changedFiles) model.observed = attempt.changedFiles
    else model.notObserved = notObserved(attempt, kind, run.status === 'running')
    return model
  }
  const model: FilesModel = { scope: scopeOf(n.check), reported: reportedFiles(n.activity, undefined) }
  if (n.changedFiles) model.observed = n.changedFiles
  else model.nodeNotObserved = nodeNotObserved(run, n, kind)
  return model
}

/** Engine-listed out-of-scope paths, counted with the ones beyond its evidence limit; undefined when scope was not determined. */
export function outsideCount(scope: ScopeView): number | undefined {
  return scope.kind === 'checked' ? scope.paths.length + scope.omitted : undefined
}

export interface FactsModel {
  nodeRunId?: string
  startedAt?: string
  finishedAt?: string
  /** Undefined while the node runs or when either timestamp is missing. */
  durationMs?: number
  running: boolean
  adapter?: NodeView['adapter']
}

export function factsModel(n: NodeView): FactsModel {
  const running = n.status === 'running' || n.status === 'waiting_human'
  const durationMs = running ? undefined : (n.durationMs ?? interval(n.startedAt, n.finishedAt))
  return { nodeRunId: n.nodeRunId, startedAt: n.startedAt, finishedAt: running ? undefined : n.finishedAt, durationMs, running, adapter: n.adapter }
}

/** The outcome text of an attempt tab: the engine's outcome, or running / interrupted while it has none. */
export function attemptOutcome(a: Attempt, run: RunView): string | undefined {
  return a.outcome ?? (run.status === 'running' ? undefined : 'interrupted')
}

/** Characters of the task fingerprint shown (FR15). */
export const FINGERPRINT_PREFIX = 12
