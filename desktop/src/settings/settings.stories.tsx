import { configured, found } from '../storybook/agentFixtures'
import type { Meta, StoryObj } from '@storybook/react-vite'
import type { BridgeData } from '../storybook/bridge'
import { allAvailable, codexFoundOnPath, codexMissing, codexUnsupportedVersion, detectionError, linux, withMaxConcurrency, setupWindows } from '../storybook/capabilityFixtures'
import { Settings } from '.'
import type { AgentChangeResult, AgentSettings, ExecutionSettings, RepositoryAddResult, RepositoryEntry } from '../types'

// F2.5f Settings. Preferences come from the in-memory bridge; the capability
// report is the recorded Linux one or a row-level variant of it. Plays wait for
// the element or state they need, never for a fixed time.
const meta: Meta = { title: 'Screens/Settings' }
export default meta
type S = StoryObj
type Ctx = Parameters<NonNullable<S['play']>>[0]

/** Resolves with the first element matching `selector` (that also passes `ready`), checking each frame for up to 4 s. */
async function until<E extends Element>(root: Element, selector: string, ready: (e: E) => boolean = () => true): Promise<E> {
  const end = Date.now() + 4000
  for (;;) {
    const el = root.querySelector<E>(selector)
    if (el && ready(el)) return el
    if (Date.now() > end) throw new Error(`story never showed ${selector}`)
    await new Promise((r) => setTimeout(r, 16))
  }
}
const enabled = (e: HTMLInputElement | HTMLButtonElement) => !e.disabled
const open = (section: string, shows: string): S['play'] => async ({ canvasElement }: Ctx) => {
  ;(await until<HTMLButtonElement>(canvasElement, `[data-testid="settings-nav-${section}"]`)).click()
  await until(canvasElement, shows)
}
const toggleThen = (shows: string): S['play'] => async ({ canvasElement }: Ctx) => {
  ;(await until<HTMLInputElement>(canvasElement, '[data-testid="values-record"]', enabled)).click()
  await until(canvasElement, shows)
}
const story = (bridge: Partial<BridgeData>, play?: S['play'], initialGroup?: 'recording' | 'engine'): S => ({
  parameters: { bridge: { runs: [], capabilities: { report: linux }, ...bridge } satisfies BridgeData },
  render: () => <Settings initialGroup={initialGroup} />,
  play,
})
/** Types into the names field the way a person does, so React sees the change. */
function type(input: HTMLInputElement, text: string) {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, text)
  input.dispatchEvent(new Event('input', { bubbles: true }))
}

