import type { ReactNode } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { afterEach, describe, expect, it, vi } from 'vitest'
import recorded from './fixtures/capabilities-linux.json'
import nodeTypes from './fixtures/node-types.json'
import type { CapabilityReport, CapabilityTool, CapabilityView } from '../src/capabilities'
import { ThemeProvider } from '../src/theme'
import { SECTIONS, Settings } from '../src/settings'
import { AboutPane, diagnosticsText } from '../src/settings/about'
import { translate } from '../src/i18n'
import { AgentsPane, agentRows } from '../src/settings/agents'
import { EngineGroup, ExecutionGroup } from '../src/settings/groups'
import type { ExecutionSettingsState } from '../src/settings/useExecutionSettings'
import { diffsSessionKey, draftAfterToggle, namesDirty, noticeOf, sessionKey, shellLogsSessionKey } from '../src/settings/recording'

const linux = recorded as CapabilityReport
const withTools = (tools: Partial<CapabilityTool>[]): CapabilityReport => ({ ...linux, tools: tools.map((t) => ({ id: 'x', kind: 'agent_cli', status: 'missing', version: '', reason: '', ...t })) })
const render = (node: ReactNode) =>
  renderToStaticMarkup(
    <>
      <ThemeProvider initialChoice="dark">{node}</ThemeProvider>
    </>,
  )
const noop = () => undefined

describe('Settings sections', () => {
  it('lists the nine sections in order (Repositories second), with Secrets and Policy inert [F2.5f-AC1]', () => {
    expect(SECTIONS.map((s) => s.id)).toEqual(['general', 'repositories', 'recording', 'execution', 'agents', 'engine', 'secrets', 'policy', 'about'])
    const out = render(<Settings />)
    expect(out).toContain('aria-label="Search sections"')
    expect(out).not.toContain('id="st-recording"')
    expect(out).not.toContain('id="st-engine"')
    for (const id of ['secrets', 'policy']) {
      const entry = new RegExp(`<(\\w+)[^>]*data-testid="settings-nav-${id}"[^>]*>`).exec(out)
      expect(entry?.[1], id).toBe('div')
      expect(entry?.[0], id).toContain('aria-disabled="true"')
      expect(entry?.[0], id).not.toMatch(/tabindex|onclick/i)
    }
    expect(out).toMatch(/<button[^>]*aria-current="true"[^>]*data-testid="settings-nav-general"/)
  })
  it('shows the default number of attempts of the engine', () => {
    expect(render(<Settings initialGroup="execution" />)).toContain('3 attempts')
  })
  it('opened for the Recording group marks it as the current section (F2.7 Data tab link)', () => {
    expect(render(<Settings initialGroup="recording" />)).toMatch(/<button[^>]*aria-current="true"[^>]*data-testid="settings-nav-recording"/)
  })
})

describe('rows without a backing contract', () => {
  it('are disabled and say Soon; the retry budget shows the loop default [F2.5f-AC2]', () => {
    const out = render(<><Settings /><Settings initialGroup="execution" /><Settings initialGroup="engine" /></>)
    const rows = out.split('<div class="st-row')
    for (const id of ['settings-graph-folder', 'settings-store']) {
      const row = rows.find((r) => r.includes(`data-testid="${id}"`)) ?? ''
      expect(row, id).toContain('Soon')
      expect(row, id).toMatch(/disabled=""/)
    }
    // F2.5i: Default max concurrency has a backing contract (main's execution.json), so it is not Soon;
    // before main's view has answered its stepper waits, disabled, on the serve default.
    const concurrency = rows.find((r) => r.includes('data-testid="settings-concurrency-row"')) ?? ''
    expect(concurrency).not.toContain('Soon')
    expect(out).toMatch(/data-testid="settings-concurrency"[\s\S]*?<button[^>]*disabled=""[\s\S]*?>2<[\s\S]*?<button[^>]*disabled=""/)
    // The engine's own loop default: node-types.json is pinned to the Go catalogue by cmd/tarmind/catalogue_test.go.
    const attempts = nodeTypes.shell.loop.fields.find((f) => f.key === 'max_attempts')?.default
    expect(attempts).toBeTypeOf('number')
    expect(out).toContain(`data-testid="settings-retry">${attempts} attempts<`)
  })
})

