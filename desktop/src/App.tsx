import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { listApprovals, listRuns } from './api'
import { ConnectionProvider, useConnectionReport } from './connection'
import { useEngine } from './engine'
import { useStartup } from './startup'
import { revealTiming, StartupLoader } from './ui/startupLoader'
import { EngineNotice } from './ui/engineNotice'
import { Inbox, type InboxSelection } from './inboxView'
import { usePoll } from './hooks'
import { useI18n } from './i18n'
import { EditorScreen } from './editor/EditorScreen'
import { useGraphDocument } from './editor/useGraphDocument'
import { AgentPopover } from './settings/AgentPopover'
import { Settings, type GroupId, type SettingsPane } from './settings'
import { GlobalBar, Sidebar, type NavEntry } from './ui/shell'
import { CommandPalette, isMac, usePaletteRuns, type PaletteCommand } from './ui/CommandPalette'
import { runEntries, SHORTCUTS, shortcutText, type GlobalCommand } from './palette'
import { useGlobalShortcuts } from './useShortcuts'
import { runStatusKey } from './status'
import { AboutDialog, ShortcutsDialog } from './ui/dialogs'
import { ProfileMenu } from './ui/profileMenu'
import type { ChosenGraph } from './types'
import { NewRun } from './NewRun'
import { Approvals, RunsList, type RunsSelection } from './views'
import { RunInspector } from './inspector/RunInspector'
import { markWelcomeDone, welcomeDone } from './capabilities'
import { useSetupCreate } from './setupCreate'
import { Welcome } from './welcome'
import { Projects } from './ui/Projects'
import { RecentRuns } from './sidebarRecent'
import { SidebarStateProvider, useSidebarState } from './sidebarState'

// ADR-0084: a single return destination holds selection hints only. Leaving the
// inspector discards it. Never retain file grants, approvals or streams here.
type RunSource =
  | { name: 'inbox'; selection?: InboxSelection }
  | { name: 'runs'; selection?: RunsSelection }
  | { name: 'approvals'; selected?: string }
  | { name: 'editor' }
type Route = RunSource | { name: 'new'; graph?: ChosenGraph } | { name: 'settings' } | { name: 'run'; id: string; from?: RunSource } | { name: 'welcome' }

export default function App() {
  // Every screen that cannot reach the engine reports here; the global bar says so while any does.
  const [lostSources, setLostSources] = useState<ReadonlySet<string>>(new Set())
  const report = useCallback((source: string, isLost: boolean) => {
    setLostSources((prev) => {
      if (prev.has(source) === isLost) return prev
      const next = new Set(prev)
      if (isLost) next.add(source)
      else next.delete(source)
      return next
    })
  }, [])
  // The first start shows the loader alone; the shell is mounted only once the engine is there, so no
  // screen asks it anything (or says "Connection lost") before that.
  const startup = useStartup()
  const loading = startup === 'waiting' || startup === 'shown' || startup === 'covering'
  return (
    <>
      {!loading && (
        <ConnectionProvider report={report}>
          <SidebarStateProvider>
            <Shell lost={lostSources.size > 0} entering={startup === 'leaving'} />
          </SidebarStateProvider>
        </ConnectionProvider>
      )}
      {startup !== 'done' && <StartupLoader phase={startup} />}
    </>
  )
}

