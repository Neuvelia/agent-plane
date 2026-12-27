// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import recorded from './fixtures/capabilities-linux.json'
import type { CapabilityReport, CapabilityTool } from '../src/capabilities'
import { I18nProvider } from '../src/i18n/context'
import { Settings } from '../src/settings'
import { ThemeProvider } from '../src/theme'
import { agentLines, canConnect, changeOutcome, missingKeys, restartOutcome, settingsTool, tableNotice } from '../src/settings/agentConfig'
import type { AgentChangeResult, AgentRow, AgentSettings, EngineRestartResult } from '../src/types'

// Settings -> Agents (F2.14 requirements 1 to 6, ADR-0062 decision 7) in a DOM, against a
// stub bridge that records every call: the renderer sends ids, a model and names only,
// and every status comes from main's view or the engine's GET /capabilities.
declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const MARKER = 'sk-marker-value-never-shown'
const linux = recorded as CapabilityReport
const row = (id: string, display: string, over: Partial<AgentRow> = {}): AgentRow => ({ id, display, file: null, source: 'none', option: null, model: null, extraNames: [], env: [], invalid: false, ...over })
const view = (adapters: AgentRow[], over: Partial<AgentSettings> = {}): AgentSettings => ({ catalogue: 'ok', ignored: false, pending: false, adapters, ...over })
const table = (over: Record<string, Partial<AgentRow>> = {}): AgentRow[] => [
  row('codex', 'Codex', over.codex),
  row('claude', 'Claude Code', { env: [{ name: 'ANTHROPIC_API_KEY', set: false }], ...over.claude }),
  row('opencode', 'OpenCode', { option: { placeholder: 'PROVIDER/MODEL' }, ...over.opencode }),
]
const report = (tools: Partial<CapabilityTool>[]): CapabilityReport => ({ ...linux, tools: tools.map((t) => ({ id: 'x', kind: 'agent_cli', status: 'missing', version: '', reason: '', ...t })) })

let root: Root
let host: HTMLDivElement
const bridge = {
  request: vi.fn<(method: string, path: string, body?: unknown) => Promise<{ status: number; body: unknown }>>(),
  recordingSettings: vi.fn(),
  repositories: vi.fn(),
  agentSettings: vi.fn<() => Promise<AgentSettings>>(),
  chooseAgentBinary: vi.fn<(id: string) => Promise<AgentChangeResult>>(),
  connectFoundAgent: vi.fn<(id: string) => Promise<AgentChangeResult>>(),
  clearAgentBinary: vi.fn<(id: string) => Promise<AgentChangeResult>>(),
  setAgentModel: vi.fn<(id: string, model: string | null) => Promise<AgentChangeResult>>(),
  setAgentExtraNames: vi.fn<(id: string, names: string[]) => Promise<AgentChangeResult>>(),
  restartEngine: vi.fn<() => Promise<EngineRestartResult>>(),
}
let capabilities: CapabilityReport
beforeEach(() => {
  for (const m of Object.values(bridge)) m.mockReset()
  capabilities = linux
  bridge.request.mockImplementation(async () => ({ status: 200, body: capabilities }))
  bridge.recordingSettings.mockResolvedValue({ enabled: false, redactEnv: [], diffs: false, active: false, diffsActive: false, missing: [] })
  bridge.repositories.mockResolvedValue({ items: [], notice: null })
  bridge.agentSettings.mockResolvedValue(view(table()))
  Object.assign(window, { agentplane: bridge })
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
})

const q = (testId: string) => host.querySelector<HTMLElement>(`[data-testid="${testId}"]`)
const click = async (el: HTMLElement | null) => {
  expect(el).not.toBeNull()
  await act(async () => void el!.click())
}
const type = async (input: HTMLElement | null, text: string) => {
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, text)
    input!.dispatchEvent(new Event('input', { bubbles: true }))
  })
}
/** Opens Settings, Agents the way a person does. */
const openAgents = async (locale: 'en' | 'pl' = 'en') => {
  await act(async () =>
    root.render(
      <I18nProvider locale={locale}>
        <ThemeProvider initialChoice="dark">
          <Settings />
        </ThemeProvider>
      </I18nProvider>,
    ),
  )
  await click(q('settings-nav-agents'))
}
const capabilityReads = () => bridge.request.mock.calls.filter(([m, p]) => m === 'GET' && p === '/capabilities').length
const cards = () => [...host.querySelectorAll<HTMLElement>('section.st-agent')].map((s) => s.dataset.testid)