describe('record run values', () => {
  it('is a native, labelled checkbox that starts off [F2.5f-AC3]', () => {
    const out = render(<Settings initialGroup="recording" />)
    const box = /<input[^>]*data-testid="values-record"[^>]*>/.exec(out)?.[0] ?? ''
    expect(box).toContain('type="checkbox"')
    expect(box).not.toMatch(/\schecked/)
    const id = /id="([^"]+)"/.exec(box)?.[1]
    expect(out).toContain(`for="${id}"`)
  })
  it('maps save results and never reports a failed save as saved [F2.5f-AC3]', () => {
    expect(noticeOf({ ok: true, settings: { enabled: true, redactEnv: [], diffs: false, shellLogs: false, active: false, diffsActive: false, shellLogsActive: false, resumable: false, resumableActive: false, resumableSupported: true, missing: [] } })).toEqual({ kind: 'saved' })
    expect(noticeOf({ ok: false, code: 'invalid', name: 'A=B' })).toEqual({ kind: 'invalid', name: 'A=B' })
    expect(noticeOf({ ok: false, code: 'save_failed' })).toEqual({ kind: 'failed' })
    expect(noticeOf(null)).toEqual({ kind: 'failed' })
  })
  it('tells a typed names draft from the saved list, so a toggle keeps an unsaved draft [F2.5f-AC3]', () => {
    expect(namesDirty('GITHUB_TOKEN', ['GITHUB_TOKEN'])).toBe(false)
    expect(namesDirty(' GITHUB_TOKEN, ', ['GITHUB_TOKEN'])).toBe(false)
    expect(namesDirty('GITHUB_TOKEN NPM_TOKEN', ['GITHUB_TOKEN'])).toBe(true)
    expect(namesDirty('NPM_TOKEN GITHUB_TOKEN', ['GITHUB_TOKEN', 'NPM_TOKEN'])).toBe(true)
    expect(namesDirty('', [])).toBe(false)
  })
  it('after a toggle, a clean draft follows the saved list and a typed draft stays [F2.5f-AC3]', () => {
    expect(draftAfterToggle('GITHUB_TOKEN', ['GITHUB_TOKEN'], ['GITHUB_TOKEN'])).toBe('GITHUB_TOKEN')
    expect(draftAfterToggle(' GITHUB_TOKEN,', ['GITHUB_TOKEN'], ['GITHUB_TOKEN'])).toBe('GITHUB_TOKEN')
    expect(draftAfterToggle('GITHUB_TOKEN NPM_TOKEN', ['GITHUB_TOKEN'], ['GITHUB_TOKEN'])).toBe('GITHUB_TOKEN NPM_TOKEN')
  })
  it('states next to the switch, visibly and in its description, that only listed variables are hidden (ADR-0023) [F2.5f-AC3]', () => {
    const text = 'saved as it is'
    const out = render(<Settings initialGroup="recording" />)
    const box = /<input[^>]*data-testid="values-record"[^>]*>/.exec(out)?.[0] ?? ''
    const described = /aria-describedby="([^"]+)"/.exec(box)?.[1]?.split(' ') ?? []
    expect(described.length).toBe(2)
    const warning = new RegExp(`<span id="${described[1]}" class="st-warn">([^<]+)</span>`).exec(out)?.[1] ?? ''
    expect(warning).toContain(text)
    const details = /<details[\s\S]*?<\/details>/.exec(out)?.[0] ?? ''
    expect(details).not.toContain(text)
  })
  it('reports the session the running engine has', () => {
    expect(sessionKey({ enabled: true, redactEnv: [], diffs: false, shellLogs: false, active: true, diffsActive: false, shellLogsActive: false, resumable: false, resumableActive: false, resumableSupported: true, missing: [] })).toBe('settings.values.sessionOn')
    expect(sessionKey({ enabled: true, redactEnv: ['A'], diffs: false, shellLogs: false, active: false, diffsActive: false, shellLogsActive: false, resumable: false, resumableActive: false, resumableSupported: true, missing: ['A'] })).toBe('settings.values.sessionMissing')
    expect(sessionKey({ enabled: false, redactEnv: [], diffs: false, shellLogs: false, active: false, diffsActive: false, shellLogsActive: false, resumable: false, resumableActive: false, resumableSupported: true, missing: [] })).toBe('settings.values.sessionOff')
  })
  it('[F2.10-AC3] offers "Record file diffs" as its own labelled checkbox, off, with the content warning in its description', () => {
    const text = 'saved as it is'
    const out = render(<Settings initialGroup="recording" />)
    const box = /<input[^>]*data-testid="diffs-record"[^>]*>/.exec(out)?.[0] ?? ''
    expect(box).toContain('type="checkbox"')
    expect(box).not.toMatch(/\schecked/)
    expect(out).toContain(`for="${/id="([^"]+)"/.exec(box)?.[1]}"`)
    const described = /aria-describedby="([^"]+)"/.exec(box)?.[1]?.split(' ') ?? []
    const warning = new RegExp(`<span id="${described[1]}" class="st-warn">([^<]+)</span>`).exec(out)?.[1] ?? ''
    expect(warning).toContain(text)
  })
  it('[F2.10-AC3] reports the diff recording of the running engine on its own line', () => {
    expect(diffsSessionKey({ enabled: false, redactEnv: [], diffs: true, shellLogs: false, active: false, diffsActive: true, shellLogsActive: false, resumable: false, resumableActive: false, resumableSupported: true, missing: [] })).toBe('settings.diffs.sessionOn')
    expect(diffsSessionKey({ enabled: false, redactEnv: ['A'], diffs: true, shellLogs: false, active: false, diffsActive: false, shellLogsActive: false, resumable: false, resumableActive: false, resumableSupported: true, missing: ['A'] })).toBe('settings.diffs.sessionMissing')
    expect(diffsSessionKey({ enabled: true, redactEnv: ['A'], diffs: false, shellLogs: false, active: false, diffsActive: false, shellLogsActive: false, resumable: false, resumableActive: false, resumableSupported: true, missing: ['A'] })).toBe('settings.diffs.sessionOff')
    expect(sessionKey({ enabled: false, redactEnv: ['A'], diffs: true, shellLogs: false, active: false, diffsActive: false, shellLogsActive: false, resumable: false, resumableActive: false, resumableSupported: true, missing: ['A'] })).toBe('settings.values.sessionOff')
  })
})

