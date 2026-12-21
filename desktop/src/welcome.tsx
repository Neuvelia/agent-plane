import { useEffect, useMemo, useRef, useState } from 'react'
import { useConnectionReport } from './connection'
import type { RepositoryChoiceState } from './editor/RepositoryChoice'
import type { Op } from './editor/types'
import type { CreateChoice } from './editor/TemplatePicker'
import { formatDateTime } from './i18n'
import type { MessageKey } from './i18n'
import { useI18n } from './i18n/context'
import { useEngineReport } from './settings/useEngineReport'
import { readyRoot, useListedRepositories } from './repositoryList'
import { BLANK, SETUP_STEPS, setupCards, setupDraft, type SetupStep } from './setup'
import { CapabilityPanel } from './setupCheck'
import { Arrow } from './setupIcons'
import { AgentsStep, GraphStep, StepHead, WelcomeStep } from './setupSteps'
import { offersRepository, repositoryFill } from './templateFill'
import { SUGGESTED } from './templates'

export { CapabilityPanel } from './setupCheck'

// F2.11 welcome screen as the four-step setup of the canvas "Setup, revised":
// Welcome, Check this computer, Agent nodes, First graph. Skip is always in the
// header, the check never blocks Next, and every progress segment jumps to its
// step. Creating or opening a graph, or skipping, marks setup completed.

export interface WelcomeActions {
  /** Create a new graph: Blank (undefined) or a template's draft, with the edits that fill its workspace (F2.13). */
  onCreate: CreateChoice
  onOpen: () => void
  onSkip: () => void
  /** The engine connection is lost; setup hides the global bar, so its header says so instead. */
  lost?: boolean
  /** Step to open on; stories use it, the app starts at the first. */
  initialStep?: SetupStep
}

const LABELS: Record<SetupStep, MessageKey> = { welcome: 'setup.step.welcome', check: 'setup.step.check', agents: 'setup.step.agents', graph: 'setup.step.graph' }
const HINTS: Partial<Record<SetupStep, MessageKey>> = { agents: 'setup.hint.optional', graph: 'setup.hint.graph' }

