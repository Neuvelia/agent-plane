// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import App from '../src/App'
import { WELCOME_KEY, type CapabilityReport } from '../src/capabilities'
import { I18nProvider } from '../src/i18n/context'
import { createBridge } from '../src/storybook/bridge'
import { allAvailable, claudeConnected, linux, setupMixed, setupNoAgents, setupWindows } from '../src/storybook/capabilityFixtures'
import * as templates from '../src/templates'
import { ThemeProvider } from '../src/theme'
import { Welcome } from '../src/welcome'

// First start in a DOM (jsdom, as palette-dom.test.tsx): the whole-window shell,
// the agent rows and their actions, the Create button and the report reads.

// templateDraft is spied on, not replaced through vi.mock with importOriginal: that path loads the
// ../../.agents/templates/*.yaml?raw imports outside this package root and vite denies them on CI.
declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

let root: Root
let host: HTMLDivElement
const request = vi.fn()
const writeText = vi.fn()
const answer = (report: CapabilityReport) => request.mockImplementation(async (_method: string, path: string) => (path.startsWith('/capabilities') ? { status: 200, body: report } : { status: 200, body: path === '/runs' ? { runs: [] } : { approvals: [] } }))

beforeEach(() => {
  // jsdom has no modal dialog; the palette only needs it to open and close.
  Object.assign(HTMLDialogElement.prototype, {
    showModal(this: HTMLDialogElement) {
      this.setAttribute('open', '')
    },
    close(this: HTMLDialogElement) {
      this.removeAttribute('open')
    },
  })
  request.mockReset()
  answer(linux)
  writeText.mockReset().mockResolvedValue(undefined)
  Object.assign(window, { agentplane: { request, appVersion: '1.2.3' } })
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
  localStorage.clear()
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
  vi.restoreAllMocks()
})

const q = <T extends HTMLElement = HTMLElement>(testId: string) => host.querySelector<T>(`[data-testid="${testId}"]`)
const click = (testId: string) => act(async () => q(testId)!.click())
const renderWelcome = async (onCreate = vi.fn(), locale: 'en' | 'pl' = 'en') => {
  const ui = (l: 'en' | 'pl') => (
    <I18nProvider locale={l}>
      <Welcome onCreate={onCreate} onOpen={() => undefined} onSkip={() => undefined} />
    </I18nProvider>
  )
  await act(async () => root.render(ui(locale)))
  return { onCreate, rerender: (l: 'en' | 'pl') => act(async () => root.render(ui(l))) }
}
const renderApp = () => {
  // The whole app needs the whole bridge; the stories' substitute provides it.
  Object.assign(window, { agentplane: createBridge({ runs: [], capabilities: { report: linux } }) })
  return act(async () =>
    root.render(
      <I18nProvider>
        <ThemeProvider>
          <App />
        </ThemeProvider>
      </I18nProvider>,
    ),
  )
}
const press = (key: string, extra: KeyboardEventInit = {}) => act(async () => void window.dispatchEvent(new KeyboardEvent('keydown', { key, ctrlKey: true, ...extra })))

