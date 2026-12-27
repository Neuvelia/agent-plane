import { useEffect, useMemo, useRef, useState } from 'react'
import { useConnectionReport } from './connection'
import type { RepositoryChoiceState } from './editor/RepositoryChoice'
import type { Op } from './editor/types'
import type { CreateChoice } from './editor/TemplatePicker'
import { formatDateTime } from './i18n'
import type { MessageKey } from './i18n'
import { useI18n } from './i18n/context'
import { useAgentSettings, type RowNotice } from './settings/useAgentSettings'
import { useEngineReport } from './settings/useEngineReport'
import { readyRoot, useListedRepositories } from './repositoryList'
import { chosenCard, setupCards, setupDraft, SETUP_GRAPH_TEXT, SETUP_STEPS, type SetupStep } from './setup'
import { agentsRunOn } from './settings/agentConfig'
import { AgentsStep } from './setupAgentsStep'
import { toolName } from './capabilities'
import { Arrow } from './setupIcons'
import { GraphStep, LanguageSwitch, WelcomeStep } from './setupSteps'
import { readyAgent, templateAgents } from './templateAgent'
import { agentFill, offersRepository, repositoryFill, titleFill } from './templateFill'

// F2.11 first start as three steps in the whole window (ADR-0087): Welcome,
// Connect an agent, First graph. Skip is always in the header, the check never
// blocks Next, and every progress segment jumps to its step. Creating or opening
// a graph, or skipping, ends setup for good.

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

const LABELS: Record<SetupStep, MessageKey> = { welcome: 'setup.step.welcome', agents: 'setup.step.agents', graph: 'setup.step.graph' }

export function Welcome({ onCreate, onOpen, onSkip, lost = false, initialStep = 'welcome' }: WelcomeActions) {
  const { t } = useI18n()
  const [step, setStep] = useState(SETUP_STEPS.indexOf(initialStep))
  const [picked, setPicked] = useState<string | null>(null)
  const check = useCapabilities()
  const agents = useAgentSettings(check.recheck)
  const title = useRef<HTMLHeadingElement>(null)
  const stepHead = useRef<HTMLHeadingElement>(null)
  const moved = useRef(false)
  const name = SETUP_STEPS[step]!

  const report = check.view.state === 'loaded' ? check.view.report : null
  const agent = useMemo(() => readyAgent(templateAgents(report, agents.settings)), [report, agents.settings])
  const cards = useMemo(() => setupCards(report, agent), [report, agent])
  const choice = chosenCard(picked, cards)
  const label = (s: SetupStep) => t(s === 'agents' && report && !agentsRunOn(report.engine.os) ? 'setup.step.agentsWindows' : LABELS[s])
  const repository = useRepositoryChoice(choice)

  // The screen opens on its title; each later step change moves focus to that step's heading.
  useEffect(() => {
    if (!moved.current) title.current?.focus({ preventScroll: true })
    else stepHead.current?.focus({ preventScroll: true })
  }, [step])
  const go = (n: number) => {
    moved.current = true
    setStep(Math.min(SETUP_STEPS.length - 1, Math.max(0, n)))
  }

  const draft = setupDraft(choice)
  const create = () => {
    if (!draft.usable) return
    const title = SETUP_GRAPH_TEXT[choice]!.title
    onCreate(draft.make, [...agentFill(choice, agent), ...(repository?.fill ?? []), ...titleFill(choice, t(title))])
  }
  const last = step === SETUP_STEPS.length - 1

  return (
    <section className="su" data-testid="welcome" data-step={name}>
      <header className="su-bar">
        <h1 ref={title} tabIndex={-1}>
          {t('setup.title', { app: t('app.name') })}
        </h1>
        <nav className="su-prog" aria-label={t('setup.progress')}>
          {SETUP_STEPS.map((s, i) => (
            <button key={s} type="button" className={i < step ? 'done' : i === step ? 'cur' : ''} aria-label={t('setup.stepLabel', { n: i + 1, label: label(s) })} aria-current={i === step ? 'step' : undefined} title={label(s)} onClick={() => go(i)} data-testid={`setup-progress-${s}`}>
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
        <LanguageSwitch />
        <button type="button" className="su-btn ghost" onClick={onSkip} data-testid="welcome-skip">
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
        {name === 'agents' && (
          <AgentsStep
            headRef={stepHead}
            view={check.view}
            settings={agents.settings}
            appVersion={appVersion()}
            onCheck={() => {
              check.recheck()
              agents.reload()
            }}
            onRetry={check.load}
            onConnect={agents.connectFound}
            busy={agents.busy}
            failed={connectFailure(agents.rowNotice)}
            needsRestart={agents.restart === 'failed' || agents.settings?.pending === true}
          />
        )}
        {name === 'graph' && <GraphStep headRef={stepHead} cards={cards} choice={choice} onChoice={setPicked} onOpen={onOpen} repository={repository?.state} agentName={agent ? agentName(t, agent.id) : ''} />}
      </div>
      <footer className="su-foot">
        {step > 0 && (
          <button type="button" className="su-btn" onClick={() => go(step - 1)} data-testid="setup-back">
            {t('setup.back')}
          </button>
        )}
        <span className="su-sp" />
        {last ? (
          <button type="button" className="su-btn pr" onClick={create} disabled={!draft.usable} data-testid="welcome-template">
            {t('setup.create')}
            <Arrow />
          </button>
        ) : (
          <button type="button" className="su-btn pr" onClick={() => go(step + 1)} data-testid="setup-next">
            {t('setup.next')}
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

/** Setup's own words for a connect that did not work: it has no "Choose program" to point to. */
function connectFailure(notice: RowNotice | null): { id: string; key: MessageKey } | null {
  if (!notice) return null
  return { id: notice.id, key: notice.failure === 'not_found' ? 'setup.connect.notFound' : 'setup.connect.failed' }
}

function agentName(t: ReturnType<typeof useI18n>['t'], id: string): string {
  const name = toolName(id)
  return 'key' in name ? t(name.key) : name.raw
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