describe('Settings, Agents rows', () => {
  it('lists the adapters in the engine table order with their Detect status from GET /capabilities [F2.14-AC1]', async () => {
    capabilities = report([
      { id: 'claude', kind: 'agent_cli', status: 'detected_no_adapter' },
      { id: 'codex', kind: 'agent_adapter', status: 'available', version: '0.169.0' },
      { id: 'newagent', kind: 'agent_cli', status: 'missing' },
    ])
    bridge.agentSettings.mockResolvedValue(view(table({ codex: { file: 'codex', source: 'chosen' } })))
    await openAgents()
    expect(cards()).toEqual(['agent-codex', 'agent-claude', 'agent-opencode', 'agent-newagent'])
    expect(q('agent-status-codex')?.textContent).toContain('Ready')
    expect(q('agent-codex')?.textContent).toContain('0.169.0')
    expect(q('agent-file-codex')?.textContent).toBe('codex')
    // The engine reports an adapter it was started without as the plain CLI: shown as not configured.
    expect(q('agent-status-claude')?.textContent).toContain('Not connected')
    expect(q('agent-claude')?.textContent).toContain('Claude Code is already on this computer. Connect it')
    expect(q('agent-file-claude')?.textContent).toBe('Not chosen yet')
  })

  it('chooses, changes and clears a program by adapter id only and reads Detect again after the restart [F2.14-AC1]', async () => {
    await openAgents()
    const before = capabilityReads()
    const chosen = view(table({ claude: { file: 'claude', source: 'chosen' } }))
    bridge.chooseAgentBinary.mockResolvedValue({ ok: true, applied: 'restarted', settings: chosen })
    capabilities = report([{ id: 'claude', kind: 'agent_adapter', status: 'available', version: '2.0.1' }])
    await click(q('agent-choose-claude'))
    expect(bridge.chooseAgentBinary.mock.calls).toEqual([['claude']])
    expect(q('agent-file-claude')?.textContent).toBe('claude')
    expect(q('agents-restart-applied')).not.toBeNull()
    expect(capabilityReads()).toBe(before + 1)
    expect(q('agent-status-claude')?.textContent).toContain('Ready')
    expect(q('agent-choose-claude')?.textContent).toBe('Change…')

    bridge.clearAgentBinary.mockResolvedValue({ ok: true, applied: 'restarted', settings: view(table()) })
    await click(q('agent-clear-claude'))
    expect(bridge.clearAgentBinary.mock.calls).toEqual([['claude']])
    expect(q('agent-file-claude')?.textContent).toBe('Not chosen yet')
    expect(q('agent-clear-claude')).toBeNull()
  })

  it('says nothing when the dialog is cancelled and names the field when main refuses a change [F2.14-AC1]', async () => {
    await openAgents()
    bridge.chooseAgentBinary.mockResolvedValue({ ok: false, reason: 'cancelled' })
    await click(q('agent-choose-claude'))
    expect(q('agent-notice-claude')).toBeNull()
    bridge.chooseAgentBinary.mockResolvedValue({ ok: false, reason: 'invalid' })
    await click(q('agent-choose-claude'))
    expect(q('agent-notice-claude')?.textContent).toContain('use this file')
    bridge.chooseAgentBinary.mockRejectedValue(new Error('main did not answer'))
    await click(q('agent-choose-claude'))
    expect(q('agent-notice-claude')?.textContent).toBe("Your agent settings couldn't be saved.")
  })

  it('shows the restart notice while a change waits, and restarts only through main [F2.14-AC1]', async () => {
    await openAgents()
    const pending = view(table({ claude: { file: 'claude', source: 'chosen' } }), { pending: true })
    bridge.chooseAgentBinary.mockResolvedValue({ ok: true, applied: 'pending', settings: pending })
    await click(q('agent-choose-claude'))
    expect(q('agents-pending')?.textContent).toContain('takes effect after a restart')
    bridge.restartEngine.mockResolvedValue({ ok: false, reason: 'runs_active', settings: pending })
    await click(q('agents-restart'))
    expect(q('agents-restart-runs_active')).not.toBeNull()
    expect(q('agents-pending')).not.toBeNull()
    const before = capabilityReads()
    bridge.restartEngine.mockResolvedValue({ ok: true, settings: { ...pending, pending: false } })
    await click(q('agents-restart'))
    expect(q('agents-restart-applied')).not.toBeNull()
    expect(q('agents-pending')).toBeNull()
    expect(q('agents-restart')).toBeNull()
    expect(capabilityReads()).toBe(before + 1)
  })

  it('reads the rows again from main after a refresh, never from component state [F2.14-AC1]', async () => {
    await openAgents()
    expect(q('agent-file-claude')?.textContent).toBe('Not chosen yet')
    bridge.agentSettings.mockResolvedValue(view(table({ claude: { file: 'claude', source: 'chosen' } }), { pending: true }))
    act(() => root.unmount())
    root = createRoot(host)
    await openAgents()
    expect(bridge.agentSettings).toHaveBeenCalledTimes(2)
    expect(q('agent-file-claude')?.textContent).toBe('claude')
    expect(q('agents-pending')).not.toBeNull()
  })

  it('saves the OpenCode model and extra names as text, and only OpenCode has a model field [F2.14-AC1]', async () => {
    await openAgents()
    expect(q('agent-model-claude')).toBeNull()
    bridge.setAgentModel.mockResolvedValue({ ok: false, reason: 'invalid' })
    await type(q('agent-model-opencode'), ' nomodel ')
    await click(q('agent-model-save-opencode'))
    expect(bridge.setAgentModel.mock.calls).toEqual([['opencode', 'nomodel']])
    expect(q('agent-notice-opencode')?.textContent).toContain('PROVIDER/MODEL')
    bridge.setAgentModel.mockResolvedValue({ ok: true, applied: 'restarted', settings: view(table()) })
    await type(q('agent-model-opencode'), '')
    await click(q('agent-model-save-opencode'))
    expect(bridge.setAgentModel.mock.calls[1]).toEqual(['opencode', null])

    const saved = view(table({ opencode: { extraNames: ['OPENAI_API_KEY', 'HOME'], env: [{ name: 'OPENAI_API_KEY', set: false }, { name: 'HOME', set: true }] } }))
    bridge.setAgentExtraNames.mockResolvedValue({ ok: true, applied: 'restarted', settings: saved })
    await type(q('agent-names-opencode'), 'OPENAI_API_KEY, HOME')
    expect(q('agent-names-unsaved-opencode')).not.toBeNull()
    await click(q('agent-names-save-opencode'))
    expect(bridge.setAgentExtraNames.mock.calls).toEqual([['opencode', ['OPENAI_API_KEY', 'HOME']]])
    expect((q('agent-names-opencode') as HTMLInputElement).value).toBe('OPENAI_API_KEY HOME')
    expect(q('agent-names-unsaved-opencode')).toBeNull()
  })

  it('keeps an unsaved model and names draft across a pane switch [F2.14-AC1]', async () => {
    await openAgents()
    await type(q('agent-model-opencode'), 'openai/gpt-5')
    await type(q('agent-names-claude'), 'EXTRA_NAME')
    await click(q('settings-nav-about'))
    expect(q('settings-agents')).toBeNull()
    await click(q('settings-nav-agents'))
    expect((q('agent-model-opencode') as HTMLInputElement).value).toBe('openai/gpt-5')
    expect((q('agent-names-claude') as HTMLInputElement).value).toBe('EXTRA_NAME')
    expect(q('agent-names-unsaved-claude')).not.toBeNull()
    expect(bridge.setAgentModel).not.toHaveBeenCalled()
  })

  it('reads Detect again after a restart that failed, since the engine may have stopped [F2.14-AC1]', async () => {
    bridge.agentSettings.mockResolvedValue(view(table(), { pending: true }))
    await openAgents()
    const before = capabilityReads()
    bridge.restartEngine.mockResolvedValue({ ok: false, reason: 'failed', settings: view(table(), { pending: true }) })
    await click(q('agents-restart'))
    expect(q('agents-restart-failed')?.getAttribute('role')).toBe('alert')
    expect(capabilityReads()).toBe(before + 1)
    bridge.restartEngine.mockResolvedValue({ ok: false, reason: 'runs_active', settings: view(table(), { pending: true }) })
    await click(q('agents-restart'))
    expect(capabilityReads()).toBe(before + 1)
  })

  it('shows each environment name as set or not set, with the remedies, and never a value [F2.14-AC1]', async () => {
    vi.stubEnv('ANTHROPIC_API_KEY', MARKER)
    bridge.agentSettings.mockResolvedValue(view(table({ claude: { env: [{ name: 'ANTHROPIC_API_KEY', set: true }, { name: 'HOME', set: false }] } })))
    await openAgents()
    const env = q('agent-env-claude')!
    expect([...env.querySelectorAll('li')].map((li) => li.textContent)).toEqual(['ANTHROPIC_API_KEY✓ set', 'HOME○ not set in the app\'s environment'])
    expect(q('agent-env-help-claude')?.textContent).toContain('launchctl setenv NAME')
    expect(q('agent-env-help-claude')?.textContent).toContain('environment.d')
    expect(host.innerHTML).not.toContain(MARKER)
    vi.unstubAllEnvs()
  })

  it('[F2.14a-AC7] a name the login shell could not give shows why, with the shell remedy first and launchctl as an override', async () => {
    bridge.agentSettings.mockResolvedValue(view(table({ claude: { env: [{ name: 'ANTHROPIC_API_KEY', set: false, reason: 'timed_out' }, { name: 'HOME', set: true }] } })))
    await openAgents()
    expect(q('agent-env-reason-claude-ANTHROPIC_API_KEY')?.textContent).toBe('The login shell did not finish within 5 seconds and was stopped. Check your shell startup files.')
    expect(q('agent-env-reason-claude-HOME')).toBeNull()
    const help = q('agent-env-help-claude')!.textContent!
    expect(help).toContain('login shell')
    expect(help).toContain('~/.zshrc')
    expect(help.indexOf('~/.zshrc')).toBeLessThan(help.indexOf('launchctl setenv NAME'))
    act(() => root.unmount())
    root = createRoot(host)
    await openAgents('pl')
    expect(q('agent-env-reason-claude-ANTHROPIC_API_KEY')?.textContent).toBe('Powłoka logowania nie skończyła w ciągu 5 sekund i została zatrzymana. Sprawdź pliki startowe powłoki.')
    expect(q('agent-env-help-claude')!.textContent).toContain('launchctl setenv NAME')
  })

  it('[F2.14a-AC7] every login shell reason has its own text in EN and PL', async () => {
    const reasons = ['no_shell', 'unsupported_shell', 'timed_out', 'exit_failed', 'unreadable'] as const
    bridge.agentSettings.mockResolvedValue(view(table({ claude: { env: reasons.map((reason) => ({ name: `K_${reason}`, set: false, reason })) } })))
    for (const locale of ['en', 'pl'] as const) {
      act(() => root.unmount())
      root = createRoot(host)
      await openAgents(locale)
      const texts = reasons.map((r) => q(`agent-env-reason-claude-K_${r}`)?.textContent ?? '')
      expect(texts.every((t) => t.length > 0 && !t.includes('settings.agents'))).toBe(true)
      expect(new Set(texts).size).toBe(reasons.length)
    }
  })

  it('says the adapter table could not be read and offers a restart (spec Failure behavior) [F2.14-AC1]', async () => {
    bridge.agentSettings.mockResolvedValue(view([], { catalogue: 'failed' }))
    await openAgents()
    expect(q('agents-table-failed')?.textContent).toContain('be loaded')
    expect(q('agents-table-failed')?.getAttribute('role')).toBe('alert')
    // Neutral about the sidecar environment: what main does with provider names is main's (ADR-0062).
    expect(q('agents-table-failed')?.textContent).not.toMatch(/key|removed/i)
    expect(q('agents-restart')).not.toBeNull()
    // Without a table there is nothing to configure; the report's rows are still shown.
    expect(q('agent-config-codex')).toBeNull()
    expect(q('agent-codex')).not.toBeNull()
  })

  it('says agents.json was ignored, and marks a row the engine refused at start [F2.14-AC1]', async () => {
    bridge.agentSettings.mockResolvedValue(view(table({ opencode: { file: 'opencode', source: 'chosen', invalid: true } }), { ignored: true }))
    await openAgents()
    expect(q('agents-table-ignored')?.textContent).toContain('no agent is connected')
    expect(q('agent-invalid-opencode')).not.toBeNull()
    expect(q('agent-invalid-claude')).toBeNull()
  })

  it('shows Codex from AGENTPLANE_CODEX_BIN as the deprecated read-only source, and a chosen path wins [F2.14-AC7]', async () => {
    bridge.agentSettings.mockResolvedValue(view(table({ codex: { file: 'codex-env', source: 'env_fallback' } })))
    await openAgents()
    expect(q('agent-fallback-codex')?.textContent).toBe('from AGENTPLANE_CODEX_BIN (deprecated)')
    expect(q('agent-clear-codex')).toBeNull()
    expect(q('agent-choose-codex')?.textContent).toBe('Choose program…')
    bridge.chooseAgentBinary.mockResolvedValue({ ok: true, applied: 'restarted', settings: view(table({ codex: { file: 'codex', source: 'chosen' } })) })
    await click(q('agent-choose-codex'))
    expect(q('agent-file-codex')?.textContent).toBe('codex')
    expect(q('agent-fallback-codex')).toBeNull()
    expect(q('agent-clear-codex')).not.toBeNull()
  })

  it('is localised [F2.14-AC7]', async () => {
    bridge.agentSettings.mockResolvedValue(view(table({ codex: { file: 'codex', source: 'env_fallback' } }), { pending: true }))
    await openAgents('pl')
    expect(q('agent-fallback-codex')?.textContent).toBe('z AGENTPLANE_CODEX_BIN (przestarzałe)')
    expect(q('agents-restart')?.textContent).toBe('Uruchom ponownie')
    expect(q('agent-claude')?.textContent).toContain('nieustawiona w środowisku aplikacji')
  })

  it('sends only ids, the model text and names over the bridge [F2.14-AC1]', async () => {
    await openAgents()
    bridge.chooseAgentBinary.mockResolvedValue({ ok: false, reason: 'cancelled' })
    bridge.setAgentExtraNames.mockResolvedValue({ ok: false, reason: 'invalid' })
    await click(q('agent-choose-codex'))
    await click(q('agent-names-save-claude'))
    expect(bridge.chooseAgentBinary.mock.calls).toEqual([['codex']])
    expect(bridge.setAgentExtraNames.mock.calls).toEqual([['claude', []]])
    expect(bridge.request.mock.calls.every(([, p]) => p === '/capabilities')).toBe(true)
  })
})

