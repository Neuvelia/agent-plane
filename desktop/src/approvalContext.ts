import { scopeOf } from './compare'
import { attemptDiff, type UpstreamDiff } from './diffModel'
import { nodeView, type CheckView, type RunView } from './reducer'

// F2.10 approval context: a pure view over the events the reducer already holds
// for the nodes a human gate depends on. It records and decides nothing. An
// unobserved changed-file list stays unknown, never "0 files" (see compare.ts),
// and an unrecorded diff stays "not recorded", never an empty diff.

export type { UpstreamDiff }

/** Changed files listed per upstream node before the person asks for all of them; also the cap of its diffs. */
export const MAX_CONTEXT_FILES = 10

export interface UpstreamContext {
  nodeId: string
  /** The check result of the node's last attempt, or of the node as a standalone Gate. */
  check?: CheckView
  /**
   * Every Git-observed path of that same last attempt (or of a node without attempts): those the check
   * recorded as outside the allowed paths first, each group sorted. Undefined: not observed.
   */
  files?: string[]
  /** How many leading entries of `files` are outside the allowed paths, as far as the check recorded it. */
  outside: number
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
    const check = last ? last.check : n.check
    const scope = scopeOf(check)
    const outside = new Set(scope.kind === 'checked' ? scope.paths : [])
    const sorted = observed && [...observed].sort()
    const first = sorted?.filter((p) => outside.has(p)) ?? []
    return {
      nodeId: id,
      check,
      files: sorted && [...first, ...sorted.filter((p) => !outside.has(p))],
      outside: first.length,
      diff: attemptDiff(last, MAX_CONTEXT_FILES, outside),
    }
  })
}
