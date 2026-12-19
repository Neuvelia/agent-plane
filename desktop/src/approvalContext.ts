import { attemptDiff, type UpstreamDiff } from './diffModel'
import { nodeView, type CheckView, type RunView } from './reducer'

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
  /** Sorted Git-observed paths of that same last attempt (or of a node without attempts), bounded. Undefined: not observed. */
  files?: string[]
  /** Observed paths beyond MAX_CONTEXT_FILES. */
  moreFiles: number
  /** The recorded diff of that same last attempt (attempt_diff, ADR-0026). Undefined: not recorded. */
  diff?: UpstreamDiff
}

/**
 * Context for each direct dependency of a human node, in the order of `upstream` without duplicates.
 * The check and the changed files come from the same attempt, the node's last one: an earlier,
 * rejected attempt never lends its files, its diff or its check to the attempt being approved. A node
 * without attempts (a non-loop Agent) uses its node-level evidence and has no diff.
 */
export function approvalContext(run: RunView, upstream: readonly string[]): UpstreamContext[] {
  return [...new Set(upstream)].map((id) => {
    const n = nodeView(run, id)
    const last = n.attempts[n.attempts.length - 1]
    const observed = last ? last.changedFiles : n.changedFiles
    const all = observed && [...observed].sort()
    return {
      nodeId: id,
      check: last ? last.check : n.check,
      files: all?.slice(0, MAX_CONTEXT_FILES),
      moreFiles: Math.max(0, (all?.length ?? 0) - MAX_CONTEXT_FILES),
      diff: attemptDiff(last, MAX_CONTEXT_FILES),
    }
  })
}
