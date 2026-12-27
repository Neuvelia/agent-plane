import type { Attempt, DiffFileView } from './reducer'

// One attempt's recorded diff (attempt_diff, ADR-0026) as the views show it. Pure:
// it regroups what the reducer holds and never derives a diff.

export interface UpstreamDiff {
  /** The first `cap` files: those in `first`, then the rest, each in engine order (sorted paths). */
  files: DiffFileView[]
  /** Listed files not shown here (including any the view dropped at MAX_DIFF_FILES) plus files the engine counted but did not list. */
  moreFiles: number
  /** False until the attempt's summary event arrived: the list may still grow or be partial. */
  complete: boolean
  /** A capture diagnostic (E_DIFF_*) of an incomplete capture. */
  diagnosticCode?: string
}

/** The recorded diff of an attempt, or undefined when none was recorded. `cap` bounds the files shown; paths in `first` lead. */
export function attemptDiff(a: Attempt | undefined, cap = Infinity, first: ReadonlySet<string> = new Set()): UpstreamDiff | undefined {
  const diff = a?.diff
  if (!diff) return undefined
  return {
    files: [...diff.files.filter((f) => first.has(f.path)), ...diff.files.filter((f) => !first.has(f.path))].slice(0, cap),
    moreFiles: Math.max(0, diff.files.length - cap) + (diff.droppedFiles ?? 0) + (diff.summary?.omittedFiles ?? 0),
    complete: diff.summary !== undefined,
    diagnosticCode: diff.summary?.diagnosticCode,
  }
}