describe('agent settings model', () => {
  it('maps an adapter the engine was started without to its not-configured row', () => {
    const base = { id: 'claude', version: '', reason: '' }
    expect(settingsTool({ ...base, kind: 'agent_cli', status: 'detected_no_adapter' })).toMatchObject({ kind: 'agent_adapter', status: 'not_configured', reason: 'found_on_path' })
    expect(settingsTool({ ...base, kind: 'agent_cli', status: 'missing' })).toMatchObject({ kind: 'agent_adapter', status: 'not_configured', reason: 'no_binary_configured' })
    const error = { ...base, kind: 'agent_cli', status: 'error', reason: 'probe_failed' }
    expect(settingsTool(error)).toBe(error)
  })
  it('keeps the report rows alone when there is no table', () => {
    expect(agentLines(null, report([{ id: 'gemini' }, { id: 'codex', kind: 'agent_adapter' }])).map((l) => l.id)).toEqual(['codex', 'gemini'])
    expect(agentLines(view(table()), null).map((l) => [l.id, l.tool])).toEqual([['codex', undefined], ['claude', undefined], ['opencode', undefined]])
  })
  it('maps change and restart answers to notices', () => {
    expect(changeOutcome(null)).toEqual({ kind: 'row', failure: 'not_saved' })
    expect(changeOutcome({ ok: false, reason: 'no_option' })).toEqual({ kind: 'row', failure: 'unknown_adapter' })
    expect(changeOutcome({ ok: true, applied: 'failed', settings: view([]) })).toEqual({ kind: 'saved', restart: 'failed' })
    expect(changeOutcome({ ok: true, applied: 'pending', settings: view([]) })).toEqual({ kind: 'saved', restart: null })
    expect(restartOutcome(null)).toBe('failed')
    expect(restartOutcome({ ok: false, reason: 'unknown', settings: view([]) })).toBe('unknown')
    expect(tableNotice(view([], { catalogue: 'failed', ignored: true }))).toBe('settings.agents.tableFailed')
    expect(tableNotice(view([]))).toBeNull()
  })
})

