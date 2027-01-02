import { AgentPopover } from './AgentPopover'
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type RefObject } from 'react'
import { createPortal } from 'react-dom'
import type { MessageKey } from '../i18n'
import { useI18n } from '../i18n'
import { Icon, type IconName } from '../ui/icons'
import { AboutPane } from './about'
import { AgentsPane } from './agents'
import { BillingLinks } from './billing'
import { EngineGroup, ExecutionGroup, GeneralGroup } from './groups'
import { SoonTag } from './parts'
import { ToastStack } from '../ui/toast'
import { RecordingGroup, useRecording } from './recording'
import { RepositoriesGroup } from './repositories'
import { useAgentSettings } from './useAgentSettings'
import { useEngineReport } from './useEngineReport'
import { useExecutionSettings } from './useExecutionSettings'

export { parseNames } from './recording'

export type GroupId = 'general' | 'repositories' | 'recording' | 'execution' | 'engine'
export type SettingsPane = GroupId | 'agents' | 'about'
type SectionId = SettingsPane | 'secrets' | 'policy'

const sectionIcons: Record<SectionId, IconName> = {
  general: 'settings', repositories: 'projects', recording: 'file', execution: 'play',
  agents: 'editor', engine: 'runners', secrets: 'lock', policy: 'approvals', about: 'docs',
}

type Section = { label: MessageKey } & (
  | { id: SettingsPane; soon?: false }
  | { id: 'secrets' | 'policy'; soon: true }
)

/** The section list, in the design's order. Soon sections stay inert. */
export const SECTIONS: readonly Section[] = [
  { id: 'general', label: 'settings.nav.general' },
  { id: 'repositories', label: 'settings.nav.repositories' },
  { id: 'recording', label: 'settings.nav.recording' },
  { id: 'execution', label: 'settings.nav.execution' },
  { id: 'agents', label: 'settings.nav.agents' },
  { id: 'engine', label: 'settings.nav.engine' },
  { id: 'secrets', label: 'settings.nav.secrets', soon: true },
  { id: 'policy', label: 'settings.nav.policy', soon: true },
  { id: 'about', label: 'settings.nav.about' },
]

