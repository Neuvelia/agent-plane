// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import recorded from './fixtures/capabilities-linux.json'
import type { CapabilityReport, CapabilityTool } from '../src/capabilities'
import { AgentsPane } from '../src/settings/agents'
import { monogram } from '../src/settings/agentRail'
import { ThemeProvider } from '../src/theme'

// The agent popover (presentation only): a rail of one tile per agent and the picked agent's card.
declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const linux = recorded as CapabilityReport
const tools = (list: Partial<CapabilityTool>[]): CapabilityReport => ({ ...linux, tools: list.map((t) => ({ id: 'x', kind: 'agent_cli', status: 'missing', version: '', reason: '', ...t })) })

let root: Root
let host: HTMLDivElement
beforeEach(() => {
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
})

const render = async (report: CapabilityReport) =>
  act(async () =>
    root.render(
      <ThemeProvider initialChoice="dark">
        <AgentsPane compact view={{ state: 'loaded', report, refreshing: false }} onCheck={vi.fn()} onRetry={vi.fn()} />
      </ThemeProvider>,
    ),
  )
const tabList = () => [...host.querySelectorAll<HTMLElement>('button.agent-tab')]
const tab = (i: number) => tabList()[i]!
const shown = () => [...host.querySelectorAll<HTMLElement>('section.st-agent')].map((s) => s.dataset.testid)

const report = tools([
  { id: 'codex', kind: 'agent_adapter', status: 'available', version: '0.163.0' },
  { id: 'claude', kind: 'agent_adapter', status: 'available', version: '2.1.326' },
  { id: 'gemini', kind: 'agent_cli', status: 'missing' },
])

describe('agent popover rail', () => {
  it('shows one tile per agent and only the first agent card', async () => {
    await render(report)
    expect(tabList().map((t) => t.dataset.testid)).toEqual(['agent-tab-codex', 'agent-tab-claude', 'agent-tab-gemini'])
    expect(shown()).toEqual(['agent-codex'])
    expect(tab(0).getAttribute('aria-pressed')).toBe('true')
  })

  it('names each tile and its status for a screen reader and marks the status with a dot', async () => {
    await render(report)
    expect(tab(0).getAttribute('aria-label')).toMatch(/^Codex, Ready$/)
    expect(tab(2).getAttribute('aria-label')).toMatch(/Gemini CLI, Not installed/)
    expect(tab(0).querySelector('.agent-dot.ok')).not.toBeNull()
    expect(tab(2).querySelector('.agent-dot.nt')).not.toBeNull()
  })

  it('switches the card on click', async () => {
    await render(report)
    await act(async () => void tab(1).click())
    expect(shown()).toEqual(['agent-claude'])
    expect(tab(1).getAttribute('aria-pressed')).toBe('true')
    expect(tab(0).getAttribute('aria-pressed')).toBe('false')
  })

  it('falls back to the first agent when the picked one leaves the list', async () => {
    await render(report)
    await act(async () => void tab(2).click())
    await render(tools([{ id: 'codex', kind: 'agent_adapter', status: 'available' }]))
    expect(shown()).toEqual(['agent-codex'])
  })
})

describe('agent popover content', () => {
  it('has no title, lede, notes, connected sentence or sign-in note, and checks with an icon button', async () => {
    await render(report)
    expect(host.querySelector('h1')).toBeNull()
    expect(host.textContent).not.toContain('is connected')
    expect(host.textContent).not.toContain('signed in')
    expect(host.textContent).not.toContain('looks at all your agents')
    const check = host.querySelector<HTMLElement>('[data-testid="agent-check-codex"]')!
    expect(check.textContent).toBe('')
    expect(check.getAttribute('aria-label')).toBe('Check again')
    expect(check.querySelector('svg')).not.toBeNull()
  })

  it('shows the status as an icon, the version under the name, and the status word on hover', async () => {
    await render(report)
    const ready = host.querySelector<HTMLElement>('[data-testid="agent-status-codex"]')!
    expect(ready.textContent).toBe('')
    expect(ready.getAttribute('aria-label')).toBe('Ready')
    expect(host.querySelector('.agent-titles')?.textContent).toContain('version 0.163.0')
    await act(async () => void tab(2).click())
    const off = host.querySelector<HTMLElement>('[data-testid="agent-status-gemini"]')!
    expect(off.textContent).toBe('')
    // Without agent settings there is no "nothing chosen" sentence, so the hover text is the status word.
    expect(off.title).toBe('Not installed')
    expect(host.textContent).not.toContain('We didn')
  })
})

describe('agent popover while checking', () => {
  it('freezes the view behind a loading overlay and keeps the check button focusable', async () => {
    await act(async () =>
      root.render(
        <ThemeProvider initialChoice="dark">
          <AgentsPane compact view={{ state: 'loaded', report, refreshing: true }} onCheck={vi.fn()} onRetry={vi.fn()} />
        </ThemeProvider>,
      ),
    )
    expect(host.querySelector('.agent-main.busy')).not.toBeNull()
    const overlay = host.querySelector<HTMLElement>('[data-testid="agents-refreshing"]')!
    expect(overlay.getAttribute('role')).toBe('status')
    expect(overlay.textContent).toBe('')
    const check = host.querySelector<HTMLElement>('[data-testid="agent-check-codex"]')!
    expect(check.getAttribute('aria-disabled')).toBe('true')
    expect(check.hasAttribute('disabled')).toBe(false)
  })

  it('shows no overlay when idle', async () => {
    await render(report)
    expect(host.querySelector('[data-testid="agents-refreshing"]')).toBeNull()
  })
})

describe('monogram', () => {
  it('uses the design letters for known agents and the name for others', () => {
    expect(monogram('codex', 'Codex')).toBe('Cx')
    expect(monogram('newagent', 'Fresh One')).toBe('Fr')
    expect(monogram('x', '')).toBe('?')
  })
})