describe('keep full Shell logs (F3.5 requirement 10, criterion 15)', () => {
  it('is a native, labelled checkbox that starts off, described with what it stores and that the store grows until runs prune', () => {
    const [label, warning, grows] = ['Keep full Shell logs', 'complete stdout and stderr', 'runs prune']
    const out = render(<Settings initialGroup="recording" />)
    const box = /<input[^>]*data-testid="shell-logs-record"[^>]*>/.exec(out)?.[0] ?? ''
    expect(box).toContain('type="checkbox"')
    expect(box).not.toMatch(/\schecked/)
    const id = /id="([^"]+)"/.exec(box)?.[1]
    expect(out).toContain(`<label for="${id}">${label}</label>`)
    const described = /aria-describedby="([^"]+)"/.exec(box)?.[1]?.split(' ') ?? []
    expect(described.length).toBe(2)
    const hint = new RegExp(`id="${described[0]}"[^>]*>([^<]+)<`).exec(out)?.[1] ?? ''
    expect(hint).toContain(grows)
    const warn = new RegExp(`<span id="${described[1]}" class="st-warn">([^<]+)</span>`).exec(out)?.[1] ?? ''
    expect(warn).toContain(warning)
  })
  it('reports whether the running engine keeps Shell logs on its own line', () => {
    const base = { enabled: false, redactEnv: ['A'], diffs: false, active: false, diffsActive: false }
    expect(shellLogsSessionKey({ ...base, shellLogs: true, shellLogsActive: true, resumable: false, resumableActive: false, resumableSupported: true, missing: [] })).toBe('settings.shellLogs.sessionOn')
    expect(shellLogsSessionKey({ ...base, shellLogs: true, shellLogsActive: false, resumable: false, resumableActive: false, resumableSupported: true, missing: ['A'] })).toBe('settings.shellLogs.sessionMissing')
    expect(shellLogsSessionKey({ ...base, shellLogs: false, shellLogsActive: false, resumable: false, resumableActive: false, resumableSupported: true, missing: ['A'] })).toBe('settings.shellLogs.sessionOff')
  })
})

describe('engine status', () => {
  const status = (view: CapabilityView, lost = false) => /data-state="(\w+)"/.exec(render(<EngineGroup view={view} lost={lost} />))?.[1]
  it('is not connected once the app reports the connection lost, even after a good read', () => {
    expect(status({ state: 'loaded', report: linux, refreshing: false }, true)).toBe('bad')
  })
  it('is connected for any answer, not connected only when unreachable', () => {
    expect(status({ state: 'loaded', report: linux, refreshing: false })).toBe('ok')
    expect(status({ state: 'failed', status: 503 })).toBe('ok')
    expect(status({ state: 'disconnected' })).toBe('bad')
    expect(status({ state: 'loading' })).toBe('checking')
  })
})

