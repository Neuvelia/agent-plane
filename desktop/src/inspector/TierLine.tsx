import type { EscalationReason } from '../attemptTier'
import { displayText } from '../editor/valueText'
import type { MessageKey } from '../i18n'
import { useI18n } from '../i18n/context'
import type { Attempt } from '../reducer'

const ESCALATION: Record<EscalationReason, MessageKey> = {
  tier_exhausted: 'ri.tier.exhausted',
  identical_evidence: 'ri.tier.identical',
}

/** The tier and adapter an attempt ran on, and why the loop moved there (F1.6b). Nothing for a loop without tiers. */
export function TierLine({ attempt }: { attempt: Attempt }) {
  const { t } = useI18n()
  const at = attempt.tier
  if (!at) return null
  return (
    <p className="ri-p small" data-testid="ri-tier">
      {t('ri.tier.at', { tier: at.tier, adapter: displayText(at.adapter) })}
      {at.escalation && ` · ${t(ESCALATION[at.escalation])}`}
    </p>
  )
}