// The section list goes into `navHost`, the shell's side menu (ADR-0105); without one, or while
// the menu is collapsed, it stays beside the page.
// Keep pending writes and the recording draft above the individual pages.
export function Settings({ onPaneChange, visit = 0, lost = false, initialGroup, navHost = null }: { onPaneChange?: (pane: SettingsPane) => void; visit?: number; lost?: boolean; initialGroup?: SettingsPane; navHost?: HTMLElement | null }) {
  const { t } = useI18n()
  const [query, setQuery] = useState('')
  const [active, setActive] = useState<SettingsPane>(initialGroup ?? 'general')
  const engine = useEngineReport()
  const recording = useRecording()
  // Agent settings live above the panes so a change in flight survives switching panes;
  // an engine restart reads the capability report again (F2.14 requirement 4).
  const agents = useAgentSettings(engine.reload)
  // Default max concurrency (F2.5i): a restart it caused reads the report and main's agent view again.
  const { reload: reloadEngine } = engine
  const { reload: reloadAgentView } = agents
  const execution = useExecutionSettings(
    useCallback(() => {
      reloadEngine()
      reloadAgentView()
    }, [reloadEngine, reloadAgentView]),
  )
  const root = useRef<HTMLDivElement>(null)
  const nav = useRef<HTMLElement>(null)
  const lastVisit = useRef(visit)
  useLayoutEffect(() => {
    if (visit === lastVisit.current) return
    lastVisit.current = visit
    setQuery('')
    setActive(initialGroup ?? 'general')
  }, [visit, initialGroup])

  useLayoutEffect(() => {
    onPaneChange?.(active)
    const scroller = root.current?.closest('main')
    if (scroller) scroller.scrollTop = 0
    root.current?.querySelector<HTMLElement>('.st-pane [tabindex="-1"]')?.focus({ preventScroll: true })
  }, [active, visit, onPaneChange])

  // The engine came back after the app saw it lost: read the report again.
  const wasLost = useRef(lost)
  const { reload } = engine
  const { reload: reloadAgents } = agents
  useEffect(() => {
    if (wasLost.current && !lost) {
      reload()
      reloadAgents()
    }
    wasLost.current = lost
  }, [lost, reload, reloadAgents])

  // A restart from another pane (Agents) may have applied a pending value: read main's view again.
  const { reload: reloadExecution } = execution
  useEffect(() => {
    if (active === 'execution') reloadExecution()
  }, [active, reloadExecution])

  const sections = SECTIONS.filter(s => t(s.label).toLowerCase().includes(query.trim().toLowerCase()))
  const agentProps = { view: engine.view, lost, onCheck: engine.check, onRetry: engine.reload, agents }
  const markY = useMarker(nav, active, query, navHost)
  const sectionNav = (
    <nav className="st-nav" ref={nav} aria-label={t('settings.nav.label')}>
      {!navHost && <strong>{t('settings.yours')}</strong>}
      <label className="side-search">
        <Icon name="search" size={16} />
        <input type="search" value={query} onChange={event => setQuery(event.target.value)} placeholder={t('settings.findSection')} aria-label={t('settings.findSection')} />
      </label>
      {!sections.length && <span role="status">{t('nav.noMatches')}</span>}
      <span hidden={!sections.some(s => s.id === active)} className="st-nav-mark" aria-hidden="true" style={{ transform: `translateY(${markY}px)` }} />
      {sections.map((s) =>
        !s.soon ? (
          <button key={s.id} type="button" className={s.id === active ? 'on' : undefined} aria-current={s.id === active ? 'true' : undefined} onClick={() => setActive(s.id)} data-testid={`settings-nav-${s.id}`}>
            <Icon name={sectionIcons[s.id]} size={17} />{t(s.label)}
          </button>
        ) : (
          // Same pattern as the sidebar's deferred entries (F2.5a requirement 5):
          // aria-disabled, not focusable, no handler; the Soon tag says why.
          <div key={s.id} className="st-nav-off" aria-disabled="true" data-testid={`settings-nav-${s.id}`}>
            <Icon name={sectionIcons[s.id]} size={17} />
            <span className="st-nav-label">{t(s.label)}</span>
            <SoonTag />
          </div>
        ),
      )}
    </nav>
  )
  return (
    <div className="st" ref={root} data-testid="settings">
      <AgentPopover lost={lost}><AgentsPane {...agentProps} compact /></AgentPopover>
      {navHost ? createPortal(sectionNav, navHost) : sectionNav}
      <div key={active} className="st-pane">
        {active === 'general' && <GeneralGroup />}
        {active === 'repositories' && <RepositoriesGroup lost={lost} />}
        {active === 'recording' && <RecordingGroup recording={recording} />}
        {active === 'execution' && <ExecutionGroup view={engine.view} execution={execution} />}
        {active === 'engine' && <EngineGroup view={engine.view} lost={lost} />}
        {active === 'agents' && (
          <>
            <AgentsPane {...agentProps} />
            <BillingLinks />
          </>
        )}
        {active === 'about' && <AboutPane view={engine.view} lost={lost} />}
      </div>
      <ToastStack toasts={recording.toasts} onDismiss={recording.dismissToast} />
    </div>
  )
}

/** The marker's offset: measured from the active entry, so it follows the real row height and gap. */
function useMarker(nav: RefObject<HTMLElement | null>, active: SectionId, query: string, navHost: HTMLElement | null): number {
  const [y, setY] = useState(0)
  useLayoutEffect(() => {
    const entry = nav.current?.querySelector<HTMLElement>(`[data-testid="settings-nav-${active}"]`)
    if (entry) setY(entry.offsetTop)
  }, [nav, active, query, navHost])
  return y
}
