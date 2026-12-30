// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import fixIssueEvents from './fixtures/fix-issue-failed.json'
import { RunInspector } from '../src/inspector/RunInspector'
import { exportBlock } from '../src/RunExport'
import { createBridge, type BridgeRun } from '../src/storybook/bridge'
import { summaryOf } from '../src/storybook/fixtures'
import type { ApEvent, RunExportResult } from '../src/types'

// F3.7c: the Export control of the run inspector, over a recorded run and the
// in-memory bridge (no sidecar, no dialog).

declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver

const events = fixIssueEvents as unknown as ApEvent[]
const RUN = events[0]!.run_id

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

async function show(shown: ApEvent[], status: string, ending: BridgeRun['ending'], exportRun = vi.fn(async (): Promise<RunExportResult> => ({ ok: true, name: 'run.json' }))) {
  const graph = { nodes: [{ id: 'read-issue', type: 'shell' }], edges: [] }
  window.tarmind = { ...createBridge({ runs: [{ summary: summaryOf(shown, status), graph, yaml: '', events: shown, ending }] }), exportRun }
  await act(async () => {
    root.render(<RunInspector runId={RUN} onBack={() => undefined} />)
  })
  await act(async () => {
    await new Promise((r) => setTimeout(r, 80))
  })
  return exportRun
}
// The menu is a portal into the body.
const q = (id: string) => document.querySelector<HTMLElement>(`[data-testid="${id}"]`)
const click = async (id: string) => {
  await act(async () => {
    q(id)!.click()
  })
}

describe('run export control', () => {
  it('[F3.7c-AC4] offers JSON and CSV for a finished run and says which file was saved', async () => {
    const exportRun = await show(events, 'failed', 'end')
    const button = q('run-export')!
    expect(button.textContent).toBe('Export…')
    expect(button.hasAttribute('aria-disabled')).toBe(false)
    await click('run-export')
    expect(button.getAttribute('aria-expanded')).toBe('true')
    expect([q('run-export-json')!.textContent, q('run-export-csv')!.textContent]).toEqual(['JSON', 'CSV'])
    await click('run-export-csv')
    expect(exportRun).toHaveBeenCalledExactlyOnceWith(RUN, 'csv')
    expect(q('run-export-done')!.textContent).toBe('Saved run.json')
    expect(document.activeElement).toBe(button)
  })

  it('[F3.7c-AC4] shows a failure and says nothing of a cancelled dialog', async () => {
    const answers: RunExportResult[] = [
      { ok: false, code: 'inside_store', message: 'Choose a place outside the run store.' },
      { ok: false, canceled: true },
    ]
    await show(events, 'failed', 'end', vi.fn(async () => answers.shift()!))
    await click('run-export')
    await click('run-export-json')
    expect(q('run-export-problem')!.textContent).toBe('Export failed: Choose a place outside the run store.')
    await click('run-export')
    await click('run-export-json')
    expect(q('run-export-problem')).toBeNull()
    expect(q('run-export-done')).toBeNull()
  })

  it('[F3.7c-AC4] shows a rejected bridge call as words and can be used again', async () => {
    await show(
      events,
      'failed',
      'end',
      vi.fn(async () => {
        throw new Error("Error invoking remote method 'ap:exportRun': boom")
      }),
    )
    await click('run-export')
    await click('run-export-json')
    expect(q('run-export-problem')!.textContent).not.toContain('ap:exportRun')
    expect(q('run-export')!.hasAttribute('aria-disabled')).toBe(false)
  })

  it('[F3.7c-AC4] is unavailable with a reason while the run is running', async () => {
    const cut = events.findIndex((e) => e.type === 'attempt_input')
    const exportRun = await show(events.slice(0, cut + 1), 'running', 'open')
    const button = q('run-export')!
    expect(button.getAttribute('aria-disabled')).toBe('true')
    const reason = 'Export is available after the run finishes.'
    expect(button.title).toBe(reason)
    expect(document.getElementById(button.getAttribute('aria-describedby')!)!.textContent).toBe(reason)
    await click('run-export')
    expect(q('run-export-menu')).toBeNull()
    expect(exportRun).not.toHaveBeenCalled()
    expect(q('run-stop')).not.toBeNull()
  })

  it('[F3.7c-AC4] derives the reason from the run and its stream', () => {
    expect(exportBlock({ status: 'running', eventCount: 0 }, null)).toBe('loading')
    expect(exportBlock({ status: 'running', eventCount: 3 }, null)).toBe('running')
    expect(exportBlock({ status: 'running', eventCount: 3 }, 'storage')).toBe('notStored')
    expect(exportBlock({ status: 'interrupted', eventCount: 3 }, null)).toBeNull()
    expect(exportBlock({ status: 'succeeded', eventCount: 3 }, null)).toBeNull()
  })
})
