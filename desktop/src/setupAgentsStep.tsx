import { Icon } from './ui/icons'
import { useId, useState, type ReactNode, type RefObject } from 'react'
import { toolName, type CapabilityReport, type CapabilityView } from './capabilities'
import { copyDisplayed } from './clipboard'
import type { MessageKey } from './i18n'
import { useI18n } from './i18n'
import { diagnosticsText } from './settings/about'
import { agentsRunOn } from './settings/agentConfig'
import { AGENT_GUIDES, agentStates, foldAgents, partProblems, type AgentAction, type AgentState } from './setupAgents'
import { StepHead } from './setupSteps'
import type { AgentSettings } from './types'

// Setup step 2, "Connect your AI agent": one row per agent with its state and
// one action. How to install opens inside the row; the app runs no command,
// downloads nothing and opens no web page.

export interface AgentsStepProps {
  headRef: RefObject<HTMLHeadingElement | null>
  view: CapabilityView
  settings: AgentSettings | null
  appVersion: string
  onCheck: () => void
  onRetry: () => void
  /** Connects an agent found on this computer; main asks the person to confirm the program (ADR-0088). */
  onConnect: (id: string) => void
  busy: boolean
  /** Why the last connect of one agent did not work. */
  failed: { id: string; key: MessageKey } | null
  /** The choice is saved but the part that runs graphs has not restarted with it yet. */
  needsRestart: boolean
}

export function AgentsStep(p: AgentsStepProps) {
  const { t } = useI18n()
  // Where agents do not run, nothing on this step invites to connect one.
  const none = p.view.state === 'loaded' && !agentsRunOn(p.view.report.engine.os)
  return (
    <div className="su-col" data-testid="setup-step-agents">
      <StepHead n={2} title={t(none ? 'setup.agents.windowsTitle' : 'setup.agents.title')} sub={none ? undefined : t('setup.agents.sub')} headRef={p.headRef} />
      <Body {...p} />
      {p.needsRestart && (
        <p className="su-part" role="status" data-testid="setup-needs-restart">
          {t('setup.connect.restart')}
        </p>
      )}
    </div>
  )
}

function Body(p: AgentsStepProps) {
  const { t } = useI18n()
  const { view } = p
  if (view.state === 'loading') {
    return (
      <p className="su-wait" data-testid="setup-checking">
        <Icon name="running" size={18} className="su-spin" />
        {t('setup.agents.checking')}
      </p>
    )
  }
  if (view.state === 'failed' || view.state === 'disconnected') {
    return (
      <div className="su-fail" data-testid={view.state === 'failed' ? 'cap-failed' : 'cap-disconnected'}>
        <p role="alert">{view.state === 'failed' ? t('setup.agents.failed') : t('setup.agents.lost')}</p>
        <button type="button" className="su-btn" onClick={p.onRetry} data-testid="cap-retry">
          {t('state.retry')}
        </button>
      </div>
    )
  }
  const { report } = view
  return (
    <>
      {agentsRunOn(report.engine.os) ? <Agents {...p} report={report} /> : <p className="su-calm" data-testid="setup-no-agents">{t('setup.agents.windows')}</p>}
      {partProblems(report).map((key) => (
        <p key={key} className="su-part" data-testid="setup-part">
          {t(key)}
        </p>
      ))}
      <Technical report={report} appVersion={p.appVersion} />
    </>
  )
}

function Agents(p: AgentsStepProps & { report: CapabilityReport }) {
  const { t } = useI18n()
  const { shown, folded } = foldAgents(agentStates(p.report, p.settings))
  const row = (s: AgentState) => <AgentRowView key={s.id} state={s} {...p} />
  return (
    <div className="su-agents">
      <ul className="su-rows" aria-label={t('setup.agents.list')} data-testid="setup-agent-list">
        {shown.map(row)}
      </ul>
      {folded.length > 0 && (
        <details className="su-more" data-testid="setup-other-agents">
          <summary>{t('setup.agents.others')}</summary>
          <ul className="su-rows">{folded.map(row)}</ul>
        </details>
      )}
    </div>
  )
}

const ACTION_KEY = {
  connect: 'setup.action.connect',
  reconnect: 'setup.action.reconnect',
  install: 'setup.action.install',
  update: 'setup.action.update',
  key: 'setup.action.key',
  model: 'setup.action.model',
  check: 'welcome.check',
} as const

function statusText(t: ReturnType<typeof useI18n>['t'], s: AgentState): string {
  if (s.kind === 'connected') return s.version ? t('setup.state.connectedVersion', { version: s.version }) : t('setup.state.connected')
  if (s.kind === 'installed') return t('setup.state.installed')
  if (s.kind === 'missing') return t('setup.state.missing')
  if (s.kind === 'no_key') return t('setup.state.noKey')
  return t(s.problem)
}

