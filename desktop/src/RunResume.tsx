import { useEffect, useRef, type ReactNode, type RefObject } from 'react'
import { displayText } from './editor/valueText'
import { useI18n } from './i18n'
import { STORE_COMMAND_CODES, refusalKey, type ResumeAvailability, type ResumeOutcome, type UncertainQuestion, type UncertainStep } from './resumeModel'
import { SafeText } from './safeText'
import { Modal } from './ui/dialogs'
import { useRunResume, type ResumePhase, type ResumeRequest } from './useRunResume'

// The Resume control of an interrupted run (F3.3a), in the Inbox detail and the
// run inspector. The engine says whether a resume can be attempted and why it
// is refused. Steps with an unknown result are run again only after the person
// says so in the dialog; approvals are left to the normal approval panel. The
// answer of a request stays on screen while the run's shown status changes.

export interface RunResumeProps {
  runId: string
  /** The run's shown status is interrupted. */
  interrupted: boolean
  /** The engine's answer; absent until it has given one. */
  availability?: ResumeAvailability
  /** Why the engine says the run stopped again, when it does. */
  engineError?: string
  /** The classes of the screen's primary and secondary buttons. */
  look: { primary: string; plain: string }
  /** The run may have moved on: follow it again. */
  onResumed: () => void
  onOpenSettings?: () => void
  onRequest?: (state: ResumeRequest) => void
}

export function RunResume(props: RunResumeProps) {
  const { runId, interrupted, onResumed, onRequest } = props
  const resume = useRunResume(runId, interrupted, onResumed, onRequest)
  const focus = useResumeFocus(resume.phase)
  const content = body(props, resume.phase, resume.send, focus)
  const outcome = resume.phase.kind === 'answered' ? resume.phase.outcome : undefined
  // The question belongs to the interrupted run; it goes once the run moves on.
  const asking = interrupted && resume.phase.kind === 'answered' && !resume.phase.left && outcome?.kind === 'uncertain' ? outcome : undefined
  return (
    <>
      {content && (
        <div className="run-resume" data-testid="run-resume">
          {content}
        </div>
      )}
      {asking && <UncertainDialog question={asking} changed={resume.phase.kind === 'answered' && resume.phase.changed === true} danger={props.look.primary} onClose={resume.dismiss} onConfirm={() => resume.confirm(asking)} />}
    </>
  )
}

interface FocusTargets {
  button: RefObject<HTMLButtonElement | null>
  status: RefObject<HTMLDivElement | null>
}

/** Keeps the keyboard on the control: the button when it is offered again, else what the answer says. */
function useResumeFocus(phase: ResumePhase): FocusTargets {
  const button = useRef<HTMLButtonElement>(null)
  const status = useRef<HTMLDivElement>(null)
  const state = phase.kind === 'answered' ? phase.outcome : phase.kind
  const previous = useRef(state)
  useEffect(() => {
    const was = previous.current
    previous.current = state
    if (was === state || (typeof state !== 'string' && state.kind === 'uncertain')) return
    ;(button.current ?? status.current)?.focus()
  }, [state])
  return { button, status }
}

function body(props: RunResumeProps, phase: ResumePhase, send: () => void, focus: FocusTargets): ReactNode {
  const outcome = phase.kind === 'answered' ? phase.outcome : undefined
  // Interrupted again after it was running: an accepted resume is over.
  const again = phase.kind === 'answered' && phase.left && props.interrupted
  if (outcome?.kind === 'accepted' && !again) return <Accepted warnings={outcome.warnings} status={focus.status} />
  const available = props.interrupted ? props.availability : undefined
  if (phase.kind === 'sending' || available?.available) return <Offer {...props} phase={phase} send={send} button={focus.button} />
  const problem = outcome && outcome.kind !== 'accepted' && outcome.kind !== 'uncertain' ? outcome : undefined
  if (!available && !problem) return null
  return (
    <div ref={focus.status} tabIndex={-1}>
      {available && <Unavailable {...props} />}
      {problem && <Problem outcome={problem} />}
    </div>
  )
}