const chordK = () => act(async () => void window.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', ctrlKey: true, bubbles: true, cancelable: true })))

describe('first start takes the whole window (F2.11, ADR-0087)', () => {
  it('renders no sidebar, profile row or global bar, and no shortcut leaves setup [F2.11-AC1]', async () => {
    await renderApp()
    expect(q('welcome')).not.toBeNull()
    expect(host.querySelector('nav.side, .side-me, .global-bar, [data-testid="profile"]')).toBeNull()
    expect(q('nav-inbox')).toBeNull()
    expect(q('nav-settings')).toBeNull()
    for (const key of ['k', 'n', 'o', ',', '/']) await press(key)
    await press('a', { shiftKey: true })
    expect(q('welcome')).not.toBeNull()
    expect(document.querySelector('dialog')).toBeNull()
  })
  it('switches the language from its header', async () => {
    await renderApp()
    await click('setup-lang-pl')
    expect(host.querySelector('h2')!.textContent).toBe('Witaj w Tarmind')
    await click('setup-lang-en')
    expect(host.querySelector('h2')!.textContent).toBe('Welcome to Tarmind')
  })
  it('ends for good on Skip, with no way back from the sidebar', async () => {
    await renderApp()
    await click('welcome-skip')
    expect(localStorage.getItem(WELCOME_KEY)).toBe('done')
    expect(q('welcome')).toBeNull()
    expect(q('nav-inbox')).not.toBeNull()
    expect(q('nav-welcome')).toBeNull()
    expect(host.textContent).not.toContain('Welcome and setup')
    await chordK()
    expect(document.querySelector('[data-testid="palette-item-go-inbox"]')).not.toBeNull()
    expect(document.querySelector('[data-testid="palette-item-go-welcome"]')).toBeNull()
  })
  it('opens no command palette while setup is on screen', async () => {
    await renderApp()
    await chordK()
    expect(document.querySelector('[data-testid="palette-input"]')).toBeNull()
    expect(q('welcome')).not.toBeNull()
  })
})

describe('setup agent rows', () => {
  const toAgents = async (report: CapabilityReport) => {
    answer(report)
    await renderWelcome()
    await click('setup-progress-agents')
  }

  it('shows each state with its one action, and folds the not installed ones', async () => {
    await toAgents(setupMixed)
    expect(q('setup-agent-codex')!.dataset.state).toBe('connected')
    expect(q('setup-agent-codex')!.textContent).toContain('Connected, version 0.163.0')
    expect(q('setup-agent-codex')!.querySelector('button')).toBeNull()
    expect(q('setup-agent-cursor-agent')!.textContent).toContain('Installed')
    expect(q('setup-other-agents')!.querySelectorAll('[data-state="missing"]')).toHaveLength(4)
    expect((q('setup-other-agents') as HTMLDetailsElement).open).toBe(false)
  })
  it('opens How to install inside the row, copies the command and checks again without running it', async () => {
    await toAgents(setupNoAgents)
    await click('setup-agent-action-claude')
    const help = q('setup-agent-help-claude')!
    expect(help.textContent).toContain('npm install -g @anthropic-ai/claude-code@latest')
    expect(help.textContent).toContain('ANTHROPIC_API_KEY')
    expect(q('setup-agent-action-claude')!.getAttribute('aria-expanded')).toBe('true')
    await act(async () => help.querySelector<HTMLElement>('[data-testid="setup-copy"]')!.click())
    expect(writeText).toHaveBeenCalledWith('npm install -g @anthropic-ai/claude-code@latest')
    request.mockClear()
    await click('setup-agent-check-claude')
    expect(request.mock.calls.map((c) => c[1])).toEqual(['/capabilities/check'])
  })
  it('shows no command for an agent without a confirmed one, and asks for the standalone program', async () => {
    await toAgents(setupMixed)
    await click('setup-agent-action-gemini')
    const help = q('setup-agent-help-gemini')!
    expect(help.querySelector('code')).toBeNull()
    expect(help.textContent).toContain('standalone program')
    expect(help.textContent).toContain('GEMINI_API_KEY')
  })
  it('connects an installed agent by id only, reads the report again and says when it failed', async () => {
    const connectFoundAgent = vi.fn().mockResolvedValue({ ok: false, reason: 'not_found' })
    const found = { id: 'cursor-agent', display: 'Cursor CLI', file: null, source: 'none', option: null, model: null, extraNames: [], env: [], invalid: false }
    const agentSettings = async () => ({ catalogue: 'ok', ignored: false, pending: false, adapters: [found] })
    Object.assign(window, { agentplane: { request, appVersion: '1.2.3', agentSettings, connectFoundAgent } })
    await toAgents(setupMixed)
    await click('setup-agent-action-cursor-agent')
    expect(connectFoundAgent).toHaveBeenCalledWith('cursor-agent')
    expect(q('setup-agent-failed-cursor-agent')!.textContent).toBe('Tarmind cannot find it anymore. Check that it is installed, then check again.')
    connectFoundAgent.mockResolvedValue({ ok: true, applied: 'restarted', settings: await agentSettings() })
    request.mockClear()
    await click('setup-agent-action-cursor-agent')
    expect(request.mock.calls.map((c) => c[1])).toEqual(['/capabilities/check'])
    expect(q('setup-needs-restart')).toBeNull()
  })
  it('says one calm sentence on Windows instead of a list of failures', async () => {
    await toAgents(setupWindows)
    expect(q('setup-no-agents')!.textContent).toBe("Agents don't run on Windows yet. You can still build graphs, run commands and approve steps.")
    expect(q('setup-heading')!.textContent).toBe('AI agents on Windows')
    expect(q('setup-step-agents')!.textContent).not.toContain('Connect')
    expect(q('setup-progress-agents')!.getAttribute('aria-label')).toBe('Step 2: AI agents')
    expect(q('setup-agent-list')).toBeNull()
    expect(q('setup-part')).toBeNull()
  })
  it('keeps the full report under closed technical details', async () => {
    await toAgents(linux)
    expect((q('setup-technical') as HTMLDetailsElement).open).toBe(false)
    expect(q('setup-technical-text')!.textContent).toContain('app 1.2.3\nengine 0.0.0-dev linux/amd64\ngit available 2.43.0')
  })
  it('offers one Try again when the check fails', async () => {
    request.mockResolvedValue({ status: 503, body: {} })
    await renderWelcome()
    await click('setup-progress-agents')
    expect(q('cap-failed')!.textContent).toContain('Tarmind could not check your computer.')
    answer(linux)
    await click('cap-retry')
    expect(q('setup-agent-list')).not.toBeNull()
  })
})

describe('setup Create button', () => {
  it('creates the recommended template through its draft maker', async () => {
    const { onCreate } = await renderWelcome()
    await click('setup-progress-graph')
    await click('welcome-template')
    const make = onCreate.mock.calls[0]![0] as (label: string) => string | null
    expect(make('my-graph')).toEqual(expect.stringContaining('my-graph'))
  })
  it('creates Blank with no draft maker', async () => {
    const { onCreate } = await renderWelcome()
    await click('setup-progress-graph')
    await click('setup-template-blank')
    await click('welcome-template')
    expect(onCreate).toHaveBeenCalledWith(undefined, [])
  })
  it('does nothing while the picked template has no usable draft', async () => {
    const { onCreate } = await renderWelcome()
    vi.spyOn(templates, 'templateDraft').mockReturnValue(null)
    await click('setup-progress-graph')
    expect(q<HTMLButtonElement>('welcome-template')!.disabled).toBe(true)
  })
  it('names each card by its title and describes it by its sentence', async () => {
    answer(claudeConnected)
    const claude = { id: 'claude', display: 'Claude Code', file: 'claude', source: 'chosen', option: null, model: null, extraNames: [], env: [{ name: 'ANTHROPIC_API_KEY', set: true }], providerNames: ['ANTHROPIC_API_KEY'], invalid: false }
    Object.assign(window, { agentplane: { request, appVersion: '1.2.3', agentSettings: async () => ({ catalogue: 'ok', ignored: false, pending: false, adapters: [claude] }) } })
    await renderWelcome()
    await click('setup-progress-graph')
    const text = (ids: string | null) => (ids ?? '').split(' ').map((id) => document.getElementById(id)!.textContent)
    const input = q('setup-template-parallel-shell')!
    expect(text(input.getAttribute('aria-labelledby'))).toEqual(['Two steps at once', 'Recommended'])
    expect(text(input.getAttribute('aria-describedby'))).toEqual(['Two commands run side by side, then a third one puts their results together.'])
    expect(text(q('setup-template-fix-issue')!.getAttribute('aria-describedby'))).toEqual(['You describe the problem, Claude Code fixes it, and you check the changes.', 'You choose the folder it works in.'])
    const ids = [...host.querySelectorAll('[id]')].map((e) => e.id)
    expect(new Set(ids).size).toBe(ids.length)
  })
})

describe('setup capability read', () => {
  it('reads the report once, and a language change does not read it again', async () => {
    const { rerender } = await renderWelcome()
    expect(request).toHaveBeenCalledTimes(1)
    await rerender('pl')
    expect(request).toHaveBeenCalledTimes(1)
    expect(q('cap-announce')!.textContent).toMatch(/^Sprawdzono o .*\d/)
    await rerender('en')
    expect(q('cap-announce')!.textContent).toMatch(/^Checked at .*\d/)
  })
})
