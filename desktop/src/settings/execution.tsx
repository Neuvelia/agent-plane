import { useId } from 'react'
import { engineMaxConcurrency, type CapabilityView } from '../capabilities'
import { useI18n } from '../i18n'
import { Button } from '../ui/primitives'
import { useEngine } from '../engine'
import { executionNotices, offersRestart, shownDefault, stepperBounds, type ExecutionNotice } from './executionModel'
import { Row, Stepper } from './parts'
import type { ExecutionSettingsState } from './useExecutionSettings'

/** `agentplane serve`'s own default, used when the report has no value (the desktop then passes no flag). */
export const SERVE_DEFAULT_CONCURRENCY = 2

/**
 * "Default max concurrency" (F2.5i requirement 7): main's saved value, or with
 * none the engine's reported default (F2.5e-AC3), stepping from 1 to this
 * computer's logical cores. A step saves at once; main validates it.
 */
export function ConcurrencyRow({ view, execution }: { view: CapabilityView; execution: ExecutionSettingsState }) {
  const { t } = useI18n()
  const hintId = useId()
  const engineDefault = (view.state === 'loaded' ? engineMaxConcurrency(view.report)?.default : undefined) ?? SERVE_DEFAULT_CONCURRENCY
  const { settings, busy } = execution
  const shown = shownDefault(settings, engineDefault)
  const cores = settings?.cores ?? null
  const hint = cores !== null ? t('settings.concurrencyHint', { cores }) : t('settings.concurrencyHintUnknown')
  return (
    <Row title={t('settings.concurrency')} hint={hint} hintId={hintId} testId="settings-concurrency-row">
      <Stepper value={shown} label={t('settings.concurrency')} testId="settings-concurrency" enabled={stepperBounds(shown, cores, busy || !settings)} onStep={(delta) => execution.step(shown, delta)} busy={busy} describedBy={hintId} />
    </Row>
  )
}

const TONE_CLASS: Record<ExecutionNotice['tone'], string> = { status: 'st-notice', warning: 'st-notice warn', alert: 'st-notice err' }

/** The row's notices (requirement 8), each with a stable test id, and Restart engine while a change is pending. */
export function ConcurrencyNotices({ execution }: { execution: ExecutionSettingsState }) {
  const { t } = useI18n()
  const { down } = useEngine()
  const notices = executionNotices(execution.settings, execution.outcome, execution.loadFailed, down)
  const restart = offersRestart(execution.settings, execution.outcome)
  if (notices.length === 0 && !restart) return null
  return (
    <div className="st-foot" data-testid="concurrency-notices">
      {notices.map((n) => (
        <p key={n.id} className={TONE_CLASS[n.tone]} role={n.tone === 'alert' ? 'alert' : 'status'} data-testid={`concurrency-${n.id}`}>
          {t(n.text, n.params)}
          {n.reason && ` ${t(n.reason)}`}
        </p>
      ))}
      {restart && (
        <div className="st-actions">
          <Button size="sm" onClick={() => !execution.busy && execution.restartEngine()} aria-disabled={execution.busy || undefined} data-testid="concurrency-restart">
            {t('settings.agents.restart')}
          </Button>
          <span className="st-note">{t('settings.agents.restartHint')}</span>
        </div>
      )}
    </div>
  )
}
