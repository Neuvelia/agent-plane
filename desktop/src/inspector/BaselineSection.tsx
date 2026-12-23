import type { BaselineCheckView, BaselineClassification } from '../baselineCheck'
import { displayText } from '../editor/valueText'
import type { MessageKey } from '../i18n'
import { useI18n } from '../i18n/context'
import { Section } from './parts'

const MEANING: Record<BaselineClassification, MessageKey> = {
  red: 'ri.baseline.red',
  baseline_green: 'ri.baseline.green',
  check_broken: 'ri.baseline.broken',
}

/** The loop's check before attempt 1 (F1.4c): classification, exit code and reason. Nothing for a loop without a baseline. */
export function BaselineSection({ baseline }: { baseline?: BaselineCheckView }) {
  const { t } = useI18n()
  if (!baseline) return null
  return (
    <Section title={t('ri.baseline.title')} testId="ri-baseline">
      <p className="ri-p small">
        {t(MEANING[baseline.classification])} (<span className="mono">{baseline.classification}</span>)
        {baseline.exitCode !== undefined && ` · ${t('ri.check.exit')} ${baseline.exitCode}`}
      </p>
      {baseline.reason && <p className="ri-p small">{displayText(baseline.reason)}</p>}
    </Section>
  )
}
