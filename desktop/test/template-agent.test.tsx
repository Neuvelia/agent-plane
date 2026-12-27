// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { CapabilityReport } from '../src/capabilities'
import { TemplatePicker } from '../src/editor/TemplatePicker'
import type { Op } from '../src/editor/types'
import { I18nProvider } from '../src/i18n/context'
import { allAvailable, setupWindows, withRows } from '../src/storybook/capabilityFixtures'
import { signInNames, templateAgents } from '../src/templateAgent'
import { agentFill, offersAgent, titleFill } from '../src/templateFill'
import { TEMPLATES } from '../src/templates'
import type { AgentRow, AgentSettings } from '../src/types'
import { Welcome } from '../src/welcome'

// F2.12 requirements 11 and 12 (ADR-0089): the agent templates name no agent;
// the choice in "New graph" and setup fills the adapter and the sign-in names.
// The engine half (each filled draft validates and keeps the safety rules) is
// cmd/agentplane/templates_test.go::TestFilledAgentDraftsValidateAndKeepTheSafetyRules.
declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const VALUE = 'sk-a-secret-value'
/** A settings row as main sends it; `value` is planted to prove nothing but names is ever copied. */
const row = (id: string, names: [string, boolean][], extra: Partial<AgentRow> = {}): AgentRow => ({ id, display: id, file: id, source: 'chosen', option: null, model: null, extraNames: [], env: names.map(([name, set]) => ({ name, set, value: VALUE })), invalid: false, ...extra })
const provider = (id: string, names: [string, boolean][]) => row(id, names, { providerNames: names.map(([n]) => n) })
const settings = (...adapters: AgentRow[]): AgentSettings => ({ catalogue: 'ok', ignored: false, pending: false, adapters })
const connect = (...ids: string[]): CapabilityReport => withRows(allAvailable, Object.fromEntries(['codex', 'claude', 'cursor-agent', 'gemini', 'grok', 'copilot', 'opencode'].map((id) => [id, ids.includes(id) ? { status: 'available', kind: 'agent_adapter', version: '1.0.0', reason: '' } : { status: 'not_configured', kind: 'agent_adapter', version: '', reason: 'no_binary_configured' }])))
/** OpenCode connected: the recorded report has no row for it. */
const openCodeConnected: CapabilityReport = { ...connect(), tools: [...connect().tools, { id: 'opencode', kind: 'agent_adapter', status: 'available', version: '1.0.0', reason: '' }] }
const claudeKey = provider('claude', [['ANTHROPIC_API_KEY', true], ['CLAUDE_CODE_OAUTH_TOKEN', false]])
const openCode = (...names: [string, boolean][]) => row('opencode', names, { extraNames: names.map(([n]) => n) })
const cursorKey = provider('cursor-agent', [['CURSOR_API_KEY', true]])

