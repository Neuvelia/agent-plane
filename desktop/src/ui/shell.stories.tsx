import type { Meta, StoryObj } from '@storybook/react-vite'
import { useState, type ReactNode } from 'react'
import { Projects } from './Projects'
import { AgentPopover } from '../settings/AgentPopover'
import { configured } from '../storybook/agentFixtures'
import { listApprovals, listRuns } from '../api'
import { usePoll } from '../hooks'
import { RecentRuns } from '../sidebarRecent'
import type { BridgeData } from '../storybook/bridge'
import { allAvailable } from '../storybook/capabilityFixtures'
import { approvalsOf, asRun, demoApprove, demoGraph, demoReject, demoYaml, exhaustedRetries, summaryOf, waitingForHuman } from '../storybook/fixtures'
import type { ApEvent } from '../types'
import { AboutDialog, ShortcutsDialog } from './dialogs'
import { ProfileMenu, type ProfileMenuState } from './profileMenu'
import { GlobalBar, IconRail, Sidebar, TopBar, type NavEntry } from './shell'

const meta: Meta = { title: 'UI/Shell' }
export default meta
type S = StoryObj

const main: NavEntry[] = [
  { id: 'inbox', icon: 'home', label: 'nav.inbox', active: true },
  { id: 'runs', icon: 'runs', label: 'nav.runs' },
  { id: 'approvals', icon: 'approvals', label: 'nav.approvals', badge: 2 },
  { id: 'editor', icon: 'editor', label: 'nav.editor' },
]
const primary: NavEntry = { id: 'new', icon: 'new', label: 'nav.new' }
const deferred: NavEntry[] = [
  { id: 'projects', icon: 'projects', label: 'nav.manageProjects' },
  { id: 'runners', icon: 'runners', label: 'nav.runners' },
  { id: 'docs', icon: 'docs', label: 'nav.docs' },
]
const footer: NavEntry[] = [{ id: 'settings', icon: 'settings', label: 'nav.settings' }]

