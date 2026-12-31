import type { CSSProperties } from 'react'
import { useI18n } from '../i18n'
import appIcon from '../../build/icons/256x256.png'
import { STARTUP_COLUMN_MS, STARTUP_COLUMNS, STARTUP_REVEAL_DELAY_MS, STARTUP_REVEAL_MS, STARTUP_STEP_MS, type StartupPhase } from '../startup'
import { prefersReducedMotion } from './presence'
import { TechText } from './techText'
import '../startup.css'

const columnTiming = { '--startup-column': `${STARTUP_COLUMN_MS}ms`, '--startup-step': `${STARTUP_STEP_MS}ms` } as CSSProperties
/** The timing `.app.entering` needs while the app comes into focus under the leaving columns. */
export const revealTiming = { '--startup-reveal': `${STARTUP_REVEAL_MS}ms`, '--startup-reveal-delay': `${STARTUP_REVEAL_DELAY_MS}ms` } as CSSProperties

/**
 * The whole window while the engine connects: the app icon over the animated wordmark, then the
 * columns that cover it and leave the window to the app (F2.5a, presentation only).
 */
export function StartupLoader({ phase }: { phase: Exclude<StartupPhase, 'done'> }) {
  const { t } = useI18n()
  const sweeping = phase === 'covering' || phase === 'leaving'
  return (
    <div className={`startup${phase === 'leaving' ? ' leaving' : ''}`} role="status" aria-label={t('startup.loading')} data-testid="startup-loader">
      <div className="startup-body">
        <img className="startup-icon" src={appIcon} alt="" width={84} height={84} draggable={false} />
        <TechText text="Tarmind" animate={!prefersReducedMotion() && phase !== 'leaving'} />
      </div>
      {sweeping && (
        <div className="startup-columns" style={columnTiming} aria-hidden="true">
          {Array.from({ length: STARTUP_COLUMNS }, (_, i) => (
            <i key={i} style={{ '--i': i } as CSSProperties} />
          ))}
        </div>
      )}
    </div>
  )
}