describe('what each agent signs in with', () => {
  const cases: [string, AgentRow, string[]][] = [
    ['claude with an API key', claudeKey, ['ANTHROPIC_API_KEY']],
    ['claude with an account token', provider('claude', [['ANTHROPIC_API_KEY', false], ['CLAUDE_CODE_OAUTH_TOKEN', true]]), ['CLAUDE_CODE_OAUTH_TOKEN']],
    ['claude with both set takes exactly one', provider('claude', [['ANTHROPIC_API_KEY', true], ['CLAUDE_CODE_OAUTH_TOKEN', true]]), ['ANTHROPIC_API_KEY']],
    ['cursor', cursorKey, ['CURSOR_API_KEY']],
    ['gemini', provider('gemini', [['GEMINI_API_KEY', true]]), ['GEMINI_API_KEY']],
    ['grok', provider('grok', [['XAI_API_KEY', true]]), ['XAI_API_KEY']],
    ['copilot', provider('copilot', [['COPILOT_GITHUB_TOKEN', false], ['GH_TOKEN', true]]), ['GH_TOKEN']],
    ['opencode', row('opencode', [['OPENROUTER_API_KEY', true], ['HOME', true]], { extraNames: ['OPENROUTER_API_KEY', 'HOME'] }), ['OPENROUTER_API_KEY']],
    ['opencode with two keys listed and one set', openCode(['OPENROUTER_API_KEY', false], ['OPENAI_API_KEY', true]), ['OPENAI_API_KEY']],
    ['opencode with two keys set takes none', openCode(['OPENROUTER_API_KEY', true], ['OPENAI_API_KEY', true]), []],
    ['opencode with nothing set', openCode(['OPENROUTER_API_KEY', false]), []],
    ['codex with HOME listed', row('codex', [['HOME', true], ['OTHER', true]], { extraNames: ['HOME', 'OTHER'] }), ['HOME']],
    ['codex with CODEX_HOME listed', row('codex', [['CODEX_HOME', true]], { extraNames: ['CODEX_HOME'] }), ['CODEX_HOME']],
    ['codex with both listed takes only its own folder', row('codex', [['HOME', true], ['CODEX_HOME', true]], { extraNames: ['HOME', 'CODEX_HOME'] }), ['CODEX_HOME']],
    ['codex with both listed but only HOME set', row('codex', [['HOME', true], ['CODEX_HOME', false]], { extraNames: ['HOME', 'CODEX_HOME'] }), ['HOME']],
    ['codex with nothing listed', row('codex', []), []],
  ]
  it.each(cases)('[F2.12-AC5] %s', (_name, r, want) => expect(signInNames(r)).toEqual(want))

  it('[F2.12-AC5] edits the adapter and the names, and never a value', () => {
    for (const [, r] of cases) {
      const ops = agentFill('fix-issue', { id: r.id, envNames: signInNames(r) })
      expect(ops[0]).toEqual({ op: 'set_config', node: 'fix', path: ['adapter'], value: r.id })
      expect(ops.slice(1)).toEqual(signInNames(r).length ? [{ op: 'set_config', node: 'fix', path: ['environment_refs'], value: signInNames(r) }] : [])
      expect(JSON.stringify(ops)).not.toContain(VALUE)
    }
    expect(agentFill('fix-issue', null)).toEqual([])
    expect(TEMPLATES.filter((t) => offersAgent(t.id)).map((t) => t.id)).toEqual(['agent-scoped-approval', 'fix-issue', 'code-review', 'dependency-update', 'repo-audit'])
    expect(agentFill('parallel-shell', { id: 'claude', envNames: [] })).toEqual([])
  })

  it('[F2.12-AC5] lists connected agents in the order of setup, none on Windows or unread', () => {
    const all = settings(cursorKey, claudeKey, provider('gemini', [['GEMINI_API_KEY', false]]), row('codex', []))
    expect(templateAgents(connect('cursor-agent', 'claude', 'gemini', 'codex'), all).map((a) => a.id)).toEqual(['codex', 'claude', 'cursor-agent'])
    expect(templateAgents(withRows(setupWindows, {}), all)).toEqual([])
    expect(templateAgents(null, all)).toEqual([])
    expect(templateAgents(connect('claude'), null)).toEqual([])
  })

  it('[F2.12-AC6] names the draft only when the app language differs from the file', () => {
    expect(titleFill('fix-issue', 'AI fixes a bug')).toEqual([])
    expect(titleFill('fix-issue', 'AI naprawia błąd')).toEqual([{ op: 'set_name', name: 'AI naprawia błąd' }])
    expect(titleFill('blank', 'Zacznij od zera')).toEqual([])
  })
})

