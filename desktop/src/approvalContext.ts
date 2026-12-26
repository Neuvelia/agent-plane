import { attemptDiff, type UpstreamDiff } from './diffModel'
import { nodeView, type CheckView, type NodeView, type RunView } from './reducer'

// F2.10 approval context: a pure view over the events the reducer already holds
// for the nodes a human gate depends on. It records and decides nothing. An
// unobserved changed-file list stays unknown, never "0 files" (see compare.ts),
// and an unrecorded diff stays "not recorded", never an empty diff.

export type { UpstreamDiff }

/** Most changed files listed per upstream node; the rest is counted. */
export const MAX_CONTEXT_FILES = 10

export interface UpstreamContext {
  nodeId: string
  /** The check result of the node's last attempt, or of the node as a standalone Gate. */
  check?: CheckView
  /**
   * Sorted Git-observed paths of all attempts (or of a node without attempts), bounded: what any
   * attempt changed may still be on disk. Undefined: not observed.
   */
  files?: string[]
  /** Observed paths beyond MAX_CONTEXT_FILES. */
  moreFiles: number
  /** The recorded diff of that same last attempt (attempt_diff, ADR-0026). Undefined: not recorded. */
  diff?: UpstreamDiff
}

/**
 * Context for each direct dependency of a human node, in the order of `upstream` without duplicates.
 * The check and the diff come from the node's last attempt: an earlier, rejected attempt never lends
 * them to the attempt being approved. The changed files cover every attempt (F3.9d FR2). A node
 * without attempts (a non-loop Agent) uses its node-level evidence and has no diff.
 */
export function approvalContext(run: RunView, upstream: readonly string[]): UpstreamContext[] {
  return [...new Set(upstream)].map((id) => {
    const n = nodeView(run, id)
    const last = n.attempts[n.attempts.length - 1]
    const all = changedFiles(n)
    return {
      nodeId: id,
      check: last ? last.check : n.check,
      files: all?.slice(0, MAX_CONTEXT_FILES),
      moreFiles: Math.max(0, (all?.length ?? 0) - MAX_CONTEXT_FILES),
      diff: attemptDiff(last, MAX_CONTEXT_FILES),
    }
  })
}

/** The sorted paths observed by any attempt. An empty list needs every attempt observed. */
function changedFiles(n: NodeView): string[] | undefined {
  const lists = n.attempts.length ? n.attempts.map((a) => a.changedFiles) : [n.changedFiles]
  const paths = [...new Set(lists.flatMap((list) => list ?? []))].sort()
  return paths.length || lists.every((list) => list !== undefined) ? paths : undefined
}
