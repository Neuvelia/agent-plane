// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import fixIssueEvents from './fixtures/fix-issue-failed.json'
import approveEvents from './fixtures/demo-approve.json'
import { RunInspector } from '../src/inspector/RunInspector'
import { I18nProvider } from '../src/i18n/context'
import { createBridge, type BridgeRun } from '../src/storybook/bridge'
import { summaryOf } from '../src/storybook/fixtures'
import type { ApEvent, GraphSummary } from '../src/types'

// F2.5g: the revised run inspector in a DOM, over the recorded fix-issue run and
// the in-memory bridge the stories use (no sidecar).

declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true
// jsdom has no ResizeObserver; the overview's graph map (React Flow) asks for one.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver

const fixIssue = fixIssueEvents as unknown as ApEvent[]
const approve = approveEvents as unknown as ApEvent[]
const fixGraph: GraphSummary = {
  nodes: [
    { id: 'read-issue', type: 'shell' },
    { id: 'implement', type: 'agent', max_attempts: 3 },
    { id: 'review', type: 'human' },
    { id: 'open-pr', type: 'shell' },
  ],
  edges: [
    { from: 'read-issue', to: 'implement' },
    { from: 'implement', to: 'review' },
    { from: 'review', to: 'open-pr' },
  ],
}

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

async function show(events: ApEvent[], status: string, ending: BridgeRun['ending'], handlers: { onRunAgain?: () => void; onOpenEditor?: () => void } = {}) {
  window.agentplane = createBridge({ runs: [{ summary: summaryOf(events, status), graph: fixGraph, yaml: '', events, ending }] })
  await act(async () => {
    root.render(
      <I18nProvider>
        <RunInspector runId={events[0]!.run_id} onBack={() => undefined} {...handlers} />
      </I18nProvider>,
    )
  })
  // The stream coalesces events for a few milliseconds before rendering them.
  await act(async () => {
    await new Promise((r) => setTimeout(r, 80))
  })
}
const q = (sel: string) => host.querySelector<HTMLElement>(sel)
const click = async (sel: string) => {
  await act(async () => {
    q(sel)!.click()
  })
}

describe('revised run inspector', () => {
  // roadmap: F2.5g-AC1
  it('leads with the verdict and the next actions of a failed run', async () => {
    const again = vi.fn()
    const editor = vi.fn()
    await show(fixIssue, 'failed', 'end', { onRunAgain: again, onOpenEditor: editor })
    expect(q('[data-testid="run-status"]')!.textContent).toBe('Stopped: implement failed its tests 3 of 3 times')
    expect(q('[data-testid="ri-why-code"]')!.textContent).toMatch(/command exited 1/)
    expect(q('[data-testid="run-stop"]')).toBeNull()
    await click('[data-testid="run-again"]')
    await click('[data-testid="run-open-editor"]')
    expect([again.mock.calls.length, editor.mock.calls.length]).toEqual([1, 1])
  })

  // roadmap: F2.5g-AC2
  it('tells the selected attempt in order: changed, checked, told, with the recorded diff', async () => {
    await show(fixIssue, 'failed', 'end')
    expect(q('[data-testid="ri-attempt-3"]')!.getAttribute('aria-current')).toBe('step')
    expect(q('[data-testid="ri-stop"]')!.textContent).toMatch(/No attempts left/)
    const sections = [...host.querySelectorAll('.ri-sec h3')].map((h) => h.textContent)
    expect(sections).toEqual(['1The agent changed', '2The tests gate said', '3Feedback it would have sent (no attempts left)'])
    expect(q('[data-testid="ri-file"]')!.textContent).toMatch(/internal\/graph\/range\.go\+2−3/)
    expect(q('[data-testid="ri-patch"] .a')!.textContent).toContain('strings.Cut')
    expect(q('[data-testid="ri-feedback"]')!.textContent).toMatch(/FAIL: TestParseRange\/open_ended/)
    await click('[data-testid="ri-attempt-1"]')
    expect([...host.querySelectorAll('.ri-sec h3')][2]!.textContent).toBe('3So attempt 2 was told')
  })

  // roadmap: F2.5g-AC2
  it('explains a step that never started and keeps tabs for the log and facts of a step that ran', async () => {
    await show(fixIssue, 'failed', 'end')
    await click('[data-testid="ri-step-review"] > button')
    expect(q('[data-testid="ri-node-text"]')!.textContent).toBe('Never started: it runs after implement, which did not succeed.')
    expect(q('.ri-tabs')).toBeNull()
    await click('[data-testid="ri-step-read-issue"] > button')
    await click('[data-testid="tab-log"]')
    expect(q('[data-testid="node-log"]')!.textContent).toBe('#142 Range parser drops an open upper bound')
  })

  // roadmap: F2.5g-AC4
  it('shows a running attempt live, with Stop offered (ADR-0079)', async () => {
    const cut = fixIssue.findIndex((e) => e.type === 'attempt_input' && e.sequence > 10)
    await show(fixIssue.slice(0, cut + 1), 'running', 'open')
    expect(q('[data-testid="run-status"]')!.textContent).toBe('Running: implement, attempt 2 of 3')
    expect(q('[data-testid="attempt"]')!.dataset.live).toBe('true')
    expect(q('[data-testid="ri-attempt-upcoming"]')!.textContent).toMatch(/Only if attempt 2 fails/)
    expect(q('[data-testid="run-stop"]')!.hasAttribute('aria-disabled')).toBe(false)
    expect(q('[data-testid="run-stop"]')!.textContent).toBe('Stop run…')
    expect(q('[data-testid="run-again"]')).toBeNull()
  })

  // roadmap: F2.5g-AC5
  it('keeps the run overview of F2.6 one entry away', async () => {
    await show(approve, 'succeeded', 'end')
    expect(q('[data-testid="run-summary"]')).toBeNull()
    await click('[data-testid="ri-overview"]')
    expect(q('[data-testid="run-summary"]')!.textContent).toMatch(/Retries\s*1/)
    expect(q('[data-testid="graph-card"]')).not.toBeNull()
    expect(q('[data-testid="run-events"]')).not.toBeNull()
  })

  it('switches views with toggle buttons under one sliding underline', async () => {
    await show(fixIssue, 'failed', 'end')
    expect(q('[role="group"].ri-tabs')!.getAttribute('aria-label')).toBe('Attempt views')
    await click('[data-testid="tab-log"]')
    expect(q('[data-testid="tab-log"]')!.getAttribute('aria-pressed')).toBe('true')
    expect(q('[data-testid="tab-summary"]')!.getAttribute('aria-pressed')).toBe('false')
    expect(host.querySelectorAll('.ri-tabbar')).toHaveLength(1)
  })
})