const summary = (events: ApEvent[], status: string, repo_name?: string) => ({ summary: { ...summaryOf(events, status), repo_name }, graph: demoGraph, yaml: demoYaml, events, ending: 'end' as const })
const frame = (children: ReactNode) => <div style={{ width: 224, height: 'calc(100vh - 16px)', display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)' }}>{children}</div>
export const SidebarWithDeferredEntries: S = { render: () => frame(<Sidebar title="Home" primary={primary} entries={main} deferred={deferred} footer={footer} />) }
// Recent runs come from the run list: newest five, an approval shown as waiting, then "All runs" with the total.
export const SidebarRecentRuns: S = {
  parameters: { bridge: { runs: [summary(waitingForHuman, 'running', 'tarmind'), summary(demoReject, 'failed', 'client'), summary(exhaustedRetries, 'failed', 'tarmind'), summary(asRun(demoApprove, '3b7e1d20-5a4c-4f9e-8c2b-6d1a0e9f7c34'), 'succeeded')], approvals: approvalsOf(waitingForHuman) } satisfies BridgeData },
  render: () => frame(<SidebarWithRecent />),
}
export const SidebarRecentUnavailable: S = { parameters: { bridge: { runs: [], unreachable: true } satisfies BridgeData }, render: () => frame(<SidebarWithRecent />) }
export const SidebarNoRuns: S = { parameters: { bridge: { runs: [] } satisfies BridgeData }, render: () => frame(<SidebarWithRecent />) }

const afterFixtures = new Date(Date.parse(exhaustedRetries[0]!.timestamp) + 3600 * 1000)
function SidebarWithRecent() {
  const [selected, select] = useState('')
  const runs = usePoll(listRuns, 60_000)
  const approvals = usePoll(listApprovals, 60_000)
  return (
    <Sidebar
      title="Home"
      primary={primary}
      entries={main}
      projects={<Projects runs={runs.status === 'error' ? undefined : runs.data} selected={selected} onSelect={select} />}
      recent={<RecentRuns runs={runs.data} approvals={approvals.data ?? []} failed={runs.status === 'error'} onOpen={noop} onAll={() => select('')} nowOverride={afterFixtures} />}
      deferred={deferred}
      footer={footer}
    />
  )
}

const noop = () => undefined
/** The sidebar as the app draws it, with room on the right for the menu and its submenu (F2.5c). */
function WithProfile({ initial }: { initial: ProfileMenuState }) {
  return (
    <div style={{ width: 520, height: 'calc(100vh - 16px)', minHeight: 640, display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)' }}>
      <div style={{ width: 224, flex: 1, display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)' }}>
        <Sidebar title="Home" primary={primary} entries={main} deferred={deferred} footer={footer} profile={<ProfileMenu appVersion="0.14.0" initial={initial} onSettings={noop} onShortcuts={noop} onAbout={noop} />} />
      </div>
    </div>
  )
}
export const Rail: S = { render: () => <div style={{ width: 52, height: 320 }}><IconRail entries={main} /></div> }
function header(props: React.ComponentProps<typeof GlobalBar>): S {
  const bridge: BridgeData = { runs: [], capabilities: { report: allAvailable }, agents: { settings: configured } }
  return {
    parameters: { bridge },
    render: () => <><GlobalBar {...props} /><AgentPopover lost={props.lost} /></>,
  }
}
export const GlobalBarConnected = header({ lost: false })
export const GlobalBarStarting = header({ lost: false, starting: true })
export const GlobalBarLost = header({ lost: true })
export const GlobalBarWithSearch = header({ lost: false, search: { onOpen: noop, keys: 'Ctrl K', ariaKeys: 'Control+K' } })
export const Breadcrumbs: S = { render: () => <TopBar crumbs={['Runs', '4af0e02b']} /> }

// F2.5c profile menu states, one per design state. The light variants pin the theme.
export const ProfileMenuClosed: S = { render: () => <WithProfile initial="closed" /> }
export const ProfileMenuOpen: S = { render: () => <WithProfile initial="open" /> }
export const ProfileMenuAppearance: S = { render: () => <WithProfile initial="appearance" /> }
export const ProfileMenuAppearanceLight: S = { parameters: { theme: 'light' }, render: () => <WithProfile initial="appearance" /> }
export const ProfileMenuOpenLight: S = { parameters: { theme: 'light' }, render: () => <WithProfile initial="open" /> }
// F2.5h: the stories above have no name set (the neutral "Local user" with a person icon); these pin one.
// The long name is cut at 40 characters and ellipsised in the row and the header.
export const ProfileRowNamed: S = { parameters: { profileName: 'Ada Lovelace' }, render: () => <WithProfile initial="closed" /> }
export const ProfileMenuNamed: S = { parameters: { profileName: 'Ada Lovelace' }, render: () => <WithProfile initial="open" /> }
export const ProfileMenuNamedLight: S = { parameters: { theme: 'light', profileName: 'Zoë Żółć' }, render: () => <WithProfile initial="open" /> }
export const ProfileMenuLongName: S = { parameters: { profileName: 'Maximilian-Alexander Featherstonehaugh the Third of Many' }, render: () => <WithProfile initial="open" /> }

const about: BridgeData = { runs: [], capabilities: { report: allAvailable } }
export const KeyboardShortcuts: S = { render: () => <ShortcutsDialog onClose={noop} /> }
export const AboutTarmind: S = { parameters: { bridge: about }, render: () => <AboutDialog appVersion="0.14.0" onClose={noop} /> }
export const AboutEngineUnreachable: S = { parameters: { bridge: { runs: [], unreachable: true } satisfies BridgeData }, render: () => <AboutDialog appVersion="0.14.0" onClose={noop} /> }
export const AboutTarmindLight: S = { parameters: { bridge: about, theme: 'light' }, render: () => <AboutDialog appVersion="0.14.0" onClose={noop} /> }
