import type { Meta, StoryObj } from '@storybook/react-vite'
import configErrorOpen from '../test/fixtures/graph-open-config-error.json'
import demoOpen from '../test/fixtures/graph-open-demo.json'
import fixIssueOpen from '../test/fixtures/graph-open-fix-issue.json'
import pairOpen from '../test/fixtures/graph-open-pair.json'
import inputsOpen from '../test/fixtures/graph-open-with-inputs.json'
import permissionsOpen from '../test/fixtures/graph-open-permissions.json'
import permissionsValidate from '../test/fixtures/graph-validate-permissions.json'
import permissionsAudit from '../test/fixtures/permissions-audit.json'
import permissionsEnforce from '../test/fixtures/permissions-enforce.json'
import permissionsQuiet from '../test/fixtures/permissions-quiet.json'
import configErrorValidate from '../test/fixtures/graph-validate-config-error.json'
import fixIssueValidate from '../test/fixtures/graph-validate-fix-issue.json'
import pairValidate from '../test/fixtures/graph-validate-pair.json'
import inputsValidate from '../test/fixtures/graph-validate-with-inputs.json'
import type { OpenResponse } from './editor/types'
import { NewRun } from './NewRun'
import { allAvailable, linux, withMaxConcurrency, withRows } from './storybook/capabilityFixtures'
import type { BridgeData, GraphStory } from './storybook/bridge'
import type { AgentRow, AgentSettings, RepositoryEntry, WorkspaceState } from './types'

// F2.5e: New run with preflight. Graph-document and validation answers are
// recorded from the real engine (test/fixtures/graph-*.json); the capability
// reports are those of the Welcome stories.

const meta: Meta = { title: 'Screens/New run' }
export default meta
type S = StoryObj

const noop = () => undefined
// The screen fills the content area it is given, as in the app.
const render = () => (
  <div style={{ minHeight: 'calc(100vh - 16px)', display: 'flex', flexDirection: 'column' }}>
    <NewRun onStarted={noop} />
  </div>
)
const settle = () => new Promise((r) => setTimeout(r, 120))
const choose: S['play'] = async ({ canvasElement }) => {
  canvasElement.querySelector<HTMLButtonElement>('[data-testid="choose"]')?.click()
  await settle()
}
// Types into a React-controlled field the way a person does.
const type = (canvasElement: HTMLElement, value: string) => {
  const input = canvasElement.querySelector<HTMLInputElement>('[data-testid="run-input"]')
  if (!input) return
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')?.set?.call(input, value)
  input.dispatchEvent(new Event('input', { bubbles: true }))
}
const chooseAndType =
  (value: string): S['play'] =>
  async (ctx) => {
    await choose(ctx)
    type(ctx.canvasElement, value)
    await settle()
  }
const story = (bridge: BridgeData, play?: S['play']): S => ({ parameters: { bridge }, render, play })
const opened = (o: unknown) => o as OpenResponse

// The graph's Agent workspace is /work/repo; `listed` holds it, so Start is not blocked (F2.14 requirement 9).
const entryOf = (id: string, label: string, path: string): RepositoryEntry => ({ id, label, status: 'ready', path })
const listed = [entryOf('r1', 'repo', '/work/repo'), entryOf('r2', 'docs', '/home/person/src/docs')]