const recordingStory = (bridge: Partial<BridgeData>, play?: S['play']) => story(bridge, play, 'recording')
export const General: S = story({})
// F2.5h: the profile name field in General, with a name set (General above has none: placeholder "Local user").
export const ProfileNameSet: S = { ...story({}), parameters: { profileName: 'Ada Lovelace', bridge: { runs: [], capabilities: { report: linux } } satisfies BridgeData } }
// "Record run values" (ADR-0023): on for this session, off because a
// configured variable is not set, and the preference failing to load or save.
export const RecordingOn: S = recordingStory({ recording: { enabled: true, redactEnv: ['GITHUB_TOKEN'], diffs: false, shellLogs: false, active: true, diffsActive: false, shellLogsActive: false, resumable: false, resumableActive: false, resumableSupported: true, missing: [] } })
export const RecordingMissingVariable: S = recordingStory({ recording: { enabled: true, redactEnv: ['GITHUB_TOKEN', 'NPM_TOKEN'], diffs: false, shellLogs: false, active: false, diffsActive: false, shellLogsActive: false, resumable: false, resumableActive: false, resumableSupported: true, missing: ['NPM_TOKEN'] } }, async ({ canvasElement }: Ctx) => {
  await until(canvasElement, '[data-testid="settings-run-values-state"]', (e) => e.textContent!.includes('NPM_TOKEN'))
})
// Every switch is on and none is active: each row names the unset variable and keeps its own warning.
export const RecordingNothingActive: S = recordingStory({ recording: { enabled: true, redactEnv: ['GITHUB_TOKEN', 'NPM_TOKEN'], diffs: true, shellLogs: true, active: false, diffsActive: false, shellLogsActive: false, resumable: true, resumableActive: false, resumableSupported: true, missing: ['NPM_TOKEN'] } }, async ({ canvasElement }: Ctx) => {
  for (const row of ['run-values', 'diffs', 'shell-logs', 'resumable']) await until(canvasElement, `[data-testid="settings-${row}-state"]`)
})
export const RecordingDiffsOn: S = recordingStory({ recording: { enabled: false, redactEnv: ['GITHUB_TOKEN'], diffs: true, shellLogs: false, active: false, diffsActive: true, shellLogsActive: false, resumable: false, resumableActive: false, resumableSupported: true, missing: [] } })
// "Keep full Shell logs" (ADR-0074, F3.5): on and kept in this session.
export const RecordingShellLogsOn: S = recordingStory({ recording: { enabled: false, redactEnv: ['GITHUB_TOKEN'], diffs: false, shellLogs: true, active: false, diffsActive: false, shellLogsActive: true, resumable: false, resumableActive: false, resumableSupported: true, missing: [] } })
export const RecordingSaved: S = recordingStory({}, toggleThen('[data-testid="values-saved"]'))
export const RecordingSaveFails: S = recordingStory({ recordingSaveFails: true }, toggleThen('[data-testid="values-save-failed"]'))
export const RecordingSaveThrows: S = recordingStory({ recordingSaveThrows: true }, toggleThen('[data-testid="values-save-failed"]'))
export const RecordingInvalidName: S = recordingStory({}, async ({ canvasElement }: Ctx) => {
  type(await until<HTMLInputElement>(canvasElement, '[data-testid="values-redact-env"]', enabled), 'GITHUB_TOKEN A=B')
  ;(await until<HTMLButtonElement>(canvasElement, '[data-testid="values-save"]')).click()
  await until(canvasElement, '[data-testid="values-invalid"]')
})
// A typed, unsaved draft survives the switch saving.
export const RecordingUnsavedDraftKept: S = recordingStory({ recording: { enabled: false, redactEnv: ['GITHUB_TOKEN'], diffs: false, shellLogs: false, active: false, diffsActive: false, shellLogsActive: false, resumable: false, resumableActive: false, resumableSupported: true, missing: [] } }, async (ctx: Ctx) => {
  type(await until<HTMLInputElement>(ctx.canvasElement, '[data-testid="values-redact-env"]', enabled), 'GITHUB_TOKEN NPM_TOKEN')
  await toggleThen('[data-testid="values-saved"]')!(ctx)
  await until(ctx.canvasElement, '[data-testid="values-unsaved"]')
})
export const RecordingLoadFails: S = recordingStory({ recordingLoadFails: true })
// The longer explanation opens from the "?" beside the name on keyboard focus.
export const RecordingTipOpen: S = recordingStory({}, async ({ canvasElement }: Ctx) => {
  ;(await until<HTMLButtonElement>(canvasElement, '[data-testid="settings-run-values"] .tip > button')).focus()
  await until<HTMLElement>(canvasElement, '[data-testid="settings-run-values"] [role="tooltip"]', (e) => getComputedStyle(e).display !== 'none')
})
/** The engine reports its max concurrency and nothing is saved: Execution shows the engine's default. */
export const ExecutionEngineConcurrency: S = story({ capabilities: { report: withMaxConcurrency } }, open('execution', '[data-testid="settings-concurrency"]'))
// F2.5i Default max concurrency: main's view (execution.json, the core bound, the running engine's
// value) and what a step answers. Each play waits for the state it shows.
const exec = (settings: Partial<ExecutionSettings>): ExecutionSettings => ({ saved: null, file: 'none', cores: 8, used: null, clamped: false, pending: false, ...settings })
const execStory = (execution: NonNullable<BridgeData['execution']>, shows: string): S => story({ execution }, open('execution', shows))
const stepThen = (execution: NonNullable<BridgeData['execution']>, shows: string): S =>
  story({ execution }, async (ctx: Ctx) => {
    await open('execution', '[data-testid="settings-concurrency-up"]')!(ctx)
    ;(await until<HTMLButtonElement>(ctx.canvasElement, '[data-testid="settings-concurrency-up"]', enabled)).click()
    await until(ctx.canvasElement, shows)
  })
