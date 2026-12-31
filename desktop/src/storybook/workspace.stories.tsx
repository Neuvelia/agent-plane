import type { Meta, StoryObj } from '@storybook/react-vite'
import { expect, userEvent, waitFor, within } from 'storybook/test'
import App from '../App'
import { markWelcomeDone } from '../capabilities'
import type { OpenResponse, ValidateResponse } from '../editor/types'
import opened from '../../test/fixtures/graph-open-editor-v2-error.json'
import validated from '../../test/fixtures/graph-validate-editor-v2-error.json'
import { configured, found } from './agentFixtures'
import type { BridgeData, BridgeRun } from './bridge'
import { allAvailable, codexFoundOnPath } from './capabilityFixtures'
import { asRun, demoApprove, demoGraph, demoYaml, summaryOf } from './fixtures'

const history = (index: number, repo_name?: string, repo_id?: string): BridgeRun => {
  const events = asRun(demoApprove, `3b7e1d20-5a4c-4f9e-8c2b-6d1a0e9f7c3${index}`)
  return { summary: { ...summaryOf(events, 'succeeded'), repo_name, repo_id }, graph: demoGraph, yaml: demoYaml, events, ending: 'end' }
}
const bridge: BridgeData = {
  runs: [history(1, 'tarmind'), history(2, 'client', 'aa1111'), history(3, 'client', 'bb2222'), history(4), history(5, 'desktop-integration-tests-and-fixtures')],
  capabilities: { report: allAvailable },
  agents: { settings: configured },
  graph: { opened: opened as unknown as OpenResponse, validate: () => validated as unknown as ValidateResponse },
}
const meta: Meta = {
  title: 'UI/Workspace',
  parameters: { bleed: true, bridge },
  beforeEach: () => { markWelcomeDone() },
  render: () => <div style={{ flex: 1, minWidth: 0 }}><App /></div>,
}
export default meta
type S = StoryObj
type Play = NonNullable<S['play']>

const select = async (root: HTMLElement, id: string) => (await within(root).findByTestId(id)).click()

// F2.5j-AC1: exercise the actual route, including two checkouts with the same name.
export const Projects: S = {}
export const ProjectSelected: S = {
  play: async ({ canvasElement: root }) => {
    const canvas = within(root)
    const project = await canvas.findByRole('button', { name: 'client (bb2222)' })
    project.click()
    await waitFor(() => expect(canvas.getByTestId('runs-filter-repo')).toHaveValue('id:bb2222'))
    await expect(project).toHaveAttribute('aria-pressed', 'true')
    await expect(canvas.getAllByTestId('run-open')).toHaveLength(1)
  },
}
function searchProjects(query: string, matches: number): Play {
  return async ({ canvasElement: root }) => {
    const canvas = within(root)
    await userEvent.type(await canvas.findByPlaceholderText('Find project'), query)
    await waitFor(() => expect(root.querySelectorAll('.projects bdi')).toHaveLength(matches))
    if (!matches) await canvas.findByText('No matches')
  }
}
export const ProjectSearch: S = { play: searchProjects('CLIENT', 2) }
export const ProjectNoResults: S = { play: searchProjects('unknown', 0) }
export const ProjectsEmpty: S = {
  parameters: { bridge: { runs: [] } },
  play: async ({ canvasElement }) => { await within(canvasElement).findByText('No runs yet.') },
}
export const ProjectsUnavailable: S = {
  parameters: { bridge: { unreachable: true } },
  play: async ({ canvasElement }) => { await within(canvasElement).findByText('Runs could not be read.') },
}

// Keep keyboard focus on the icon. Browser smoke also drives real pointer hover.
function tooltip(id: string): S {
  return { play: async ({ canvasElement }) => (await within(canvasElement).findByTestId(id)).focus() }
}
export const NavigationTooltip = tooltip('nav-inbox')
export const SettingsTooltip = tooltip('nav-settings')
export const ProfileTooltip = tooltip('profile')