export function Welcome({ onCreate, onOpen, onSkip, lost = false, initialStep = 'welcome' }: WelcomeActions) {
  const { t } = useI18n()
  const [step, setStep] = useState(SETUP_STEPS.indexOf(initialStep))
  const [choice, setChoice] = useState<string>(SUGGESTED)
  const check = useCapabilities()
  const repository = useRepositoryChoice(choice)
  const title = useRef<HTMLHeadingElement>(null)
  const stepHead = useRef<HTMLHeadingElement>(null)
  const moved = useRef(false)
  const name = SETUP_STEPS[step]!

  // The screen opens on its title; each later step change moves focus to that step's heading.
  useEffect(() => {
    if (!moved.current) title.current?.focus({ preventScroll: true })
    else stepHead.current?.focus({ preventScroll: true })
  }, [step])
  const go = (n: number) => {
    moved.current = true
    setStep(Math.min(SETUP_STEPS.length - 1, Math.max(0, n)))
  }

  const report = check.view.state === 'loaded' ? check.view.report : null
  const cards = useMemo(() => setupCards(report), [report])
  const draft = setupDraft(choice)
  const create = () => {
    if (draft.usable) onCreate(draft.make, repository?.fill ?? [])
  }
  const last = step === SETUP_STEPS.length - 1
  const hint = name === 'check' && check.view.state !== 'loaded' ? 'setup.hint.continue' : HINTS[name]

  return (
    <section className="su" data-testid="welcome" data-step={name}>
      <header className="su-bar">
        <h1 ref={title} tabIndex={-1}>
          {t('setup.title', { app: t('app.name') })}
        </h1>
        <nav className="su-prog" aria-label={t('setup.progress')}>
          {SETUP_STEPS.map((s, i) => (
            <button key={s} type="button" className={i < step ? 'done' : i === step ? 'cur' : ''} aria-label={t('setup.stepLabel', { n: i + 1, label: t(LABELS[s]) })} aria-current={i === step ? 'step' : undefined} title={t(LABELS[s])} onClick={() => go(i)} data-testid={`setup-progress-${s}`}>
              <i>
                <b />
              </i>
            </button>
          ))}
        </nav>
        <span className="su-sp" />
        {lost && (
          <span className="conn bad" role="status" data-testid="setup-connection-lost">
            <span className="dot sm" aria-hidden="true" />
            {t('topbar.lost')}
          </span>
        )}
        <button type="button" className="su-btn ghost" title={t('setup.skipHint')} onClick={onSkip} data-testid="welcome-skip">
          {t('setup.skip')}
        </button>
      </header>
      {/* Outside the keyed stage, so it exists before a check finishes and the finish is announced
          whichever step is open (F2.11 requirement 14). */}
      <p className="sr-only" role="status" aria-live="polite" data-testid="cap-announce">
        {check.announce}
      </p>
      {/* Keyed by step: a new step mounts fresh, so its entrance plays from the start. */}
      <div className="su-stage" key={name}>
        {name === 'welcome' && <WelcomeStep headRef={stepHead} onNext={() => go(1)} />}
        {name === 'check' && (
          <div className="su-col" data-testid="setup-step-check">
            <StepHead n={2} title={t('setup.check.title')} headRef={stepHead} />
            <CapabilityPanel view={check.view} appVersion={appVersion()} onCheck={check.recheck} onRetry={check.load} />
          </div>
        )}
        {name === 'agents' && <AgentsStep headRef={stepHead} />}
        {name === 'graph' && <GraphStep headRef={stepHead} cards={cards} choice={choice} onChoice={setChoice} onOpen={onOpen} repository={repository?.state} />}
      </div>
      <footer className="su-foot">
        {step > 0 && (
          <button type="button" className="su-btn" onClick={() => go(step - 1)} data-testid="setup-back">
            {t('setup.back')}
          </button>
        )}
        <span className="su-sp" />
        {hint && <span className="hint">{t(hint)}</span>}
        {last ? (
          <button type="button" className="su-btn pr" onClick={create} disabled={!draft.usable} data-testid="welcome-template">
            {choice === BLANK ? t('setup.createBlank') : t('setup.create', { name: choice })}
            <Arrow />
          </button>
        ) : (
          <button type="button" className="su-btn pr" onClick={() => go(step + 1)} data-testid="setup-next">
            {t(step === 0 ? 'setup.next.check' : 'setup.next')}
            <Arrow />
          </button>
        )}
      </footer>
    </section>
  )
}

/**
 * The F2.13 repository choice of the last step: offered only for a template with
 * a workspace placeholder (undefined otherwise), "Fill in later" by default, and
 * the edits a chosen ready repository makes to the new draft.
 */
function useRepositoryChoice(choice: string): { state: RepositoryChoiceState; fill: Op[] } | undefined {
  const items = useListedRepositories()
  const [value, setValue] = useState('')
  if (!offersRepository(choice)) return undefined
  return { state: { items, value, onChange: setValue }, fill: repositoryFill(choice, readyRoot(items, value)) }
}

function appVersion(): string {
  return typeof window.agentplane?.appVersion === 'string' ? window.agentplane.appVersion : ''
}

/**
 * The capability report as Welcome uses it: the shared read-and-check hook, plus
 * the announcement of the last finished check. The announcement is built from the
 * raw time in render, so it follows the current language while a language change
 * never re-reads the report; it is empty while a check runs or when none finished.
 */
function useCapabilities() {
  const { t, locale } = useI18n()
  const { view, check, reload } = useEngineReport()
  useConnectionReport('welcome', view.state === 'disconnected')
  const announce = view.state === 'loaded' && !view.refreshing ? t('welcome.checkedAt', { time: formatDateTime(locale, view.report.checked_at) }) : ''
  return { view, announce, load: reload, recheck: check }
}