export const ExecutionSaved: S = execStory({ settings: exec({ saved: 4, file: 'ok', used: 4 }) }, '[data-testid="settings-concurrency-value"]')
export const ExecutionNone: S = execStory({ settings: exec({}) }, '[data-testid="settings-concurrency-value"]')
export const ExecutionClamped: S = execStory({ settings: exec({ saved: 8, file: 'ok', cores: 4, used: 4, clamped: true }) }, '[data-testid="concurrency-clamped"]')
export const ExecutionFileInvalid: S = execStory({ settings: exec({ file: 'invalid' }) }, '[data-testid="concurrency-file-invalid"]')
export const ExecutionPending: S = execStory({ settings: exec({ saved: 3, file: 'ok', used: 2, pending: true }) }, '[data-testid="concurrency-restart"]')
export const ExecutionBoundUnknown: S = execStory({ settings: exec({ saved: 3, file: 'ok', cores: null }) }, '[data-testid="concurrency-bound-unknown"]')
export const ExecutionOneCore: S = execStory({ settings: exec({ cores: 1 }) }, '[data-testid="settings-concurrency-value"]')
export const ExecutionRestarted: S = stepThen({ settings: exec({ saved: 2, file: 'ok', used: 2 }) }, '[data-testid="concurrency-restarted"]')
export const ExecutionPendingRunsActive: S = stepThen({ settings: exec({ saved: 2, file: 'ok', used: 2 }), save: { ok: true, applied: 'pending', reason: 'runs_active', settings: exec({ saved: 3, file: 'ok', used: 2, pending: true }) } }, '[data-testid="concurrency-pending"]')
export const ExecutionRestartFailed: S = stepThen({ settings: exec({ saved: 2, file: 'ok', used: 2 }), save: { ok: true, applied: 'failed', settings: exec({ saved: 3, file: 'ok', used: 2, pending: true }) } }, '[data-testid="concurrency-failed"]')
export const ExecutionSaveRefused: S = stepThen({ settings: exec({ saved: 2, file: 'ok', used: 2 }), save: { ok: false, code: 'save_failed' } }, '[data-testid="concurrency-refused"]')
export const JumpToEngine: S = story({}, open('engine', '[data-testid="settings-nav-engine"][aria-current="true"]'))
export const EngineChecking: S = story({ capabilities: { getHangs: true } }, undefined, 'engine')
export const EngineDisconnected: S = story({ unreachable: true }, undefined, 'engine')
const agent = (id: string) => `[data-testid="agent-${id}"]`
export const AgentsCodexAvailable: S = story({ capabilities: { report: allAvailable } }, open('agents', agent('codex')))
export const AgentsCodexNotConfigured: S = story({}, open('agents', agent('codex')))
export const AgentsCodexFoundOnPath: S = story({ capabilities: { report: codexFoundOnPath } }, open('agents', agent('codex')))
// #220 D1: the missing adapter (Codex) is a warning pill, the missing agent CLI (Claude Code) a neutral one.
export const AgentsCodexMissing: S = story({ capabilities: { report: codexMissing } }, open('agents', agent('codex')))
export const AgentsCodexUnsupportedVersion: S = story({ capabilities: { report: codexUnsupportedVersion } }, open('agents', agent('codex')))
export const AgentsDetectionError: S = story({ capabilities: { report: detectionError } }, open('agents', agent('codex')))
export const AgentsRechecking: S = story({ capabilities: { report: allAvailable, checkHangs: true } }, async (ctx: Ctx) => {
  await open('agents', agent('codex'))!(ctx)
  ;(await until<HTMLButtonElement>(ctx.canvasElement, '[data-testid="agent-check-codex"]')).click()
  await until(ctx.canvasElement, '[data-testid="agents-refreshing"]')
})
export const AgentsRequestFailed: S = story({ capabilities: { status: 503 } }, open('agents', '[data-testid="agents-failed"]'))
export const AgentsEngineDisconnected: S = story({ unreachable: true }, open('agents', '[data-testid="agents-disconnected"]'))
// The app saw the connection drop after a good read: Agents and About stop showing that report as current.
const lost = (section: string, shows: string): S => ({ ...story({ capabilities: { report: allAvailable } }), render: () => <Settings lost />, play: open(section, shows) })
export const AgentsConnectionLost: S = lost('agents', '[data-testid="agents-disconnected"]')
export const AboutConnectionLost: S = lost('about', '[data-testid="about-engine"]')
export const About: S = story({ capabilities: { report: allAvailable } }, open('about', '[data-testid="about-engine"]'))
export const AboutEngineDisconnected: S = story({ unreachable: true }, open('about', '[data-testid="about-engine"]'))