function header(route: string, target = '.global-bar', action?: string): S {
  return {
    play: async ({ canvasElement: root }) => {
      await select(root, 'nav-' + route)
      if (action) (await within(root).findAllByTestId(action))[0]!.click()
      await waitFor(() => {
        const bar = root.querySelector<HTMLElement>(target)!
        const projects = root.querySelector<HTMLElement>('.side-context')!
        expect(bar.getBoundingClientRect().bottom).toBe(projects.getBoundingClientRect().top)
        expect(getComputedStyle(bar).backgroundColor).toBe(getComputedStyle(root.querySelector('.side')!).backgroundColor)
      })
    },
  }
}
export const HeaderInbox = header('inbox')
export const HeaderRuns = header('runs')
export const HeaderNewRun = header('new')
export const HeaderApprovals = header('approvals')
export const HeaderSettings = header('settings')
export const HeaderEditorEmpty = header('editor')
export const HeaderEditor = header('editor', '.er-bar', 'editor-open')
export const HeaderInspector = header('runs', '.ri-bar', 'run-open')
export const HeaderEditorWrapped: S = {
  ...HeaderEditor,
  render: () => <div style={{ width: 'min(940px, 100%)' }}><App /></div>,
}

export const SettingsSectionSearch: S = {
  play: async ({ canvasElement: root }) => {
    await select(root, 'nav-settings')
    const canvas = within(root)
    await userEvent.type(await canvas.findByPlaceholderText('Search sections'), 'record')
    await select(root, 'settings-nav-recording')
    await canvas.findByTestId('values-record')
    await expect(root.querySelectorAll('.st-nav button')).toHaveLength(1)
    await expect(root.querySelectorAll('.st-pane h1')).toHaveLength(1)
    await expect(canvas.queryByTestId('settings-application')).toBeNull()
  },
}

function adapters(data: Partial<BridgeData>, outcome: string, actions: string[] = []): S {
  return {
    parameters: { bridge: data },
    play: async ({ canvasElement: root }) => {
      await select(root, 'connection-indicator')
      const panel = await within(root).findByRole('dialog', { name: 'Agents' })
      for (const id of actions) {
        if (id === 'expand') (await within(panel).findByRole('button', { name: 'Codex' })).click()
        else await select(panel, id)
      }
      await expect(await within(panel).findByTestId(outcome)).toBeVisible()
      if (outcome === 'agents-restart-applied') {
        await waitFor(() => expect(within(panel).getByTestId('agent-codex')).toHaveAttribute('data-status', 'available'))
        await expect(within(panel).queryByTestId('agent-connect-codex')).toBeNull()
      }
    },
  }
}
const detected = { capabilities: { report: codexFoundOnPath }, agents: { settings: found } }
export const AdaptersOverview = adapters({}, 'agent-status-codex')
export const AdapterExpanded = adapters({}, 'agent-choose-codex', ['expand'])
export const AdapterConnect = adapters(detected, 'agent-connect-codex', ['expand'])
export const AdapterConnected: S = adapters({
  ...detected, agents: { settings: found, change: { ok: true, applied: 'restarted', settings: configured }, reportAfterConnect: allAvailable },
}, 'agents-restart-applied', ['expand', 'agent-connect-codex'])
export const AdapterConnectFailed = adapters({
  ...detected, agents: { settings: found, change: { ok: false, reason: 'not_saved' } },
}, 'agent-notice-codex', ['expand', 'agent-connect-codex'])
export const AdapterPendingRestart = adapters({
  ...detected, agents: { settings: found, change: { ok: true, applied: 'pending', settings: { ...configured, pending: true } } },
}, 'agents-pending', ['expand', 'agent-connect-codex'])
export const AdaptersLoading = adapters({ capabilities: { getHangs: true } }, 'agents-loading')
export const AdaptersChecking = adapters({ capabilities: { checkHangs: true } }, 'agents-refreshing', ['agent-check-codex'])
export const AdaptersFailed = adapters({ capabilities: { status: 503 } }, 'agents-failed')
export const AdaptersDisconnected = adapters({ unreachable: true }, 'agents-disconnected')
