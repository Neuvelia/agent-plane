import { useCallback, useEffect, useLayoutEffect, useRef, useState, type RefObject } from 'react'
import type { MessageKey } from '../i18n'
import { useI18n } from '../i18n'
import { Icon, type IconName } from '../ui/icons'
import { AboutPane } from './about'
import { activeGroup, isAtEnd } from './activeGroup'
import { AgentsPane } from './agents'
import { EngineGroup, ExecutionGroup, GeneralGroup } from './groups'
import { SoonTag } from './parts'
import { RecordingGroup, useRecording } from './recording'
import { RepositoriesGroup } from './repositories'
import { useAgentSettings } from './useAgentSettings'
import { useEngineReport } from './useEngineReport'
import { useExecutionSettings } from './useExecutionSettings'

export { parseNames } from './recording'

// F2.5f: the Settings screen of the design canvas. A section list on the left;
// General, Recording, Execution and Engine are groups of one scrolling page,
// Agents and About are panes of their own. Preferences stay where they are
// held (theme and name in the renderer, recording in Electron main); nothing here
// schedules, retries or decides run state.

export type SettingsPane = 'main' | 'agents' | 'about'
export type GroupId = 'general' | 'repositories' | 'recording' | 'execution' | 'engine'
type SectionId = GroupId | 'agents' | 'about' | 'secrets' | 'policy'

const sectionIcons: Record<SectionId, IconName> = {
  general: 'settings', repositories: 'projects', recording: 'file', execution: 'play',
  agents: 'editor', engine: 'runners', secrets: 'lock', policy: 'approvals', about: 'docs',
}

interface Section {
  id: SectionId
  label: MessageKey
  pane?: SettingsPane
}

/** The section list, in the design's order. A section without a pane is not built yet ("Soon"). */
export const SECTIONS: readonly Section[] = [
  { id: 'general', label: 'settings.nav.general', pane: 'main' },
  { id: 'repositories', label: 'settings.nav.repositories', pane: 'main' },
  { id: 'recording', label: 'settings.nav.recording', pane: 'main' },
  { id: 'execution', label: 'settings.nav.execution', pane: 'main' },
  { id: 'agents', label: 'settings.nav.agents', pane: 'agents' },
  { id: 'engine', label: 'settings.nav.engine', pane: 'main' },
  { id: 'secrets', label: 'settings.nav.secrets' },
  { id: 'policy', label: 'settings.nav.policy' },
  { id: 'about', label: 'settings.nav.about', pane: 'about' },
]

const reducedMotion = () => typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches

/**
 * `visit` changes when Settings is chosen again in the sidebar: the main pane
 * opens, without remounting, so a save in flight and a typed draft are kept.
 * `initialGroup` scrolls a freshly opened Settings to that group.
 */