describe('Agents', () => {
  it('shows agent rows only, known agents in order and unknown ones last as received [F2.5f-AC4]', () => {
    const report = withTools([
      { id: 'git', kind: 'tool' },
      { id: 'newagent', kind: 'agent_cli' },
      { id: 'gemini' },
      { id: 'claude' },
      { id: 'codex', kind: 'agent_adapter' },
      { id: 'docker', kind: 'tool' },
    ])
    expect(agentRows(report).map((t) => t.id)).toEqual(['codex', 'claude', 'gemini', 'newagent'])
    const out = render(<AgentsPane view={{ state: 'loaded', report, refreshing: false }} onCheck={noop} onRetry={noop} />)
    expect(out).not.toContain('data-testid="agent-git"')
    expect(out).toContain('newagent')
  })
  it('says once on Windows that agents do not run, and invites to connect nothing', () => {
    const report = { ...withTools([{ id: 'codex', kind: 'agent_adapter', status: 'unsupported_platform' }, { id: 'claude', status: 'detected_no_adapter' }]), engine: { ...linux.engine, os: 'windows' } }
    const out = render(<AgentsPane view={{ state: 'loaded', report, refreshing: false }} onCheck={noop} onRetry={noop} />)
    expect(out.split('Agents don&#x27;t run on Windows yet.')).toHaveLength(2)
    expect(out).not.toContain('Connect the ones')
    expect(out).not.toContain('Choose program')
  })
  it('lists the probe checks and the sign-in note for an available Codex [F2.5f-AC4]', () => {
    const report = withTools([{ id: 'codex', kind: 'agent_adapter', status: 'available', version: '0.169.0' }, { id: 'claude', status: 'detected_no_adapter' }])
    const out = render(<AgentsPane view={{ state: 'loaded', report, refreshing: false }} onCheck={noop} onRetry={noop} />)
    const codex = /data-testid="agent-codex"[\s\S]*?<\/section>/.exec(out)?.[0] ?? ''
    expect(codex).toContain('The program is there and can start')
    expect(codex).toContain('version 0.169.0')
    expect(codex).toContain('see whether you')
    const claude = /data-testid="agent-claude"[\s\S]*?<\/section>/.exec(out)?.[0] ?? ''
    expect(claude).not.toContain('The program is there and can start')
  })
  it('draws a missing adapter as a warning and a missing agent CLI as neutral, as Welcome does (#220 D1) [F2.5f-AC6]', () => {
    const report = withTools([{ id: 'codex', kind: 'agent_adapter', status: 'missing' }, { id: 'claude', kind: 'agent_cli', status: 'missing' }, { id: 'gemini', kind: 'agent_cli', status: 'error' }])
    const out = render(<AgentsPane view={{ state: 'loaded', report, refreshing: false }} onCheck={noop} onRetry={noop} />)
    const pill = (id: string) => /class="st-pl ([a-z]+)"/.exec(new RegExp(String.raw`data-testid="agent-${id}"[\s\S]*?</section>`).exec(out)?.[0] ?? '')?.[1]
    expect(pill('codex')).toBe('wn')
    expect(pill('claude')).toBe('nt')
    expect(pill('gemini')).toBe('bad')
  })
  it('says when the engine cannot be reached, with Retry', () => {
    const out = render(<AgentsPane view={{ state: 'disconnected' }} onCheck={noop} onRetry={noop} />)
    expect(out).toContain('data-testid="agents-disconnected"')
    expect(out).toContain('data-testid="agents-retry"')
  })
})

