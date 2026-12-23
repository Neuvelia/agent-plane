import { str } from './eventPayloads'

// F1.4c (ADR-0067): the one run of a loop's check before attempt 1, read from
// baseline_check (event schema 23). The engine classifies; the desktop only shows
// what was recorded. The reason is untrusted text.

/** What the baseline proved: the engine's closed set (events.BaselineClassification). */
export const BASELINE_CLASSIFICATIONS = ['red', 'baseline_green', 'check_broken'] as const
export type BaselineClassification = (typeof BASELINE_CLASSIFICATIONS)[number]

export interface BaselineCheckView {
  classification: BaselineClassification
  /** Absent when the check could not start. */
  exitCode?: number
  /** Why the classification stopped the step; absent on red. */
  reason?: string
}

/** The facts of a baseline_check payload; undefined for a classification outside the closed set. */
export function readBaselineCheck(p: Record<string, unknown>): BaselineCheckView | undefined {
  const classification = BASELINE_CLASSIFICATIONS.find((c) => c === p.classification)
  if (!classification) return undefined
  const reason = str(p.reason)
  return { classification, ...(Number.isSafeInteger(p.exit_code) ? { exitCode: p.exit_code as number } : {}), ...(reason ? { reason } : {}) }
}