describe('Settings, Agents on Windows (ADR-0087)', () => {
  it('keeps only Disconnect, for a program chosen earlier', async () => {
    capabilities = { ...report([{ id: 'codex', kind: 'agent_adapter', status: 'unsupported_platform' }]), engine: { ...linux.engine, os: 'windows' } }
    bridge.agentSettings.mockResolvedValue(view(table({ codex: { file: 'codex.exe', source: 'chosen' } })))
    await openAgents()
    expect(q('agents-windows')).not.toBeNull()
    expect(cards()).toEqual(['agent-codex'])
    expect([...q('agent-codex')!.querySelectorAll('button')].map((b) => b.textContent)).toEqual(['Disconnect'])
    bridge.clearAgentBinary.mockResolvedValue({ ok: true, applied: 'restarted', settings: view(table()) })
    await click(q('agent-clear-codex'))
    expect(bridge.clearAgentBinary.mock.calls).toEqual([['codex']])
    expect(cards()).toEqual([])
  })
})

describe('Settings, Agents: Connect (F2.14 requirement 1a, ADR-0088)', () => {
  const found = { id: 'claude', kind: 'agent_cli' as const, status: 'detected_no_adapter' as const }

  it('[F2.14-AC11] connects a program found on this computer by id and keeps Choose program as the second choice', async () => {
    capabilities = report([found])
    await openAgents()
    expect(q('agent-connect-claude')?.className).toContain('primary')
    expect(q('agent-choose-claude')?.className).not.toContain('primary')
    expect(q('agent-claude')?.textContent).not.toContain('PATH')
    bridge.chooseAgentBinary.mockRejectedValue(new Error('not used'))
    bridge.connectFoundAgent.mockResolvedValue({ ok: true, applied: 'restarted', settings: view(table({ claude: { file: 'claude', source: 'chosen' } })) })
    await click(q('agent-connect-claude'))
    expect(bridge.connectFoundAgent.mock.calls).toEqual([['claude']])
    expect(q('agent-file-claude')?.textContent).toBe('claude')
    expect(q('agent-connect-claude')).toBeNull()
    expect(q('agents-restart-applied')).not.toBeNull()
  })

  it('[F2.14-AC11] says nothing on Cancel and says so when the program is gone', async () => {
    capabilities = report([found])
    await openAgents()
    bridge.connectFoundAgent.mockResolvedValue({ ok: false, reason: 'cancelled' })
    await click(q('agent-connect-claude'))
    expect(q('agent-notice-claude')).toBeNull()
    bridge.connectFoundAgent.mockResolvedValue({ ok: false, reason: 'not_found' })
    await click(q('agent-connect-claude'))
    expect(q('agent-notice-claude')?.textContent).toContain('Choose program')
  })

  it('[F2.14-AC11] says that a standalone program is needed when a connected one does not start', async () => {
    capabilities = report([{ id: 'claude', kind: 'agent_adapter', status: 'error', reason: 'probe_failed' }])
    bridge.agentSettings.mockResolvedValue(view(table({ claude: { file: 'claude', source: 'chosen' } })))
    await openAgents()
    expect(q('agent-claude')?.textContent).toContain('standalone program')
  })

  it('[F2.14-AC11] offers Connect only for a found program, nothing chosen, on a system with agents', () => {
    const line = (reason: string, over: Partial<AgentRow> = {}) => ({ id: 'claude', tool: { ...found, kind: 'agent_adapter' as const, status: 'not_configured' as const, version: '', reason }, config: row('claude', 'Claude Code', over) })
    expect(canConnect(line('found_on_path'), 'linux')).toBe(true)
    expect(canConnect(line('found_on_path'), 'darwin')).toBe(true)
    expect(canConnect(line('found_on_path'), 'windows')).toBe(false)
    expect(canConnect(line('no_binary_configured'), 'linux')).toBe(false)
    expect(canConnect(line('platform_not_supported'), 'linux')).toBe(false)
    expect(canConnect(line('found_on_path', { file: 'claude', source: 'chosen' }), 'linux')).toBe(false)
    expect(canConnect(line('found_on_path', { file: 'codex', source: 'env_fallback' }), 'linux')).toBe(false)
    expect(canConnect({ id: 'claude', tool: line('found_on_path').tool }, 'linux')).toBe(false)
  })

  it('[F2.14-AC11] shows no Connect on Windows', async () => {
    capabilities = { ...report([found]), engine: { ...linux.engine, os: 'windows' } }
    await openAgents()
    expect(q('agent-choose-claude')).toBeNull()
    expect(q('agent-connect-claude')).toBeNull()
  })

  const claude = (set: string[], over: Partial<AgentRow> = {}) =>
    row('claude', 'Claude Code', { file: 'claude', source: 'chosen', providerNames: ['ANTHROPIC_API_KEY', 'CLAUDE_CODE_OAUTH_TOKEN'], env: ['ANTHROPIC_API_KEY', 'CLAUDE_CODE_OAUTH_TOKEN', ...(over.extraNames ?? [])].map((name) => ({ name, set: set.includes(name) })), ...over })

  it('[F2.14-AC11] a missing key is one sentence outside the closed Advanced section', async () => {
    bridge.agentSettings.mockResolvedValue(view([claude([])]))
    await openAgents()
    expect(q('agent-missing-claude')?.textContent).toContain('ANTHROPIC_API_KEY or CLAUDE_CODE_OAUTH_TOKEN')
    expect(q('agent-advanced-claude')?.hasAttribute('open')).toBe(false)
    expect(q('agent-advanced-claude')?.contains(q('agent-env-claude'))).toBe(true)
    expect(q('agent-advanced-claude')?.contains(q('agent-names-claude'))).toBe(true)
    expect(q('agent-advanced-claude')?.contains(q('agent-missing-claude'))).toBe(false)
  })

  it('[F2.14-AC11] either provider name is enough; an extra name that is not set is still missing', () => {
    expect(missingKeys(claude(['ANTHROPIC_API_KEY']))).toEqual([])
    expect(missingKeys(claude(['CLAUDE_CODE_OAUTH_TOKEN'], { extraNames: ['OTHER_KEY'] }))).toEqual([['OTHER_KEY']])
    expect(missingKeys(claude(['ANTHROPIC_API_KEY'], { extraNames: ['ANTHROPIC_API_KEY'] }))).toEqual([])
    expect(missingKeys(row('codex', 'Codex'))).toEqual([])
  })

  it('[F2.14-AC11] says nothing about keys for an agent that is not connected', async () => {
    bridge.agentSettings.mockResolvedValue(view([claude([], { file: null, source: 'none' })]))
    await openAgents()
    expect(q('agent-missing-claude')).toBeNull()
  })
})
