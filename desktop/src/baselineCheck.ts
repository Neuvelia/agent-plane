import { str } from './eventPayloads'

// F1.4c (ADR-0067): the one run of a loop's check before attempt 1, read from
// baseline_check (event schema 23; the golden proof from schema 28). The engine
// classifies; the desktop only shows what was recorded. Reasons are untrusted text.

/** What the baseline proved: the engine's closed set (events.BaselineClassification). */
export const BASELINE_CLASSIFICATIONS = ['red', 'baseline_green', 'check_broken'] as const
export type BaselineClassification = (typeof BASELINE_CLASSIFICATIONS)[number]

/** What a golden proof showed: the engine's closed set (events.GoldenClassification). */
export const GOLDEN_CLASSIFICATIONS = ['green', 'check_unproven', 'golden_broken'] as const
export type GoldenClassification = (typeof GOLDEN_CLASSIFICATIONS)[number]

export interface GoldenResultView {
  classification: GoldenClassification
  /** Absent when no check ran. */
  exitCode?: number
  /** Why the proof stopped the step; absent on green. */
  reason?: string
}

export interface BaselineCheckView {
  classification: BaselineClassification
  /** Absent when the check could not start. */
  exitCode?: number
  /** Why the classification stopped the step; absent on red. */
  reason?: string
  /** Absent without a golden_patch, or when the proof gave no answer. */
  golden?: GoldenResultView
}

/** The facts of a baseline_check payload; undefined for a classification outside the closed set. */
export function readBaselineCheck(p: Record<string, unknown>): BaselineCheckView | undefined {
  const classification = BASELINE_CLASSIFICATIONS.find((c) => c === p.classification)
  if (!classification) return undefined
  const golden = readGolden(p.golden)
  return { classification, ...readOutcome(p), ...(golden ? { golden } : {}) }
}

function readGolden(raw: unknown): GoldenResultView | undefined {
  if (typeof raw !== 'object' || raw === null) return undefined
  const p = raw as Record<string, unknown>
  const classification = GOLDEN_CLASSIFICATIONS.find((c) => c === p.classification)
  return classification && { classification, ...readOutcome(p) }
}

function readOutcome(p: Record<string, unknown>): { exitCode?: number; reason?: string } {
  const reason = str(p.reason)
  return { ...(Number.isSafeInteger(p.exit_code) ? { exitCode: p.exit_code as number } : {}), ...(reason ? { reason } : {}) }
}
