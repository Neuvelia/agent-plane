import { scopeOf } from './compare'
import { attemptDiff, type UpstreamDiff } from './diffModel'
import { nodeView, type CheckView, type NodeView, type RunView } from './reducer'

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
   * Every Git-observed path of all attempts (or of a node without attempts), since what any attempt
   * changed may still be on disk: those a scope check of any of them recorded as outside the allowed
   * paths first, each group sorted. Undefined: not observed.
   */
  files?: string[]
  /** Some attempt recorded no changed files, so `files` may lack some. */
  incomplete: boolean
  /** How many leading entries of `files` are outside the allowed paths, as far as the check recorded it. */
  outside: number
  /** Some scope check recorded only the first paths it found outside, so others may be listed without that label. */
  unlabelled: boolean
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
    const { paths: outside, unlabelled } = outsidePaths(n)
    const { files, incomplete } = changedFiles(n, outside)
    const first = files?.filter((p) => outside.has(p)) ?? []
    return {
      nodeId: id,
      check: last ? last.check : n.check,
      files: files && [...first, ...files.filter((p) => !outside.has(p))],
      incomplete,
      outside: first.length,
      unlabelled,
      diff: attemptDiff(last, MAX_CONTEXT_FILES, outside),
    }
  })
}

/** The paths the scope check of any attempt (or of the node) recorded as outside the allowed paths, and whether one left some out. */
function outsidePaths(n: NodeView): { paths: Set<string>; unlabelled: boolean } {
  const scopes = [n.check, ...n.attempts.map((a) => a.check)].map(scopeOf).filter((scope) => scope.kind === 'checked')
  return { paths: new Set(scopes.flatMap((scope) => scope.paths)), unlabelled: scopes.some((scope) => scope.omitted > 0) }
}

/**
 * The sorted paths observed by any attempt or found outside the scope by its check. An empty list
 * needs every attempt observed.
 */
function changedFiles(n: NodeView, outside: ReadonlySet<string>): { files?: string[]; incomplete: boolean } {
  const lists = n.attempts.length ? n.attempts.map((a) => a.changedFiles) : [n.changedFiles]
  const paths = [...new Set([...lists.flatMap((list) => list ?? []), ...outside])].sort()
  const complete = lists.every((list) => list !== undefined)
  return paths.length || complete ? { files: paths, incomplete: !complete } : { incomplete: false }
}
