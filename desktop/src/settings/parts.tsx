import type { InputHTMLAttributes, ReactNode } from 'react'
import { useI18n } from '../i18n/context'

// Building blocks of the Settings screen (F2.5f): a titled group, a list of
// rows, and the controls the design draws inside rows. Every control is a
// native element; animation is CSS only and is removed under reduced motion.

/**
 * A titled group: heading, optional one-line description, its rows, then notes
 * below them. `ring` is a counter that is set when the group was chosen in the
 * section list: each new value restarts the ring (two keyframe names alternate,
 * so the same group can ring again). The heading takes focus after a jump.
 */
export function Group({ id, title, description, ring, onRingEnd, children, footer, testId }: { id: string; title: ReactNode; description?: ReactNode; ring?: number | null; onRingEnd?: () => void; children: ReactNode; footer?: ReactNode; testId?: string }) {
  const className = ring ? `st-grp ring-${ring % 2}` : 'st-grp'
  return (
    <section className={className} id={`st-${id}`} aria-labelledby={`st-${id}-h`} data-group={id} data-testid={testId} onAnimationEnd={(e) => e.animationName.startsWith('st-ring') && onRingEnd?.()}>
      <h2 id={`st-${id}-h`} tabIndex={-1}>
        {title}
      </h2>
      {description && <p className="st-desc">{description}</p>}
      <div className="st-list">{children}</div>
      {footer}
    </section>
  )
}

/** One setting: its name, hint and an optional always-visible warning on the left, its control on the right. */
export function Row({ title, hint, warning, children, soon, testId, hintMono = false, hintId, warningId }: { title: ReactNode; hint?: ReactNode; warning?: ReactNode; children?: ReactNode; soon?: boolean; testId?: string; hintMono?: boolean; hintId?: string; warningId?: string }) {
  return (
    <div className={soon ? 'st-row soon' : 'st-row'} data-testid={testId}>
      <div className="st-text">
        <b>{title}</b>
        {hint && (
          <span id={hintId} className={hintMono ? 'mono' : undefined}>
            {hint}
          </span>
        )}
        {warning && (
          <span id={warningId} className="st-warn">
            {warning}
          </span>
        )}
      </div>
      {soon && <SoonTag />}
      {children}
    </div>
  )
}

/** The "Soon" label of a setting with no backing contract yet; its control is disabled. */
export function SoonTag() {
  const { t } = useI18n()
  return (
    <span className="st-soon" title={t('nav.soonHint')}>
      {t('nav.soon')}
    </span>
  )
}

/** An on/off switch: a native checkbox drawn as a switch, so it keeps native semantics. */
export function Switch(props: Omit<InputHTMLAttributes<HTMLInputElement>, 'type' | 'className'>) {
  return <input type="checkbox" className="st-switch" {...props} />
}

/** Which of a stepper's buttons may be pressed now. */
export interface StepperEnabled {
  down: boolean
  up: boolean
}

/**
 * A number with − and + buttons. Without `onStep` both buttons are disabled
 * (a value shown read only); otherwise `enabled` says which one may be pressed.
 */
export function Stepper({ value, label, testId, enabled = { down: false, up: false }, onStep, busy = false, describedBy }: { value: number; label: string; testId?: string; enabled?: StepperEnabled; onStep?: (delta: 1 | -1) => void; busy?: boolean; describedBy?: string }) {
  const { t } = useI18n()
  const part = (name: string) => (testId ? `${testId}-${name}` : undefined)
  return (
    <div className="st-step" role="group" aria-label={label} aria-describedby={describedBy} aria-busy={busy || undefined} data-testid={testId}>
      <button type="button" aria-label={t('settings.decrease')} disabled={!onStep || !enabled.down} onClick={() => onStep?.(-1)} data-testid={part('down')}>
        −
      </button>
      <span className="mono" aria-live="polite" data-testid={part('value')}>
        {value}
      </span>
      <button type="button" aria-label={t('settings.increase')} disabled={!onStep || !enabled.up} onClick={() => onStep?.(1)} data-testid={part('up')}>
        +
      </button>
    </div>
  )
}
