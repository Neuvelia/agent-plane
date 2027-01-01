import type { InputHTMLAttributes, ReactNode } from 'react'
import { useI18n } from '../i18n'
import { HelpTip } from '../ui/primitives'

// Building blocks of the Settings screen (F2.5f): a titled group, a list of
// rows, and the controls the design draws inside rows. Every control is a
// native element; animation is CSS only and is removed under reduced motion.

export function Group({ id, title, description, children, footer, testId }: { id: string; title: ReactNode; description?: ReactNode; children: ReactNode; footer?: ReactNode; testId?: string }) {
  return (
    <section className="st-grp" id={`st-${id}`} aria-labelledby={`st-${id}-h`} data-group={id} data-testid={testId}>
      <h1 id={`st-${id}-h`} tabIndex={-1}>
        {title}
      </h1>
      {description && <p className="st-desc">{description}</p>}
      <div className="st-list">{children}</div>
      {footer}
    </section>
  )
}

/**
 * One setting: its name, hint, an optional always-visible warning and a state line on the left, its control on
 * the right. `info` is the longer explanation, kept in a "?" tip beside the name. The tip's own button is
 * described by it; the control is described by the visible lines through their ids.
 */
export function Row({ title, hint, warning, state, info, children, soon, testId, hintMono = false, hintId, warningId, stateId }: { title: ReactNode; hint?: ReactNode; warning?: ReactNode; state?: ReactNode; info?: ReactNode; children?: ReactNode; soon?: boolean; testId?: string; hintMono?: boolean; hintId?: string; warningId?: string; stateId?: string }) {
  return (
    <div className={soon ? 'st-row soon' : 'st-row'} data-testid={testId}>
      <div className="st-text">
        <div className="st-title">
          <b>{title}</b>
          {info && (
            <HelpTip align="start">
              <span className="st-info">{info}</span>
            </HelpTip>
          )}
        </div>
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
        {state && (
          <span id={stateId} className="st-state" data-testid={testId && `${testId}-state`}>
            {state}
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