/** Nothing chosen and nothing opened before. */
export const NoGraph = story({ runs: [] })
/** Recently opened graphs to pick from. */
export const RecentGraphs = story({ runs: [], graph: { opened: opened(demoOpen), recent: [{ id: 'r1', label: 'demo-vertical.yaml' }, { id: 'r2', label: 'release-notes.yaml' }, { id: 'r3', label: 'docs-refresh.yaml' }] } })
/** The artboard: an Agent graph writing directly into its workspace folder, Codex available, the issue filled. */
export const AgentGraphReady = story({ runs: [], graph: { opened: opened(fixIssueOpen) }, validate: fixIssueValidate, capabilities: { report: allAvailable }, repositories: { items: listed } }, chooseAndType('#142 Range parser drops an open upper bound'))
/** The same graph before its required input is filled, on an engine without a configured Codex. */
export const AgentGraphCodexNotConfigured = story({ runs: [], graph: { opened: opened(fixIssueOpen) }, validate: fixIssueValidate, capabilities: { report: linux } }, choose)
/** The capability check never answers. */
export const AgentGraphCheckingCodex = story({ runs: [], graph: { opened: opened(fixIssueOpen) }, validate: fixIssueValidate, capabilities: { report: allAvailable, getHangs: true } }, choose)
// #211: the engine reports a working-tree state for the shared Agent node "fix" (ADR-0073); a count never blocks the run.
const withState = (workspace_state: WorkspaceState) => story({ runs: [], graph: { opened: opened(fixIssueOpen) }, validate: { ...fixIssueValidate, node_info: { fix: { workspace_state } } }, capabilities: { report: allAvailable }, repositories: { items: listed } }, chooseAndType('#142 Range parser drops an open upper bound'))
const unknown = (reason: string) => withState({ status: 'unknown', reason })
/** Uncommitted files the agent can change: a warning, Run stays enabled. */
export const UncommittedFiles = withState({ status: 'counted', modified: 3, untracked: 2 })
/** A clean working tree: neutral. */
export const WorkingTreeClean = withState({ status: 'counted', modified: 0, untracked: 0 })
/** The engine could not count, for each of its closed reasons: neutral, never a 0. */
export const CountUnknownInvalidWorkspace = unknown('invalid_workspace')
export const CountUnknownMissing = unknown('missing')
export const CountUnknownNotARepository = unknown('not_a_repository')
export const CountUnknownGitUnavailable = unknown('git_unavailable')
export const CountUnknownTimeout = unknown('timeout')
export const CountUnknownFilterDriver = unknown('filter_driver')
export const CountUnknownTooLarge = unknown('too_large')
export const CountUnknownGitFailed = unknown('git_failed')
/** The engine reports its max concurrency: the stepper starts at the default and steps from 1 to the limit. */
export const EngineConcurrencyKnown = story({ runs: [], capabilities: { report: withMaxConcurrency } })
/** A value chosen for this run only: one step below the engine default. */
export const ConcurrencyLowered = story({ runs: [], capabilities: { report: withMaxConcurrency } }, async ({ canvasElement }) => {
  await settle()
  canvasElement.querySelector<HTMLButtonElement>('[data-testid="nr-conc-down"]')?.click()
  await settle()
})
/** The engine's limit went down since the report was read: its typed 422 names the refusal and the report is read again. */
export const ConcurrencyAboveLimit = story({ runs: [], graph: { opened: opened(demoOpen), run: 'concurrencyAboveLimit' }, capabilities: { report: withMaxConcurrency } }, async (ctx) => {
  await choose(ctx)
  ctx.canvasElement.querySelector<HTMLButtonElement>('[data-testid="nr-conc-down"]')?.click()
  await settle()
  ctx.canvasElement.querySelector<HTMLButtonElement>('[data-testid="run"]')?.click()
  await settle()
})
/** The report has no max concurrency (an older engine): the stepper shows a dash, disabled. */
export const EngineConcurrencyUnknown = story({ runs: [], capabilities: { report: linux } })
/** A shell graph with no inputs: ready to run. */
export const Ready = story({ runs: [], graph: { opened: opened(demoOpen) } }, choose)
/** A required input, still empty: a warning, not a block (the engine decides when the run starts). */
export const InputRequired = story({ runs: [], graph: { opened: opened(inputsOpen) }, validate: inputsValidate }, choose)
export const InputFilled = story({ runs: [], graph: { opened: opened(inputsOpen) }, validate: inputsValidate }, chooseAndType('release notes'))
/** The engine's warning never blocks. */
export const Warnings = story({ runs: [], graph: { opened: opened(pairOpen) }, validate: pairValidate }, choose)
/** The engine's error blocks the run. */
export const Blocked = story({ runs: [], graph: { opened: opened(configErrorOpen) }, validate: configErrorValidate }, choose)
/** Validation never answers. */
export const Validating = story({ runs: [], pickedGraph: 'graph.yaml', hang: true }, choose)
/** The engine cannot be reached to check the chosen file. */
export const EngineUnreachable = story({ runs: [], pickedGraph: 'graph.yaml', unreachable: true }, choose)
/** Start refused by the engine: its message and diagnostics join the preflight. */
export const StartFails = story({ runs: [], graph: { opened: opened(demoOpen), run: 'error' } }, async (ctx) => {
  await choose(ctx)
  ctx.canvasElement.querySelector<HTMLButtonElement>('[data-testid="run"]')?.click()
  await settle()
})
/** Choosing a graph fails: said under the list, not as a refused start. */
export const PickFails = story({ runs: [], graph: { openError: 'the file is not a regular file' } }, choose)

// F2.13 slice D3: the Agent workspace against the repository list (`listed`, `entryOf` above).
const unlisted = [entryOf('r2', 'docs', '/home/person/src/docs'), entryOf('r3', 'tools', '/home/person/src/tools')]
const picked =
  (save?: 'conflict'): S['play'] =>
  async (ctx) => {
    await choose(ctx)
    type(ctx.canvasElement, '#142 Range parser drops an open upper bound')
    await settle()
    const sel = ctx.canvasElement.querySelector<HTMLSelectElement>('[data-testid="repo-pick-fix"]')
    if (!sel) return
    Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value')?.set?.call(sel, '/home/person/src/docs')
    sel.dispatchEvent(new Event('change', { bubbles: true }))
    await settle()
    if (!save) return
    ctx.canvasElement.querySelector<HTMLButtonElement>('[data-testid="repo-save"]')?.click()
    await settle()
  }