function Accepted({ warnings, status }: { warnings: string[]; status: RefObject<HTMLDivElement | null> }) {
  const { t } = useI18n()
  return (
    <div ref={status} tabIndex={-1} role="status" data-testid="run-resume-accepted">
      <p>{t(warnings.length > 0 ? 'resume.warnings' : 'resume.accepted')}</p>
      {warnings.length > 0 && (
        <ul data-testid="run-resume-warnings">
          {warnings.map((w) => (
            <li key={w}>
              <SafeText text={w} />
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

function Unavailable({ availability, look, onOpenSettings }: RunResumeProps) {
  const { t } = useI18n()
  const reason = availability?.reason ?? 'unreadable'
  return (
    <div data-testid="run-resume-unavailable" data-reason={reason}>
      <p>{t(`resume.unavailable.${reason}`)}</p>
      {reason === 'not_resumable' && onOpenSettings && (
        <button type="button" className={look.plain} onClick={onOpenSettings} data-testid="run-resume-settings">
          {t('resume.openSettings')}
        </button>
      )}
    </div>
  )
}

function Offer({ look, engineError, phase, send, button }: RunResumeProps & { phase: ResumePhase; send: () => void; button: FocusTargets['button'] }) {
  const { t } = useI18n()
  const sending = phase.kind === 'sending'
  return (
    <>
      <div className="run-resume-row">
        <button ref={button} type="button" className={look.primary} onClick={send} aria-disabled={sending || undefined} data-testid="run-resume-button">
          {t(sending ? 'resume.sending' : 'resume.button')}
        </button>
        <p className="mu">{t('resume.hint')}</p>
      </div>
      {engineError && (
        <p className="mu" data-testid="run-resume-engine-error">
          <SafeText text={engineError} />
        </p>
      )}
      {phase.kind === 'answered' && (phase.outcome.kind === 'refused' || phase.outcome.kind === 'unreachable') && <Problem outcome={phase.outcome} />}
    </>
  )
}

function Problem({ outcome }: { outcome: Extract<ResumeOutcome, { kind: 'refused' | 'unreachable' }> }) {
  const { t } = useI18n()
  if (outcome.kind === 'unreachable')
    return (
      <p className="err" role="alert" data-testid="run-resume-problem">
        {t('resume.unreachable')}
      </p>
    )
  return (
    <div role="alert" data-testid="run-resume-problem" data-code={outcome.code}>
      <p className="err">{t(refusalKey(outcome.code))}</p>
      {outcome.details.length > 0 && (
        <ul>
          {outcome.details.map((line) => (
            <li key={line} className="mono">
              <SafeText text={line} />
            </li>
          ))}
        </ul>
      )}
      <p className="mu run-resume-engine">
        {t('resume.engine')} <SafeText text={outcome.message} />
      </p>
      {STORE_COMMAND_CODES.includes(outcome.code) && (
        <p className="mu" data-testid="run-resume-store">
          {t('resume.store')}
        </p>
      )}
    </div>
  )
}

/** Closing, by Escape, the button or the backdrop, sends nothing; focus starts there. */
function UncertainDialog({ question, changed, danger, onClose, onConfirm }: { question: UncertainQuestion; changed: boolean; danger: string; onClose: () => void; onConfirm: () => void }) {
  const { t } = useI18n()
  const { nodes, steps } = question
  const deletes = steps.some((s) => s.deletesWorktree)
  return (
    <Modal
      title={t('resume.confirm.title')}
      titleId="resume-confirm-title"
      testId="resume-confirm"
      closeLabel={t('resume.confirm.no')}
      onClose={onClose}
      actions={
        <button type="button" className={danger} onClick={onConfirm} data-testid="resume-confirm-yes">
          {t(deletes ? 'resume.confirm.yesDelete' : 'resume.confirm.yes')}
        </button>
      }
    >
      {changed && (
        <p className="err" role="alert" data-testid="resume-confirm-changed">
          {t('resume.confirm.changed')}
        </p>
      )}
      <p className="modal-note">{t('resume.confirm.body')}</p>
      <ul data-testid="resume-confirm-nodes">
        {nodes.map((n) => (
          <li key={n}>
            <span className="mono">{displayText(n)}</span>
            <StepEffects step={steps.find((s) => s.node === n)} />
          </li>
        ))}
      </ul>
    </Modal>
  )
}

function StepEffects({ step }: { step?: UncertainStep }) {
  const { t } = useI18n()
  return (
    <>
      {step?.deletesWorktree && (
        <p className="err">
          {t('resume.confirm.deletes')} <span className="mono">{displayText(step.deletesWorktree)}</span>
        </p>
      )}
      {step?.decision && <p className="mu">{t('resume.confirm.decided', { decision: displayText(step.decision) })}</p>}
    </>
  )
}
