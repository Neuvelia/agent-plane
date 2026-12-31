import { useState } from 'react'
import type { Meta, StoryObj } from '@storybook/react-vite'
import agentValidate from '../../test/fixtures/graph-validate-template-agent-scoped-approval.json'
import type { BridgeData, GraphStory } from '../storybook/bridge'
import type { AgentRow, AgentSettings } from '../types'
import { allAvailable, claudeConnected, linux, windows } from '../storybook/capabilityFixtures'
import { EditorScreen } from './EditorScreen'
import type { ValidateResponse } from './types'
import { TemplatePicker } from './TemplatePicker'
import { useGraphDocument } from './useGraphDocument'

// The New graph picker (F2.12). Capability answers are recorded reports (capabilityFixtures);
// the validation of the agent template draft is the engine's recorded answer
// (scripts/record-graph-fixtures.cjs, AP_RECORD=templates). Choices go through the real components.
const meta: Meta = { title: 'Screens/Template picker' }
export default meta
type S = StoryObj

// The picker opens from the graph menu of an open graph; here it opens at once, over the start screen.
function Harness({ start }: { start: boolean }) {
  const g = useGraphDocument()
  const [open, setOpen] = useState(!start)
  return (
    <>
      <EditorScreen g={g} onRun={() => undefined} />
      {open && (
        <TemplatePicker
          onCancel={() => setOpen(false)}
          onChoose={(make, fill) => {
            setOpen(false)
            g.create(make, fill)
          }}
        />
      )}
    </>
  )
}

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms))
async function until(root: Element, selector: string, ms = 4000): Promise<HTMLElement> {
  const end = Date.now() + ms
  for (;;) {
    const el = root.querySelector<HTMLElement>(selector)
    if (el) return el
    if (Date.now() > end) throw new Error(`no ${selector}`)
    await wait(25)
  }
}
const click = async (root: Element, testId: string) => (await until(root, `[data-testid="${testId}"]`)).click()
const picker = async (root: Element) => {
  await until(root, '[data-testid="template-picker"]')
  // Notices read the report, which arrives after the dialog opens.
  await wait(150)
}

const story = (capabilities: BridgeData['capabilities'], play?: (root: Element) => Promise<void>, validate?: GraphStory['validate'], extra: Pick<BridgeData, 'repositories' | 'agents'> = {}, start = false): S => ({
  parameters: { bleed: true, bridge: { runs: [], capabilities, graph: { validate, recent: [] }, ...extra } satisfies BridgeData },
  render: () => <Harness start={start} />,
  play: async ({ canvasElement }) => {
    await (play ?? picker)(canvasElement)
  },
})

const claude: AgentRow = { id: 'claude', display: 'Claude Code', file: 'claude', source: 'chosen', option: null, model: null, extraNames: [], env: [{ name: 'ANTHROPIC_API_KEY', set: true }], providerNames: ['ANTHROPIC_API_KEY'], invalid: false }
const connected: { agents: { settings: AgentSettings } } = { agents: { settings: { catalogue: 'ok', ignored: false, pending: false, adapters: [claude] } } }
const repositories: BridgeData['repositories'] = {
  items: [
    { id: 'r1', label: 'tarmind', status: 'ready', path: '/home/dev/src/tarmind' },
    { id: 'r2', label: 'old-site', status: 'missing', path: '/home/dev/src/old-site' },
  ],
}
/** Picks an agent template and shows the choices under the list. */
const agentTemplate = async (root: Element) => {
  await picker(root)
  await click(root, 'template-fix-issue')
  await until(root, '[data-testid="template-agent"]')
}

export const Default: S = story({ report: allAvailable })
export const WindowsReport: S = story({ report: windows })
export const NoReport: S = story({ status: 503 })
// The graphs of other systems are folded at the end of the list; this one opens them and scrolls there.
export const OtherSystemsOpen: S = story({ report: windows }, async (root) => {
  await picker(root)
  const summary = (await until(root, '[data-testid="picker-other"] summary')) as HTMLElement
  summary.click()
  summary.scrollIntoView({ block: 'start' })
})
// F2.12 requirement 11 (ADR-0089): the agent choice. One connected agent is preselected; with none
// there is only "Choose later"; on Windows the sentence says agents do not run there yet.
export const AgentChoice: S = story({ report: claudeConnected }, agentTemplate, undefined, { ...connected, repositories })
export const NoAgentConnected: S = story({ report: linux }, agentTemplate)
export const AgentChoiceWindows: S = story({ report: windows }, agentTemplate)
export const AgentDraftShowsPlaceholder: S = story(
  { report: linux },
  async (root) => {
    await picker(root)
    await click(root, 'template-agent-scoped-approval')
    await click(root, 'picker-create')
    await until(root, '[data-testid="issue"]', 6000)
  },
  () => agentValidate as unknown as ValidateResponse,
)
// F2.13 requirement 11: an agent template offers the "Repository" choice, Choose later by
// default; only ready entries are listed (the missing one is left out).
export const AgentRepositoryChoice: S = story(
  { report: linux },
  async (root) => {
    await picker(root)
    await click(root, 'template-agent-scoped-approval')
    await until(root, '[data-testid="template-repository"]')
  },
  undefined,
  { repositories },
)

// F2.12 requirement 13: the start screen, all its templates, and the question before an agent graph.
const cards = async (root: Element) => {
  await until(root, '[data-testid="start-blank"]')
  await wait(150)
}
export const StartCards: S = story({ report: claudeConnected }, cards, undefined, connected, true)
export const StartAll: S = story({ report: linux }, async (root) => { await cards(root); await click(root, 'start-show-all') }, undefined, {}, true)
export const StartWindows: S = story({ report: windows }, cards, undefined, {}, true)
export const StartSetup: S = story({ report: claudeConnected }, async (root) => { await cards(root); await click(root, 'start-two-reviews'); await until(root, '[data-testid="template-setup"]') }, undefined, { ...connected, repositories }, true)