describe('connection lost after a good read (#241)', () => {
  afterEach(() => vi.unstubAllGlobals())
  const loaded: CapabilityView = { state: 'loaded', report: linux, refreshing: false }
  it('Agents shows the disconnected card with Retry instead of the last report', () => {
    const out = render(<AgentsPane view={loaded} lost onCheck={noop} onRetry={noop} />)
    expect(out).toContain('data-testid="agents-disconnected"')
    expect(out).toContain('data-testid="agents-retry"')
    expect(out).not.toContain('data-testid="agent-codex"')
  })
  it('Agents still shows the report while connected', () => {
    expect(render(<AgentsPane view={loaded} onCheck={noop} onRetry={noop} />)).toContain('data-testid="agent-codex"')
  })
  it('shows the Git version, which setup only mentions when something is wrong (ADR-0087)', () => {
    vi.stubGlobal('window', {})
    const git = /data-testid="about-git">([^<]*)</.exec(render(<AboutPane view={loaded} />))?.[1]
    expect(git).toBe(linux.tools.find((t) => t.id === 'git')!.version)
  })
  it('About shows the engine row as a dash, not the stale version', () => {
    vi.stubGlobal('window', {})
    const engine = (out: string) => /data-testid="about-engine">([^<]*)</.exec(out)?.[1]
    expect(engine(render(<AboutPane view={loaded} lost />))).toBe('—')
    expect(engine(render(<AboutPane view={loaded} />))).toContain(linux.engine.version)
  })
})

describe('About', () => {
  it('copies versions and statuses only [F2.5f-AC5]', () => {
    const text = diagnosticsText('0.14.0', linux)
    expect(text.split('\n')[0]).toBe('app 0.14.0')
    expect(text).toContain('engine 0.0.0-dev linux/amd64')
    expect(text).toContain('codex not_configured (no_binary_configured)')
    expect(text).not.toMatch(/[/\\]{1}[a-z]+[/\\]/i)
    expect(diagnosticsText('', null)).toBe('app unknown')
  })
})

describe('Settings screen-reader announcements (#239)', () => {
  it('keeps the About copy result in the accessibility tree while empty', () => {
    vi.stubGlobal('window', {})
    const out = render(<AboutPane view={{ state: 'disconnected' }} />)
    vi.unstubAllGlobals()
    const span = /<span[^>]*data-testid="about-copy-result"[^>]*>/.exec(out)?.[0] ?? ''
    expect(span).toContain('role="status"')
    expect(span).toContain('aria-atomic="true"')
  })
  it('describes each Check again button with the check-all note', () => {
    const report = withTools([{ id: 'codex' }, { id: 'claude' }])
    const out = render(<AgentsPane view={{ state: 'loaded', report, refreshing: false }} onCheck={noop} onRetry={noop} />)
    const note = /<p class="st-note" id="([^"]+)">“Check again” looks at all your agents at once\.<\/p>/.exec(out)
    expect(note).not.toBeNull()
    for (const id of ['codex', 'claude']) {
      const button = new RegExp(`<button[^>]*aria-describedby="([^"]+)"[^>]*data-testid="agent-check-${id}"`).exec(out)
      expect(button?.[1]?.split(' ')).toContain(note?.[1])
    }
  })
  it('has the check-all sentence', () => {
    expect(translate('settings.agents.checkAll')).toContain('Check again')
  })
})

describe('Execution shows the engine max concurrency [#209] [F2.5e-AC3]', () => {
  // F2.5i: the row is enabled; with no saved value it shows the engine's reported default.
  const execution: ExecutionSettingsState = { settings: { saved: null, file: 'none', cores: 8, used: null, clamped: false, pending: false }, loadFailed: false, busy: false, outcome: null, step: noop, restartEngine: noop, reload: noop }
  const markup = (view: CapabilityView) => /data-testid="settings-concurrency"[\s\S]*?<\/div>/.exec(render(<ExecutionGroup view={view} execution={execution} />))?.[0] ?? ''
  const stepperValue = (view: CapabilityView) => />(\d+)<\/span>/.exec(markup(view))?.[1]
  const loaded = (m: unknown): CapabilityView => ({ state: 'loaded', refreshing: false, report: { ...linux, engine: { ...linux.engine, max_concurrency: m as never } } })
  it('uses the engine default when the report has it, in an enabled stepper', () => {
    expect(stepperValue(loaded({ default: 5, limit: 8 }))).toBe('5')
    expect(markup(loaded({ default: 5, limit: 8 }))).not.toContain('disabled')
  })
  it('falls back to the serve default when unknown or invalid', () => {
    for (const v of [{ state: 'loading' }, { state: 'disconnected' }, { state: 'failed', status: 500 }, loaded(undefined), loaded({ default: 0, limit: 8 }), loaded({ default: '5', limit: 8 })] as CapabilityView[]) expect(stepperValue(v)).toBe('2')
  })
})
