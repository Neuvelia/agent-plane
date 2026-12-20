import { useEffect, useRef, type KeyboardEvent } from 'react'
import { useI18n } from './i18n/context'
import type { MessageKey } from './i18n'
import type { RunView } from './reducer'
import { cancelControl, type CancelOutcome } from './cancelModel'
import { useRunCancel } from './useRunCancel'

// The Cancel control of a running run (ADR-0079), in the run inspector's bar and
// the Inbox's running item. "Stop run…" asks once; the request is shown as
// pending until cancel_requested and run_finished arrive on the run's stream.
// The control never sets the run's status: once run_finished arrives it is gone.

/** The button classes of the screen the control sits in. */
export interface RunCancelLook {
  /** The destructive action: "Stop run…" and the confirming "Stop run". */
  danger: string
  /** "Keep running" and the disabled pending button. */
  plain: string
}

export interface RunCancelProps {
  runId: string
  /** The run as its events reduce it. */
  run: RunView
  look: RunCancelLook
}

function outcomeMessage(outcome: CancelOutcome): { key: MessageKey; params: Record<string, string> } {
  switch (outcome.kind) {
    case 'finished':
      return { key: 'cancel.outcome.finished', params: { status: outcome.status || '?', reason: outcome.reason || '-' } }
    case 'not_active':
      return { key: 'cancel.outcome.notActive', params: { status: outcome.status || '?' } }
    case 'not_found':
      return { key: 'cancel.outcome.notFound', params: {} }
    case 'unsupported':
      return { key: 'cancel.outcome.unsupported', params: {} }
    case 'not_recorded':
      return { key: 'cancel.outcome.notRecorded', params: {} }
    case 'unreachable':
      return { key: 'cancel.outcome.unreachable', params: {} }
    case 'refused':
      return { key: 'cancel.outcome.refused', params: { code: outcome.code } }
    default:
      return { key: 'cancel.pendingNote', params: { reason: outcome.reason } }
  }
}

/** Escape on a confirmation button steps back, as "Keep running" does. */
const escapeTo = (back: () => void) => (e: KeyboardEvent) => {
  if (e.key === 'Escape') back()
}

function Problem({ outcome }: { outcome: CancelOutcome }) {
  const { t } = useI18n()
  const m = outcomeMessage(outcome)
  return (
    <span className="err run-cancel-note" role="alert" data-testid="run-cancel-problem" data-outcome={outcome.kind}>
      {t(m.key, m.params)}
    </span>
  )
}

export function RunCancel({ runId, run, look }: RunCancelProps) {
  const { t } = useI18n()
  const { phase, ask, back, send } = useRunCancel(runId)
  const control = cancelControl(run, phase)
  const confirmRef = useRef<HTMLButtonElement>(null)
  const offerRef = useRef<HTMLButtonElement>(null)
  // The pressed button is replaced: focus follows to the confirmation, and back to
  // Stop run… when the person steps back or an answer offers it again.
  const previous = useRef(control.kind)
  useEffect(() => {
    if (control.kind === 'confirm') confirmRef.current?.focus()
    else if (control.kind === 'offer' && (previous.current === 'confirm' || previous.current === 'sending')) offerRef.current?.focus()
    previous.current = control.kind
  }, [control.kind])

  switch (control.kind) {
    case 'hidden':
      return null
    case 'offer':
      return (
        <span className="run-cancel" data-testid="run-cancel" data-state="offer">
          {control.problem && <Problem outcome={control.problem} />}
          <button ref={offerRef} type="button" className={look.danger} onClick={ask} data-testid="run-stop">
            {t('ri.stop')}
          </button>
        </span>
      )
    case 'confirm':
      return (
        <span
          className="run-cancel"
          role="group"
          aria-label={t('cancel.confirm.label')}
          data-testid="run-cancel"
          data-state="confirm"
        >
          <span className="run-cancel-note">{t('cancel.confirm.question')}</span>
          <button type="button" className={look.plain} onClick={back} onKeyDown={escapeTo(back)} data-testid="run-stop-keep">
            {t('cancel.confirm.no')}
          </button>
          <button ref={confirmRef} type="button" className={look.danger} onClick={send} onKeyDown={escapeTo(back)} data-testid="run-stop-confirm">
            {t('cancel.confirm.yes')}
          </button>
        </span>
      )
    case 'blocked':
      return (
        <span className="run-cancel" data-testid="run-cancel" data-state="blocked">
          <Problem outcome={control.outcome} />
        </span>
      )
    default: {
      const pending = control.kind === 'pending'
      return (
        <span className="run-cancel" data-testid="run-cancel" data-state={control.kind}>
          <span className="mu run-cancel-note" role="status" data-testid="run-cancel-status">
            {pending ? t('cancel.pendingNote', { reason: control.reason }) : t('cancel.sending')}
          </span>
          <button type="button" className={look.plain} disabled aria-disabled="true" data-testid="run-stop-pending">
            {t('cancel.pending')}
          </button>
        </span>
      )
    }
  }
}