function Shell({ lost, entering }: { lost: boolean; entering: boolean }) {
  const { t } = useI18n()
  // First run (F2.11 requirement 10): the welcome screen until one of its actions is chosen.
  const [route, setRoute] = useState<Route>(() => (welcomeDone() ? { name: 'inbox' } : { name: 'welcome' }))
  const polled = usePoll(listApprovals, 1500)
  const polledRuns = usePoll(listRuns, 3000)
  const pending = polled.data?.length ?? 0
  // The open graph lives here so it survives moving to another screen and back.
  const showEditor = useCallback(() => setRoute({ name: 'editor' }), [])
  const editor = useGraphDocument({ onSaveRefused: showEditor })
  // Settings reports which of its panes shows, for the breadcrumb.
  // Choosing Settings in the sidebar always opens its main pane, also from one of its own panes
  // (`visit`), without remounting it, so a save in flight and a typed draft are kept.
  const [settingsPane, setSettingsPane] = useState<SettingsPane>('general')
  const [settingsVisit, setSettingsVisit] = useState(0)
  /** The group Settings opens at; only the run inspector's Data tab asks for one (Recording). */
  const [settingsGroup, setSettingsGroup] = useState<GroupId | undefined>(undefined)
  // The side menu (ADR-0105): Settings puts its section list there while the menu is open.
  const { collapsed, moving } = useSidebarState()
  const [settingsNav, setSettingsNav] = useState<HTMLElement | null>(null)
  useConnectionReport('badge', polled.status === 'error')
  // A stopped engine is said on every screen, with the one button that brings it back (F2.5 requirement 11).
  const engine = useEngine()
  const offline = lost || engine.down
  // F2.5c: the profile menu's two windows. Their shortcuts (Ctrl or Cmd with , and /) go through
  // the shell's one shortcut listener below (F2.5d useGlobalShortcuts).
  const [dialog, setDialog] = useState<'shortcuts' | 'about' | null>(null)
  const appVersion = typeof window.tarmind?.appVersion === 'string' ? window.tarmind.appVersion : ''

  // After navigating, move focus to the content so keyboard and screen-reader users start there.
  const mainRef = useRef<HTMLElement>(null)
  const first = useRef(true)
  const routeKey = route.name === 'run' ? `run:${route.id}` : route.name === 'new' ? `new:${route.graph?.grant ?? ''}` : route.name
  useLayoutEffect(() => {
    if (first.current) {
      first.current = false
      return
    }
    // The welcome screen moves focus to its own title.
    if (routeKey === 'welcome') return
    // Reset the shared scroller before a screen can target a specific section.
    const main = mainRef.current
    if (main) {
      main.scrollTop = 0
      main.focus({ preventScroll: true })
    }
  }, [routeKey])

  const go = (name: Route['name']) => () => {
    if (name === 'settings') {
      setSettingsGroup(undefined)
      setSettingsPane('general')
      setSettingsVisit((n) => n + 1)
    }
    setRoute({ name } as Route)
  }

  const inspect = (id: string, from: RunSource) => setRoute({ name: 'run', id, from })
  const source = route.name === 'run' ? route.from : undefined
  const returnToSource = source && source.name !== 'runs'
    ? { label: t(`ri.return.${source.name}`), onSelect: () => setRoute(source) }
    : undefined

  const openRecordingSettings = () => {
    go('settings')()
    setSettingsGroup('recording')
  }

  // F2.5d command palette and global shortcuts: they only navigate or open what the shell offers.
  const mac = useMemo(isMac, [])
  // The open palette's session: a new number for every opening (it keys the component and the
  // run read), or null when closed.
  const [palette, setPalette] = useState<number | null>(null)
  const sessions = useRef(0)
  const openPalette = () => {
    if (palette === null) setPalette(++sessions.current)
  }
  const paletteRuns = usePaletteRuns(palette)
  const perform: Record<Exclude<GlobalCommand, 'palette'>, () => void> = {
    newRun: go('new'),
    openGraph: () => {
      setRoute({ name: 'editor' })
      editor.open()
    },
    approvals: go('approvals'),
    settings: go('settings'),
    shortcuts: () => setDialog('shortcuts'),
    inbox: go('inbox'),
  }
  // Setup owns the whole window (ADR-0087): no shortcut leaves it or opens the palette.
  useGlobalShortcuts(mac, (c) => {
    if (route.name === 'welcome') return
    if (c === 'palette') openPalette()
    else perform[c]()
  })
  const statusText = (s: string) => {
    const key = runStatusKey(s)
    return key ? t(key).toLowerCase() : s
  }
  const commands: PaletteCommand[] = [
    { id: 'new-run', group: 'actions', label: t('nav.new'), hint: '', shortcut: SHORTCUTS.newRun, icon: 'play', perform: perform.newRun },
    { id: 'open-graph', group: 'actions', label: t('palette.openGraph'), hint: '', shortcut: SHORTCUTS.openGraph, icon: 'file', perform: perform.openGraph },
    { id: 'approvals', group: 'actions', label: t('palette.reviewApprovals'), hint: pending ? t('palette.waiting', { count: pending }) : '', shortcut: SHORTCUTS.approvals, icon: 'shield', perform: perform.approvals },
    ...runEntries(paletteRuns.runs, statusText).map((e) => ({ ...e, icon: 'play' as const, perform: () => setRoute({ name: 'run', id: e.runId! }) })),
    { id: 'go-inbox', group: 'goto', label: t('nav.inbox'), hint: '', shortcut: SHORTCUTS.inbox, icon: 'home', perform: perform.inbox },
    { id: 'go-runs', group: 'goto', label: t('nav.runs'), hint: '', icon: 'runs', perform: go('runs') },
    { id: 'go-editor', group: 'goto', label: t('nav.editor'), hint: '', icon: 'editor', perform: go('editor') },
    { id: 'go-settings', group: 'goto', label: t('nav.settings'), hint: '', shortcut: SHORTCUTS.settings, icon: 'settings', perform: perform.settings },
  ]
  const main: NavEntry[] = [
    { id: 'inbox', icon: 'home', label: 'nav.inbox', active: route.name === 'inbox', onSelect: go('inbox') },
    { id: 'runs', icon: 'runs', label: 'nav.runs', active: route.name === 'runs' || route.name === 'run', onSelect: go('runs') },
    { id: 'approvals', icon: 'approvals', label: 'nav.approvals', badge: pending, active: route.name === 'approvals', onSelect: go('approvals') },
    { id: 'editor', icon: 'editor', label: 'nav.editor', active: route.name === 'editor', onSelect: go('editor') },
  ]
  const newRun: NavEntry = { id: 'new', icon: 'new', label: 'nav.new', active: route.name === 'new', onSelect: go('new') }
  const footer: NavEntry[] = [{ id: 'settings', icon: 'settings', label: 'nav.settings', active: route.name === 'settings', onSelect: go('settings') }]
  // Surfaces deferred by F2.5a: greyed out, never navigable.
  const deferred: NavEntry[] = [
    { id: 'projects', icon: 'projects', label: 'nav.manageProjects' },
    { id: 'runners', icon: 'runners', label: 'nav.runners' },
    { id: 'docs', icon: 'docs', label: 'nav.docs' },
  ]
  const leaveWelcome = (next: Route, then?: () => void) => () => {
    markWelcomeDone()
    setRoute(next)
    then?.()
  }
  // Setup's Create leaves setup only once a file was chosen; a cancelled dialog stays on setup.
  const createdFromSetup = useCallback(() => {
    markWelcomeDone()
    setRoute({ name: 'editor' })
  }, [])
  const createFromSetup = useSetupCreate(editor, createdFromSetup, showEditor)
  const crumb = route.name === 'approvals' ? t('nav.approvals') : route.name === 'new' ? t('nav.new') : route.name === 'settings' ? t('nav.settings') : route.name === 'editor' ? t('nav.editor') : route.name === 'inbox' ? t('nav.inbox') : t('nav.runs')
  // Setup takes the whole window: no sidebar, profile or global bar, only its own header and footer.
  const setup = route.name === 'welcome'
  const layout = setup ? 'app setup-mode' : route.name === 'editor' ? 'app bleed' : route.name === 'run' ? 'app bleed-run' : 'app'
  const globalBar = !setup && route.name !== 'run' && (route.name !== 'editor' || !editor.doc)
  return (
    // The graph editor (F2.1b) and the run inspector (F2.5g) are full-bleed: their own header row replaces the global bar.
    <div className={`${layout}${collapsed && !setup ? ' side-collapsed' : ''}${moving ? ' side-moving' : ''}${entering ? ' entering' : ''}`} style={entering ? revealTiming : undefined}>
      <a
        className="skip-link"
        href="#content"
        onClick={(e) => {
          e.preventDefault()
          mainRef.current?.focus()
        }}
      >
        {t('a11y.skip')}
      </a>
      {!setup && <Sidebar
        title={crumb}
        sectionsRef={route.name === 'settings' ? setSettingsNav : undefined}
        primary={newRun}
        entries={main}
        projects={<Projects
          runs={polledRuns.status === 'error' ? undefined : polledRuns.data}
          selected={route.name === 'runs' ? route.selection?.filter.repo ?? '' : undefined}
          onSelect={repo => setRoute({ name: 'runs', selection: { filter: { repo, graph: '' }, groupBy: 'none' } })}
        />}
        recent={<RecentRuns runs={polledRuns.data} approvals={polled.status === 'error' ? [] : (polled.data ?? [])} failed={polledRuns.status === 'error'} onOpen={(id) => setRoute({ name: 'run', id })} onAll={go('runs')} />}
        deferred={deferred}
        footer={footer}
        profile={<ProfileMenu appVersion={appVersion} onSettings={go('settings')} onShortcuts={() => setDialog('shortcuts')} onAbout={() => setDialog('about')} />}
      />}
      <div className="col">
        {engine.down && <EngineNotice busy={engine.busy} failed={engine.failed} graphOpen={editor.doc !== null} onRestart={engine.restart} />}
        <p className="sr-only" role="status" data-testid="engine-announce">
          {engine.restored ? t('engine.back') : ''}
        </p>
        {globalBar && (
          <GlobalBar
            starting={engine.starting && !engine.down}
            lost={offline}
            crumbs={[crumb, ...(route.name === 'settings' && settingsPane !== 'general' ? [t(`settings.nav.${settingsPane}`)] : [])]}
            search={{ onOpen: openPalette, keys: shortcutText(SHORTCUTS.palette, mac), ariaKeys: mac ? 'Meta+K' : 'Control+K' }}
          />
        )}
        {globalBar && route.name !== 'settings' && <AgentPopover key={route.name} lost={offline} />}
        <main id="content" ref={mainRef} tabIndex={-1} className={setup ? 'setup-host' : undefined}>
          {route.name === 'inbox' && (
            <Inbox
              onOpenSettings={openRecordingSettings}
              initialSelection={route.selection}
              onOpenRun={(id, selection) => inspect(id, { name: 'inbox', selection })}
              onNewRun={() => setRoute({ name: 'new' })}
              onOpenGraph={(graph) => setRoute({ name: 'new', graph })}
              onAllRuns={go('runs')}
            />
          )}
          {route.name === 'runs' && <RunsList selection={route.selection} onChange={selection => setRoute({ name: 'runs', selection })} onOpen={(id, selection) => inspect(id, { name: 'runs', selection })} />}
          {route.name === 'run' && <RunInspector key={route.id} runId={route.id} returnToSource={returnToSource} onBack={() => setRoute(source?.name === 'runs' ? source : { name: 'runs' })} onRunAgain={go('new')} onOpenEditor={perform.openGraph} onOpenSettings={openRecordingSettings} />}
          {route.name === 'approvals' && <Approvals initialSelected={route.selected} onOpen={(id, selected) => inspect(id, { name: 'approvals', selected })} />}
          {route.name === 'settings' && <Settings visit={settingsVisit} lost={offline} onPaneChange={setSettingsPane} navHost={collapsed ? null : settingsNav} initialGroup={settingsGroup} />}
          {route.name === 'editor' && <EditorScreen g={editor} onRun={(id) => inspect(id, { name: 'editor' })} />}
          {route.name === 'welcome' && <Welcome lost={offline} onCreate={createFromSetup} onOpen={leaveWelcome({ name: 'editor' }, editor.open)} onSkip={leaveWelcome({ name: 'inbox' })} />}
          {route.name === 'new' && <NewRun key={route.graph?.grant ?? ''} initialGraph={route.graph} onStarted={(id) => setRoute({ name: 'run', id })} />}
        </main>
      </div>
      {palette !== null && (
        <CommandPalette
          key={palette}
          commands={commands}
          runs={paletteRuns.status}
          mac={mac}
          // Ctrl/Cmd+K during the exit animation: a fresh palette (new key) opens once this one has closed.
          onClose={(reopen) => setPalette(reopen ? ++sessions.current : null)}
        />
      )}
      {dialog === 'shortcuts' && <ShortcutsDialog onClose={() => setDialog(null)} />}
      {dialog === 'about' && <AboutDialog appVersion={appVersion} onClose={() => setDialog(null)} />}
    </div>
  )
}