function AgentRowView({ state, onCheck, onConnect, busy, failed }: AgentsStepProps & { state: AgentState }) {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  const panel = useId()
  const nameId = useId()
  const name = toolName(state.id)
  const label = 'key' in name ? t(name.key) : name.raw
  const action: AgentAction | null = state.action
  const opens = action === 'install' || action === 'update' || action === 'key' || action === 'model'
  const connects = action === 'connect' || action === 'reconnect'
  const run = () => {
    if (opens) setOpen((v) => !v)
    else if (action === 'check') onCheck()
    else if (!busy) onConnect(state.id)
  }
  return (
    <li className="su-agent" data-testid={`setup-agent-${state.id}`} data-state={state.kind}>
      <div className="hd">
        <b id={nameId}>{label}</b>
        <span className={`stt ${state.kind === 'connected' ? 'su-ok' : state.kind === 'no_key' || state.kind === 'problem' ? 'su-wn' : 'su-mu'}`} data-testid="setup-agent-status">
          {statusText(t, state)}
        </span>
        {action && (
          <button type="button" className={`su-btn${connects ? ' pr' : ''}`} onClick={run} aria-expanded={opens ? open : undefined} aria-controls={opens && open ? panel : undefined} aria-disabled={(connects && busy) || undefined} aria-describedby={nameId} data-testid={`setup-agent-action-${state.id}`}>
            {t(ACTION_KEY[action])}
          </button>
        )}
      </div>
      {failed?.id === state.id && (
        <p className="su-notice" role="alert" data-testid={`setup-agent-failed-${state.id}`}>
          {t(failed.key)}
        </p>
      )}
      {opens && open && (
        <div className="su-help" id={panel} data-testid={`setup-agent-help-${state.id}`}>
          <Help id={state.id} name={label} action={action} keyName={state.kind === 'no_key' ? state.name : undefined} onCheck={onCheck} />
        </div>
      )}
    </li>
  )
}

function Help({ id, name, action, keyName, onCheck }: { id: string; name: string; action: AgentAction; keyName?: string; onCheck: () => void }) {
  const { t } = useI18n()
  const guide = AGENT_GUIDES[id]
  const check = (
    <button type="button" className="su-btn" onClick={onCheck} data-testid={`setup-agent-check-${id}`}>
      {t('welcome.check')}
    </button>
  )
  if (action === 'model') return <p>{t('setup.help.model')}</p>
  if (action === 'key') {
    return (
      <>
        {guide && <p>{t(guide.signIn)}</p>}
        <p>{t('setup.help.keyWhere')}</p>
        {keyName && <Command text={`export ${keyName}=…`} />}
        <p>{t('setup.help.keyThen')}</p>
      </>
    )
  }
  return (
    <>
      {guide?.install ? (
        <>
          <p>{t('setup.help.run')}</p>
          <Command text={guide.install} />
        </>
      ) : (
        <>
          <p>{t('setup.help.noCommand', { name })}</p>
          <p>{t('setup.help.standalone')}</p>
        </>
      )}
      {guide && <p>{t(guide.signIn)}</p>}
      {check}
    </>
  )
}

/** A command with Copy. The clipboard is written only inside the click. */
function Command({ text }: { text: string }) {
  const { t } = useI18n()
  return (
    <div className="su-cmd">
      <code>{text}</code>
      <Copy text={text} label={t('setup.copyCommand')} />
    </div>
  )
}

function Copy({ text, label, children }: { text: string; label: string; children?: ReactNode }) {
  const { t } = useI18n()
  const [copied, setCopied] = useState<'' | 'ok' | 'failed'>('')
  const copy = () => void copyDisplayed(text).then((ok) => setCopied(ok ? 'ok' : 'failed'))
  return (
    <>
      <button type="button" className="su-btn" onClick={copy} aria-label={label} data-testid="setup-copy">
        {children ?? t('setup.copy')}
      </button>
      <span className="su-copied" role="status" aria-live="polite">
        {copied === 'ok' ? t('editor.edgeValue.copied') : copied === 'failed' ? t('editor.edgeValue.copyFailed') : ''}
      </span>
    </>
  )
}

/** The full report, closed, so a problem can still be reported: versions and statuses, never a path or a value. */
function Technical({ report, appVersion }: { report: CapabilityReport; appVersion: string }) {
  const { t } = useI18n()
  const text = diagnosticsText(appVersion, report)
  return (
    <details className="su-more su-tech" data-testid="setup-technical">
      <summary>{t('setup.technical')}</summary>
      <pre data-testid="setup-technical-text">{text}</pre>
      <Copy text={text} label={t('setup.copyTechnical')} />
    </details>
  )
}
