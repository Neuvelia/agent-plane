import { num, str } from './eventPayloads'

// F1.6b (ADR-0066 decision 7): where one attempt sits on its loop's tier ladder,
// read from attempt_started (event schema 22). The engine picks the tier; the
// desktop only shows what was recorded. The adapter is untrusted text.

/** Why the loop moved to a new tier: the engine's closed set (events.EscalationReason). */
export const ESCALATION_REASONS = ['tier_exhausted', 'identical_evidence'] as const
export type EscalationReason = (typeof ESCALATION_REASONS)[number]

export interface AttemptTierView {
  /** 1-based position on the ladder. */
  tier: number
  adapter: string
  /** Only on the first attempt of a later tier; a reason outside the closed set is left out. */
  escalation?: EscalationReason
}

/** The tier facts of an attempt_started payload; undefined for a loop without tiers, an older schema or a malformed record. */
export function readAttemptTier(p: Record<string, unknown>): AttemptTierView | undefined {
  const tier = num(p.tier)
  const adapter = str(p.adapter)
  if (!Number.isSafeInteger(tier) || tier < 1 || adapter.trim() === '') return undefined
  const escalation = ESCALATION_REASONS.find((reason) => reason === p.escalation_reason)
  return { tier, adapter, ...(escalation === undefined ? {} : { escalation }) }
}