// F2.13 Repositories (ADR-0063): empty, one ready, every status, the reset notice and an add that fails.
const repo = (id: string, label: string, status: RepositoryEntry['status'], path = `/home/person/src/${label}`): RepositoryEntry => ({ id, label, status, path })
const repoRow = (id: string) => `[data-testid="repository-${id}"]`
const STATUSES: RepositoryEntry['status'][] = ['ready', 'missing', 'not_accessible', 'not_git_repository', 'not_repository_root', 'no_commit', 'git_unavailable', 'unknown']
const everyStatus = STATUSES.map((s, i) => repo(`r${i}`, `repo-${s}`, s))
export const RepositoriesEmpty: S = story({}, open('repositories', '[data-testid="repositories-empty"]'))
export const RepositoriesOneReady: S = story({ repositories: { items: [repo('r1', 'tarmind', 'ready')] } }, open('repositories', repoRow('r1')))
export const RepositoriesEveryStatus: S = story({ repositories: { items: everyStatus } }, open('repositories', repoRow('r7')))
export const RepositoriesLongLabel: S = story({ repositories: { items: [repo('r1', 'x'.repeat(200), 'ready')] } }, open('repositories', repoRow('r1')))
export const RepositoriesListReset: S = story({ repositories: { notice: 'reset' } }, open('repositories', '[data-testid="repositories-reset"]'))
const addThen = (add: RepositoryAddResult, shows: string): S => story({ repositories: { add } }, async (ctx: Ctx) => {
  await open('repositories', '[data-testid="repositories-add"]')!(ctx)
  ;(await until<HTMLButtonElement>(ctx.canvasElement, '[data-testid="repositories-add"]')).click()
  await until(ctx.canvasElement, shows)
})
export const RepositoriesAdded: S = addThen({ ok: true, entry: repo('r1', 'tarmind', 'ready') }, repoRow('r1'))
export const RepositoriesAddNotSaved: S = addThen({ ok: false, reason: 'not_saved' }, '[data-testid="repositories-failure"]')
export const RepositoriesAddRefused: S = addThen({ ok: false, reason: 'no_commit' }, '[data-testid="repositories-failure"]')
export const RepositoriesRemove: S = story({ repositories: { items: [repo('r1', 'tarmind', 'ready')] } }, async (ctx: Ctx) => {
  await open('repositories', repoRow('r1'))!(ctx)
  ;(await until<HTMLButtonElement>(ctx.canvasElement, '[data-testid="repository-remove"]')).click()
  await until(ctx.canvasElement, '[data-testid="repositories-empty"]')
})
export const RepositoriesCheckAgain: S = story({ repositories: { items: [repo('r1', 'tarmind', 'unknown')], recheck: [repo('r1', 'tarmind', 'missing')] } }, async (ctx: Ctx) => {
  await open('repositories', repoRow('r1'))!(ctx)
  ;(await until<HTMLButtonElement>(ctx.canvasElement, '[data-testid="repositories-check"]')).click()
  await until(ctx.canvasElement, '[data-status="missing"]')
})

// F2.14 Settings, Agents: main's agent settings joined with the capability report. Every row
// shows a base name or "Not chosen", never a path, and environment names as set or not set.
const agentsStory = (settings: AgentSettings, shows: string, change?: AgentChangeResult): S => story({ agents: { settings, change } }, open('agents', shows))
export const AgentsConfigured: S = agentsStory(configured, '[data-testid="agent-config-opencode"]')
export const AgentsFoundOnComputer: S = story({ agents: { settings: found }, capabilities: { report: codexFoundOnPath } }, open('agents', '[data-testid="agent-connect-codex"]'))
// On Windows agents do not run: one sentence, and Disconnect for the program chosen earlier.
export const AgentsWindows: S = story({ agents: { settings: configured }, capabilities: { report: setupWindows } }, open('agents', '[data-testid="agents-windows"]'))
// F3.10b (ADR-0108): links to the providers' billing pages, and a browser that did not open.
export const AgentsBillingPages: S = story({ agents: { settings: configured } }, async (ctx: Ctx) => {
  await open('agents', '[data-testid="settings-billing"]')!(ctx)
  ;(await until<HTMLElement>(ctx.canvasElement, '[data-testid="settings-billing"]')).scrollIntoView()
})
export const AgentsBillingPageNotOpened: S = story({ billingFails: true }, async (ctx: Ctx) => {
  await open('agents', '[data-testid="settings-billing"]')!(ctx)
  ;(await until<HTMLButtonElement>(ctx.canvasElement, '[data-testid="billing-open-openrouter"]')).click()
  ;(await until<HTMLElement>(ctx.canvasElement, '[data-testid="billing-failed-openrouter"]')).scrollIntoView()
})
export const AgentsPendingRestart: S = agentsStory({ ...configured, pending: true }, '[data-testid="agents-pending"]')
export const AgentsTableFailed: S = agentsStory({ catalogue: 'failed', ignored: false, pending: false, adapters: [] }, '[data-testid="agents-table-failed"]')
// F2.14a (ADR-0080): the login shell timed out, so the configured Claude Code row's key reads not set with the reason.
const shellTimedOut: AgentSettings = { ...configured, adapters: configured.adapters.map((r) => (r.id === 'claude' ? { ...r, env: [{ name: 'ANTHROPIC_API_KEY', set: false, reason: 'timed_out' as const }] } : r)) }
export const AgentsLoginShellTimedOut: S = agentsStory(shellTimedOut, '[data-testid="agent-env-reason-claude-ANTHROPIC_API_KEY"]')
export const AgentsFileIgnored: S = agentsStory({ ...configured, ignored: true }, '[data-testid="agents-table-ignored"]')
export const AgentsChosenAndRestarted: S = story({ agents: { settings: configured, change: { ok: true, applied: 'restarted', settings: configured } } }, async (ctx: Ctx) => {
  await open('agents', '[data-testid="agent-choose-cursor-agent"]')!(ctx)
  ;(await until<HTMLButtonElement>(ctx.canvasElement, '[data-testid="agent-choose-cursor-agent"]')).click()
  await until(ctx.canvasElement, '[data-testid="agents-restart-applied"]')
})