export function Settings({ onPaneChange, visit = 0, lost = false, initialGroup }: { onPaneChange?: (pane: SettingsPane) => void; visit?: number; lost?: boolean; initialGroup?: GroupId }) {
  const { t } = useI18n()
  const [query, setQuery] = useState('')
  const [pane, setPane] = useState<SettingsPane>('main')
  // Opened for one group (e.g. Recording from the run inspector's Data tab): scroll to it once.
  const [active, setActive] = useState<SectionId>(initialGroup ?? 'general')
  const [target, setTarget] = useState<GroupId | null>(initialGroup ?? null)
  const [ring, setRing] = useState<{ id: GroupId; n: number } | null>(null)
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
  const spyLock = useRef(0)
  const root = useRef<HTMLDivElement>(null)
  const nav = useRef<HTMLElement>(null)

  const show = useCallback(
    (next: SettingsPane) => {
      setPane(next)
      setRing(null)
      onPaneChange?.(next)
      // The page scrolls inside the app's main area: a new pane starts at its heading.
      root.current?.scrollIntoView?.({ block: 'start' })
    },
    [onPaneChange],
  )

  const select = (s: Section) => {
    if (!s.pane) return
    setActive(s.id)
    if (s.pane !== pane) show(s.pane)
    if (s.pane === 'main') setTarget(s.id as GroupId)
  }

  const lastVisit = useRef(visit)
  useEffect(() => {
    if (visit === lastVisit.current) return
    lastVisit.current = visit
    setQuery('')
    setActive('general')
    show('main')
  }, [visit, show])

  // Scroll to the chosen group after the main pane is on screen, move focus to
  // its heading (so a screen reader says where it landed) and ring it once.
  // Under reduced motion the jump is instant and there is no ring.
  useEffect(() => {
    if (!target || pane !== 'main') return
    const still = reducedMotion()
    spyLock.current = performance.now() + 800
    document.getElementById(`st-${target}`)?.scrollIntoView({ behavior: still ? 'auto' : 'smooth', block: 'start' })
    document.getElementById(`st-${target}-h`)?.focus({ preventScroll: true })
    setTarget(null)
    if (!still) setRing((r) => ({ id: target, n: (r?.n ?? 0) + 1 }))
  }, [target, pane])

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
    if (pane === 'main') reloadExecution()
  }, [pane, reloadExecution])

  useScrollSpy(pane === 'main', spyLock, setActive)
  const sections = SECTIONS.filter(s => t(s.label).toLowerCase().includes(query.trim().toLowerCase()))
  const markY = useMarker(nav, active, query)
  const endRing = useCallback(() => setRing(null), [])
  const groupProps = (id: GroupId) => ({ ring: ring?.id === id ? ring.n : null, onRingEnd: endRing })

  return (
    <div className="st" ref={root} data-testid="settings">
      <nav className="st-nav" ref={nav} aria-label={t('settings.nav.label')}>
        <strong>{t('settings.yours')}</strong>
        <label className="side-search">
          <Icon name="search" size={16} />
          <input type="search" value={query} onChange={event => setQuery(event.target.value)} placeholder={t('settings.findSection')} aria-label={t('settings.findSection')} />
        </label>
        {!sections.length && <span role="status">{t('nav.noMatches')}</span>}
        <span hidden={!sections.some(s => s.id === active)} className="st-nav-mark" aria-hidden="true" style={{ transform: `translateY(${markY}px)` }} />
        {sections.map((s) =>
          s.pane ? (
            <button key={s.id} type="button" className={s.id === active ? 'on' : undefined} aria-current={s.id === active ? 'true' : undefined} onClick={() => select(s)} data-testid={`settings-nav-${s.id}`}>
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
      <div key={pane} className="st-pane">
        {pane === 'main' && (
          <div className="st-body">
            <h1 className="sr-only">{t('settings.title')}</h1>
            <GeneralGroup {...groupProps('general')} />
            <RepositoriesGroup {...groupProps('repositories')} lost={lost} />
            <RecordingGroup recording={recording} {...groupProps('recording')} />
            <ExecutionGroup view={engine.view} execution={execution} {...groupProps('execution')} />
            <EngineGroup view={engine.view} lost={lost} {...groupProps('engine')} />
          </div>
        )}
        {pane === 'agents' && <AgentsPane view={engine.view} lost={lost} onCheck={engine.check} onRetry={engine.reload} agents={agents} />}
        {pane === 'about' && <AboutPane view={engine.view} lost={lost} />}
      </div>
    </div>
  )
}

/** The marker's offset: measured from the active entry, so it follows the real row height and gap. */
function useMarker(nav: RefObject<HTMLElement | null>, active: SectionId, query: string): number {
  const [y, setY] = useState(0)
  useLayoutEffect(() => {
    const entry = nav.current?.querySelector<HTMLElement>(`[data-testid="settings-nav-${active}"]`)
    if (entry) setY(entry.offsetTop)
  }, [nav, active, query])
  return y
}

/**
 * While the main pane shows, the visible group nearest the top of the view is
 * the active section; at the end of the page, the last group in view (see
 * `activeGroup`). Positions are read when the observer reports or the page
 * scrolls, not when a group first crossed, so they are current. Paused briefly
 * after a click so a smooth scroll does not flicker through the groups it
 * passes. Without IntersectionObserver it does nothing.
 */
function useScrollSpy(enabled: boolean, lock: RefObject<number>, setActive: (id: SectionId) => void) {
  useEffect(() => {
    if (!enabled || typeof IntersectionObserver === 'undefined') return
    const groups = [...document.querySelectorAll<HTMLElement>('.st [data-group]')]
    const scroller = document.getElementById('content')
    const inBand = new Set<HTMLElement>()
    const update = () => {
      if (performance.now() < (lock.current ?? 0)) return
      const atEnd = scroller !== null && isAtEnd(scroller)
      const shown = atEnd ? groups.filter((g) => inViewport(g, scroller)) : groups.filter((g) => inBand.has(g))
      const id = activeGroup(
        shown.map((g) => ({ id: (g.dataset.group ?? 'general') as SectionId, top: g.getBoundingClientRect().top })),
        atEnd,
      )
      if (id) setActive(id)
    }
    const observer = new IntersectionObserver(
      (entries) => {
        for (const e of entries) {
          if (e.isIntersecting) inBand.add(e.target as HTMLElement)
          else inBand.delete(e.target as HTMLElement)
        }
        update()
      },
      { rootMargin: '0px 0px -55% 0px' },
    )
    groups.forEach((g) => observer.observe(g))
    scroller?.addEventListener('scroll', update, { passive: true })
    return () => {
      observer.disconnect()
      scroller?.removeEventListener('scroll', update)
    }
  }, [enabled, lock, setActive])
}

function inViewport(group: HTMLElement, scroller: HTMLElement): boolean {
  const g = group.getBoundingClientRect()
  const view = scroller.getBoundingClientRect()
  return g.bottom > view.top && g.top < view.bottom
}