const repoStory = (items: RepositoryEntry[], play: S['play'], save?: 'conflict') => story({ runs: [], graph: { opened: opened(fixIssueOpen), save, edit: () => ({ status: 200, body: fixIssueOpen }) }, validate: fixIssueValidate, capabilities: { report: allAvailable }, repositories: { items } }, play)
/** The Agent workspace is a listed repository: its label is named. */
export const WorkspaceInRepositoryList = repoStory(listed, chooseAndType('#142 Range parser drops an open upper bound'))
/** The workspace is not listed: a failed row that blocks Run (F2.14 requirement 9) and the picker. */
export const WorkspaceNotInRepositoryList = repoStory(unlisted, chooseAndType('#142 Range parser drops an open upper bound'))
/** A repository picked: the pending one-line change with Save to graph file and Cancel; Run is disabled. */
export const RepositoryChangePending = repoStory(unlisted, picked())
/** Save finds the file changed on disk: reported in place, nothing written, the pick is kept. */
export const RepositorySaveConflict = repoStory(unlisted, picked('conflict'), 'conflict')

// F2.14 requirement 11: the confirmation summary of an Agent graph, and the engine's typed
// refusals of its start (ADR-0060 decision 4). The graph is the recorded fix-issue document;
// the Claude Code variant changes only the node's `adapter` (a synthetic presentation input,
// as the capability rows of capabilityFixtures.ts are). Main's agent settings carry names and
// set/not set only, never a value (ADR-0062).
const withAdapter = (adapter: string): OpenResponse => {
  const o = structuredClone(opened(fixIssueOpen))
  o.text = o.text.replace('adapter: codex', `adapter: ${adapter}`)
  o.definition!.nodes.fix!.config = { ...o.definition!.nodes.fix!.config, adapter }
  return o
}
const claudeReady = withRows(allAvailable, { claude: { kind: 'agent_adapter', status: 'available', version: '2.0.14', reason: '' } })
const agentRow = (id: string, display: string, env: AgentRow['env']): AgentRow => ({ id, display, file: id, source: 'chosen', option: null, model: null, extraNames: [], env, invalid: false })
const agentSettings: AgentSettings = { catalogue: 'ok', ignored: false, pending: false, adapters: [agentRow('codex', 'Codex', []), agentRow('claude', 'Claude Code', [{ name: 'ANTHROPIC_API_KEY', set: true }, { name: 'CLAUDE_CODE_OAUTH_TOKEN', set: false }])] }
const confirm: S['play'] = async (ctx) => {
  await choose(ctx)
  type(ctx.canvasElement, '#142 Range parser drops an open upper bound')
  await settle()
  ctx.canvasElement.querySelector<HTMLButtonElement>('[data-testid="run"]')?.click()
  await settle()
}
const confirmAndStart: S['play'] = async (ctx) => {
  await confirm(ctx)
  ctx.canvasElement.querySelector<HTMLButtonElement>('[data-testid="summary-start"]')?.click()
  await settle()
}
const summaryStory = (adapter: string, play: S['play'], run?: GraphStory['run']) => story({ runs: [], graph: { opened: withAdapter(adapter), run }, validate: fixIssueValidate, capabilities: { report: adapter === 'codex' ? allAvailable : claudeReady }, repositories: { items: listed }, agents: { settings: agentSettings } }, play)
/** Claude Code: version, workspace from the list, shared isolation, one key set and one not, and "Real CLI not yet verified". */
export const AgentSummaryClaude = summaryStory('claude', confirm)
/** Codex: verified through F1.2, so no badge. */
export const AgentSummaryCodex = summaryStory('codex', confirm)
/** Start refused: the adapter was not configured when the engine started. */
export const AgentRefusedNotRegistered = summaryStory('claude', confirmAndStart, 'adapterNotRegistered')
/** Start refused: the adapter's Detect is not available. */
export const AgentRefusedUnavailable = summaryStory('claude', confirmAndStart, 'adapterUnavailable')
/** Start refused: the Agent workspace is not a registered repository (F2.13 decision 2). */
export const AgentRefusedWorkspace = summaryStory('claude', confirmAndStart, 'workspaceNotRegistered')
/** Start refused: a key the node names is set but not redacted (ADR-0058). */
export const AgentRefusedNotRedacted = summaryStory('claude', confirmAndStart, 'notRedacted')

// F3.9c: the permissions panel before a run; it informs and Run stays as it is.
const withPermissions = (answer: unknown) => story({ runs: [], graph: { opened: opened(permissionsOpen), permissions: () => answer }, validate: permissionsValidate, repositories: { items: listed } }, choose)
export const PermissionsDeclared = withPermissions(permissionsAudit)
export const PermissionsBlocked = withPermissions(permissionsEnforce)
// The file was changed after New run read it.
export const PermissionsFileChanged = withPermissions({ ...permissionsAudit, hash: 'another version' })
// The quiet answer was recorded for another file: here it stands for the one opened.
export const PermissionsNothingDeclared = withPermissions({ ...permissionsQuiet, hash: permissionsOpen.hash })
