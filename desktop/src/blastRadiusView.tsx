import { isBlastCode, isBlastLevel, type BlastLevel, type BlastRadiusView } from './blastRadius'
import { useI18n } from './i18n/context'
import { displayText } from './editor/valueText'
import { SafeText } from './safeText'
import { Pill, type Tone } from './ui/primitives'

// F3.9d FR6/FR7: the recorded blast radius of an approval request, shown in the
// approval panel and the Inbox. Text only: every value comes from the engine's
// record and React renders it as text. The level adds attention and nothing else;
// no control here or around it changes with the level.

const TONE: Record<BlastLevel, Tone> = { L1: 'n', L2: 'b', L3: 'w' }

/** The level, its reasons and the "and N more" count; "not computed" when nothing was recorded. */
export function BlastRadiusSummary({ value }: { value?: BlastRadiusView }) {
  const { t } = useI18n()
  if (!value) {
    return (
      <div className="blast" data-testid="blast-radius" data-level="not-computed">
        <div className="row">
          <Pill tone="n" small>{t('blast.notComputed')}</Pill>
        </div>
        <div className="mu">{t('blast.notComputedHint')}</div>
      </div>
    )
  }
  const known = isBlastLevel(value.level) ? value.level : undefined
  return (
    <div className="blast" data-testid="blast-radius" data-level={known ?? 'unknown'}>
      <div className="row">
        <Pill tone={known ? TONE[known] : 'w'} small testId="blast-level">
          {known ? t(`blast.level.${known}`) : t('blast.levelUnknown', { level: displayText(value.level) })}
        </Pill>
        {known && <span className="mu">{t(`blast.levelHint.${known}`)}</span>}
      </div>
      {value.reasons.length > 0 && (
        <ul className="blast-reasons">
          {value.reasons.map((r, i) => (
            <li key={i} data-testid="blast-reason" data-code={isBlastCode(r.code) ? r.code : 'unknown'}>
              <span>{isBlastCode(r.code) ? t(`blast.reason.${r.code}`) : t('blast.reasonUnknown', { code: displayText(r.code) })}</span>
              <span className="mono mu"><SafeText text={r.nodeId} /></span>
              {r.path !== undefined && <span className="mono" data-testid="blast-path"><SafeText text={r.path} /></span>}
            </li>
          ))}
        </ul>
      )}
      {value.omitted > 0 && <div className="mu" data-testid="blast-omitted">{t('blast.omitted', { count: value.omitted })}</div>}
      <div className="mu">{t('blast.advisory')}</div>
    </div>
  )
}
