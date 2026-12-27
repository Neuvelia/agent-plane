import type { Meta, StoryObj } from '@storybook/react-vite'
import App from './App'
import { WELCOME_KEY } from './capabilities'
import type { SetupStep } from './setup'
import type { BridgeData } from './storybook/bridge'
import { claudeConnected, allAvailable, gitMissing, linux, setupMixed, setupNoAgents, setupWindows, shellMissing } from './storybook/capabilityFixtures'
import type { AgentRow, AgentSettings } from './types'
import { Welcome } from './welcome'

// First start (F2.11, ADR-0087): three steps in the whole window.
const meta: Meta = { title: 'Screens/Welcome' }
export default meta
type S = StoryObj

const noop = () => undefined
const frame = { height: 'calc(100vh - 16px)', display: 'flex', flexDirection: 'column' } as const
const story = (capabilities: BridgeData['capabilities'], extra: Partial<BridgeData> = {}, step: SetupStep = 'agents', play?: S['play']): S => ({
  parameters: { bridge: { runs: [], capabilities, ...extra } satisfies BridgeData },
  render: () => (
    <div style={frame}>
      <Welcome onCreate={noop} onOpen={noop} onSkip={noop} initialStep={step} />
    </div>
  ),
  play,
})
const settled = async (root: HTMLElement, selector: string) => {
  for (let i = 0; i < 40 && !root.querySelector(selector); i++) await new Promise((r) => setTimeout(r, 25))
}
const click = (selector: string): S['play'] => async ({ canvasElement }) => {
  await settled(canvasElement, selector)
  canvasElement.querySelector<HTMLElement>(selector)?.click()
}

const agent = (id: string, display: string, names: [string, boolean][]): AgentRow => ({ id, display, file: id, source: 'chosen', option: null, model: null, extraNames: [], env: names.map(([name, set]) => ({ name, set })), providerNames: names.map(([name]) => name), invalid: false })
// Claude Code is connected, but neither of the names it accepts is set.
const keyMissing: AgentSettings = { catalogue: 'ok', ignored: false, pending: false, adapters: [agent('claude', 'Claude Code', [['ANTHROPIC_API_KEY', false], ['CLAUDE_CODE_OAUTH_TOKEN', false]]), { ...agent('cursor-agent', 'Cursor CLI', []), file: null, source: 'none' }] }
const mixed = { report: setupMixed }
// Claude Code connected with its key: the one agent graph setup offers.
const claudeReady: AgentSettings = { catalogue: 'ok', ignored: false, pending: false, adapters: [agent('claude', 'Claude Code', [['ANTHROPIC_API_KEY', true]])] }

export const StepWelcome: S = story({ report: linux }, {}, 'welcome')
// F2.5h: the optional name of step 1, filled.
export const StepWelcomeNameEntered: S = { ...story({ report: linux }, {}, 'welcome'), parameters: { profileName: 'Ada Lovelace', bridge: { runs: [], capabilities: { report: linux } } satisfies BridgeData } }

export const StepAgents: S = story(mixed, { agents: { settings: keyMissing } })
export const AgentsHowToInstall: S = story(mixed, { agents: { settings: keyMissing } }, 'agents', async (ctx) => {
  await settled(ctx.canvasElement, '[data-testid="setup-other-agents"]')
  const other = ctx.canvasElement.querySelector<HTMLDetailsElement>('[data-testid="setup-other-agents"]')
  if (other) other.open = true
  await click('[data-testid="setup-agent-action-gemini"]')!(ctx)
})
export const AgentsHowToAddKey: S = story(mixed, { agents: { settings: keyMissing } }, 'agents', click('[data-testid="setup-agent-action-claude"]'))
export const AgentsNoneInstalled: S = story({ report: setupNoAgents })
export const AgentsTechnicalDetails: S = story(mixed, {}, 'agents', click('[data-testid="setup-technical"] summary'))
export const AgentsGitMissing: S = story({ report: gitMissing })
export const AgentsShellMissing: S = story({ report: shellMissing })
export const AgentsWindows: S = story({ report: setupWindows })
export const AgentsChecking: S = story({ getHangs: true })
export const AgentsRequestFailed: S = story({ status: 503 })
export const AgentsEngineDisconnected: S = story(undefined, { unreachable: true })

export const StepFirstGraph: S = story({ report: linux }, {}, 'graph')
export const StepFirstGraphWithAgent: S = story({ report: claudeConnected }, { agents: { settings: claudeReady } }, 'graph')
export const StepFirstGraphWindows: S = story({ report: setupWindows }, {}, 'graph')
// F2.13 requirement 11: the agent card offers the "Repository" choice from the repository list.
export const StepFirstGraphRepositoryChoice: S = story({ report: claudeConnected }, { agents: { settings: claudeReady }, repositories: { items: [{ id: 'r1', label: 'agent-plane', status: 'ready', path: '/home/dev/src/agent-plane' }] } }, 'graph', click('[data-testid="setup-template-fix-issue-claude"]'))
export const StepFirstGraphBlankPicked: S = story({ report: linux }, {}, 'graph', click('[data-testid="setup-template-blank"]'))

// The whole window on first launch: no sidebar and no bar.
const firstLaunch = () => {
  try {
    localStorage.removeItem(WELCOME_KEY)
  } catch {
    // Storage unavailable: the app opens setup anyway.
  }
}
const inApp = (bridge: BridgeData, play?: S['play']): S => ({
  parameters: { bridge },
  beforeEach: firstLaunch,
  render: () => (
    <div style={{ height: 'calc(100vh - 16px)' }}>
      <App />
    </div>
  ),
  play,
})
export const InAppFirstLaunch: S = inApp({ runs: [], capabilities: { report: linux } })
export const InAppEngineDisconnected: S = inApp({ runs: [], unreachable: true }, click('[data-testid="setup-progress-agents"]'))

// The same screens in the light theme (F2.5c).
const light = (base: S): S => ({ ...base, parameters: { ...base.parameters, theme: 'light' } })
export const InAppFirstLaunchLight: S = light(InAppFirstLaunch)
export const StepAgentsLight: S = light(StepAgents)
export const StepFirstGraphLight: S = light(StepFirstGraph)
export const AgentsWindowsLight: S = light(AgentsWindows)