describe('the choice on screen', () => {
  let root: Root
  let host: HTMLDivElement
  const q = <T extends HTMLElement = HTMLElement>(testId: string) => host.querySelector<T>(`[data-testid="${testId}"]`)
  const click = (testId: string) => act(() => void q(testId)!.click())
  const select = () => q<HTMLSelectElement>('template-agent-select')!
  const options = () => [...select().options].map((o) => o.text)
  const note = () => q('template-agent-note')?.textContent ?? null
  const bridge = (report: CapabilityReport, s: AgentSettings) => Object.assign(window, { agentplane: { request: vi.fn(async () => ({ status: 200, body: report })), agentSettings: async () => s, repositories: async () => ({ items: [], notice: null }) } })
  const show = async (ui: React.ReactNode, locale: 'en' | 'pl' = 'en') => {
    await act(async () => root.render(<I18nProvider locale={locale}>{ui}</I18nProvider>))
    await act(async () => undefined)
  }
  const picker = async (report: CapabilityReport, s: AgentSettings, locale: 'en' | 'pl' = 'en') => {
    const onChoose = vi.fn()
    bridge(report, s)
    await show(<TemplatePicker onChoose={onChoose} onCancel={() => undefined} />, locale)
    click('template-fix-issue')
    return onChoose
  }
  const fillOf = (onChoose: ReturnType<typeof vi.fn>) => onChoose.mock.calls[0]![1] as Op[]

  beforeEach(() => {
    Object.assign(HTMLDialogElement.prototype, {
      showModal(this: HTMLDialogElement) {
        this.setAttribute('open', '')
      },
      close(this: HTMLDialogElement) {
        this.removeAttribute('open')
      },
    })
    host = document.createElement('div')
    document.body.append(host)
    root = createRoot(host)
  })
  afterEach(() => {
    act(() => root.unmount())
    host.remove()
  })

  it('[F2.12-AC5] preselects the only connected agent', async () => {
    const onChoose = await picker(connect('claude'), settings(claudeKey))
    expect(options()).toEqual(['Choose later', 'Claude Code'])
    expect(select().value).toBe('claude')
    expect(note()).toBeNull()
    click('picker-create')
    expect(fillOf(onChoose)).toEqual(agentFill('fix-issue', { id: 'claude', envNames: ['ANTHROPIC_API_KEY'] }))
  })

  it('[F2.12-AC5] preselects none of several, and fills the one picked', async () => {
    const onChoose = await picker(connect('claude', 'cursor-agent'), settings(claudeKey, cursorKey))
    expect(options()).toEqual(['Choose later', 'Claude Code', 'Cursor CLI'])
    expect(select().value).toBe('')
    act(() => {
      select().value = 'cursor-agent'
      select().dispatchEvent(new Event('change', { bubbles: true }))
    })
    click('picker-create')
    expect(fillOf(onChoose)).toEqual(agentFill('fix-issue', { id: 'cursor-agent', envNames: ['CURSOR_API_KEY'] }))
  })

  it('[F2.12-AC5] says in one sentence what a chosen agent still needs, and creates the graph', async () => {
    const onChoose = await picker(connect('codex'), settings(row('codex', [])))
    expect(note()).toContain('add HOME')
    click('picker-create')
    expect(fillOf(onChoose)).toEqual([{ op: 'set_config', node: 'fix', path: ['adapter'], value: 'codex' }])
  })

  it.each([
    ['en', 'OpenCode has several keys set. After you create the graph, choose one: write its variable name in the agent step, under Environment references.'],
    ['pl', 'OpenCode ma ustawionych kilka kluczy. Po utworzeniu grafu wybierz jeden: wpisz nazwę jego zmiennej w kroku agenta, w polu Odwołania do środowiska.'],
  ] as const)('[F2.12-AC5] fills none of several OpenCode keys and asks the person to choose (%s)', async (locale, sentence) => {
    const onChoose = await picker(openCodeConnected, settings(openCode(['OPENROUTER_API_KEY', true], ['OPENAI_API_KEY', true])), locale)
    expect(select().value).toBe('opencode')
    expect(note()).toBe(sentence)
    click('picker-create')
    const fill = fillOf(onChoose)
    expect(fill[0]).toEqual({ op: 'set_config', node: 'fix', path: ['adapter'], value: 'opencode' })
    expect(JSON.stringify(fill)).not.toContain('environment_refs')
  })

  it('[F2.12-AC5] asks for a key, not for a choice, when OpenCode has none listed', async () => {
    await picker(openCodeConnected, settings(openCode()))
    expect(note()).toContain('still needs your model')
  })

  it('[F2.12-AC5] offers only Choose later with no agent, and points to Settings', async () => {
    const onChoose = await picker(connect(), settings())
    expect(options()).toEqual(['Choose later'])
    expect(note()).toBe('No AI agent is connected yet. You can connect one in Settings, under Agents.')
    click('picker-create')
    expect(fillOf(onChoose)).toEqual([])
  })

  it('[F2.12-AC5] says on Windows that agents do not run there yet', async () => {
    await picker(setupWindows, settings(claudeKey), 'pl')
    expect(options()).toEqual(['Wybierz później'])
    expect(note()).toBe('Agenci AI nie działają jeszcze na Windows.')
  })

  it('[F2.12-AC6] creates the draft with the Polish title', async () => {
    const onChoose = await picker(connect('claude'), settings(claudeKey), 'pl')
    click('picker-create')
    expect(fillOf(onChoose).at(-1)).toEqual({ op: 'set_name', name: 'AI naprawia błąd' })
  })

  it('[F2.12-AC5] setup creates its agent graph with the agent and the Polish title filled in', async () => {
    const onCreate = vi.fn()
    bridge(connect('claude'), settings(claudeKey))
    await show(<Welcome onCreate={onCreate} onOpen={() => undefined} onSkip={() => undefined} initialStep="graph" />, 'pl')
    const card = q('setup-tpl-fix-issue')!
    expect(card.textContent).toContain('AI naprawia błąd')
    expect(card.textContent).toContain('agent Claude Code go naprawia')
    click('setup-template-fix-issue')
    click('welcome-template')
    expect(onCreate.mock.calls[0]![1]).toEqual([...agentFill('fix-issue', { id: 'claude', envNames: ['ANTHROPIC_API_KEY'] }), { op: 'set_name', name: 'AI naprawia błąd' }])
  })

  it('cannot fold the chosen graph of another system away', async () => {
    await picker(connect('claude'), settings(claudeKey))
    const other = () => q<HTMLDetailsElement>('picker-other')!
    // The browser reports a toggle in a later task, so each click waits for it.
    const toggle = () =>
      act(async () => {
        other().querySelector('summary')!.click()
        await new Promise((resolve) => setTimeout(resolve, 0))
      })
    expect(other().open).toBe(false)
    await toggle()
    click('template-parallel-windows')
    await toggle()
    expect(other().open).toBe(true)
    click('template-parallel-shell')
    await toggle()
    expect(other().open).toBe(false)
  })
})
