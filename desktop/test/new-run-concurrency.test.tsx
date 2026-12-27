// @vitest-environment jsdom
import { act } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { isBodyAllowed } from '../electron/allowlist.cjs'
import capabilities from './fixtures/capabilities-linux.json'
import agentProgress from './fixtures/agent-progress.json'
import demoApprove from './fixtures/demo-approve.json'
import demoOpen from './fixtures/graph-open-demo.json'
import fixIssueFailed from './fixtures/fix-issue-failed.json'
import type { CapabilityReport, CapabilityResult } from '../src/capabilities'
import { concurrencyBounds, keptConcurrency, recordedConcurrency, requestedConcurrency, shownConcurrency, steppedConcurrency } from '../src/concurrency'
import { I18nProvider } from '../src/i18n/context'
import { NewRun } from '../src/NewRun'
import type { NewRunPorts } from '../src/newRunPorts'
import { NewRunSession } from '../src/newRunSession'
import { RunIdentity } from '../src/overview'
import { reduceAll } from '../src/reducer'
import type { ApEvent } from '../src/types'

// F2.5e requirement 6, the desktop slice of ADR-0064 (#209): the New run stepper chooses a
// lower-only per-run max concurrency within the bounds of the capability report, POST /runs
// carries it through Electron main's key allow-list, the engine's typed 422 is shown by its code,
// and a run shows the value its run_started recorded, or "not recorded" below event schema 19.

declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const linux = capabilities as unknown as CapabilityReport
const reportWith = (m: { default: number; limit: number }): CapabilityReport => ({ ...linux, engine: { ...linux.engine, max_concurrency: m } })
const ok = (m: { default: number; limit: number }): CapabilityResult => ({ kind: 'ok', report: reportWith(m) })

describe('[F2.5e-AC5] the chosen max concurrency stays an integer from 1 to the engine limit', () => {
  const bounds = { default: 3, limit: 4 }

  it('starts at the engine default and steps one at a time, never past either bound', () => {
    expect(shownConcurrency(null, bounds)).toBe(3)
    expect(steppedConcurrency(null, bounds, -1)).toBe(2)
    expect(steppedConcurrency(null, bounds, 1)).toBe(4)
    expect(steppedConcurrency(4, bounds, 1)).toBe(4)
    expect(steppedConcurrency(1, bounds, -1)).toBe(1)
  })

  it('has no value and no step while the bounds are unknown', () => {
    for (const caps of [null, 'loading', { kind: 'unreachable' }, { kind: 'failed', status: 500 }, { kind: 'ok', report: linux }] as const) {
      const b = concurrencyBounds(caps as CapabilityResult | 'loading' | null)
      expect(b, JSON.stringify(caps)).toBeNull()
      expect(shownConcurrency(2, b)).toBeNull()
      expect(steppedConcurrency(2, b, -1)).toBeNull()
      expect(requestedConcurrency(2, b)).toBeUndefined()
    }
  })

  it('drops a value that is not an integer within 1 to the limit', () => {
    for (const bad of [0, -1, 5, 2.5, Number.NaN, Number.POSITIVE_INFINITY, Number.MAX_SAFE_INTEGER + 2]) {
      expect(keptConcurrency(bad, bounds), String(bad)).toBeNull()
      expect(requestedConcurrency(bad, bounds), String(bad)).toBeUndefined()
    }
    expect(keptConcurrency(1, bounds)).toBe(1)
    expect(keptConcurrency(4, bounds)).toBe(4)
  })

  it('sends a value only when it differs from the engine default', () => {
    expect(requestedConcurrency(null, bounds)).toBeUndefined()
    expect(requestedConcurrency(3, bounds)).toBeUndefined()
    expect(requestedConcurrency(1, bounds)).toBe(1)
    expect(requestedConcurrency(4, bounds)).toBe(4)
  })
})

describe('[F2.5e-AC5] Electron main forwards max_concurrency on POST /runs', () => {
  it('allows the key beside the grant and the inputs, and still refuses a path', () => {
    expect(isBodyAllowed('POST', '/runs', { graph_grant: 'g', inputs: [], max_concurrency: 1 })).toBe(true)
    expect(isBodyAllowed('POST', '/runs', { graph_grant: 'g', max_concurrency: 1, graph_path: '/x.yaml' })).toBe(false)
    expect(isBodyAllowed('POST', '/graphs/validate', { grant: 'g', max_concurrency: 1 })).toBe(false)
  })
})

describe('[F2.5e-AC5] a run shows the max concurrency its run_started recorded', () => {
  const identity = (events: unknown) =>
    renderToStaticMarkup(
      <I18nProvider locale="en">
        <RunIdentity run={reduceAll(events as ApEvent[])} />
      </I18nProvider>,
    )
  const shown = (out: string) => /data-testid="run-concurrency">([^<]*)</.exec(out)?.[1]

  it('shows the recorded value of a schema-19 run, from recorded engine streams', () => {
    expect(shown(identity(fixIssueFailed))).toBe('2')
    expect(shown(identity(agentProgress))).toBe('1')
  })

  it('shows not recorded for a run below schema 19, in EN and PL', () => {
    expect((demoApprove as ApEvent[])[0]!.event_schema_version).toBeLessThan(19)
    expect(shown(identity(demoApprove))).toBe('not recorded')
    const pl = renderToStaticMarkup(
      <I18nProvider locale="pl">
        <RunIdentity run={reduceAll(demoApprove as ApEvent[])} />
      </I18nProvider>,
    )
    expect(shown(pl)).toBe('nie zapisano')
  })

  it('judges by the schema of run_started, not of a newer later event', () => {
    const events = (demoApprove as ApEvent[]).map((e, i) => (i === 0 ? e : { ...e, event_schema_version: 19 }))
    expect(recordedConcurrency(reduceAll(events))).toEqual({ kind: 'notRecorded' })
  })

  it('is unknown before run_started and for a schema-19 value that is not a positive integer', () => {
    expect(shown(identity([]))).toBe('unknown')
    const started = (fixIssueFailed as ApEvent[])[0]!
    for (const bad of [0, -2, 1.5, '2', undefined]) {
      const event = { ...started, payload: { ...started.payload, max_concurrency: bad } }
      expect(recordedConcurrency(reduceAll([event])), String(bad)).toEqual({ kind: 'unknown' })
    }
  })
})

// The screen over a fake bridge: what POST /runs carried, and how a typed refusal is shown.
function makeBridge(reports: CapabilityResult[], runAnswer: () => { status: number; body: unknown }) {
  const runs: Record<string, unknown>[] = []
  let reads = 0
  const request = vi.fn(async (method: string, path: string, body?: Record<string, unknown>): Promise<{ status: number; body: unknown }> => {
    if (path === '/capabilities') {
      const r = reports[Math.min(reads++, reports.length - 1)]!
      return r.kind === 'ok' ? { status: 200, body: r.report } : { status: 503, body: {} }
    }
    if (path === '/graphs/open') return { status: 200, body: demoOpen }
    if (path === '/graphs/validate') return { status: 200, body: { status: 'valid', diagnostics: [] } }
    if (method === 'POST' && path === '/runs') {
      runs.push(body ?? {})
      return runAnswer()
    }
    return { status: 503, body: {} }
  })
  const agentplane = { request, repositories: async () => ({ items: [], notice: null }), openGraph: vi.fn(), openRecentGraph: vi.fn(), recentGraphs: async () => [], closeGraph: async () => true }
  return { agentplane, runs, reads: () => reads }
}

let root: Root
let host: HTMLDivElement
const started = vi.fn()
beforeEach(() => {
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
  started.mockReset()
})

const flush = async () => {
  for (let i = 0; i < 4; i++) await act(async () => void (await new Promise<void>((r) => setTimeout(r, 0))))
}
const mount = async (bridge: ReturnType<typeof makeBridge>, locale: 'en' | 'pl' = 'en') => {
  Object.assign(window, { agentplane: bridge.agentplane })
  await act(async () =>
    root.render(
      <I18nProvider locale={locale}>
        <NewRun onStarted={started} initialGraph={{ grant: 'G', label: 'demo.yaml' }} />
      </I18nProvider>,
    ),
  )
  await flush()
}
const q = (id: string) => host.querySelector<HTMLElement>(`[data-testid="${id}"]`)
const click = async (id: string) => {
  await act(async () => q(id)!.click())
  await flush()
}
const value = () => q('nr-conc-value')!.textContent
const accepted = () => ({ status: 202, body: { run_id: 'run-1' } })
const aboveLimit = () => ({ status: 422, body: { error: { code: 'max_concurrency_above_limit', message: 'max_concurrency must be at most 1 (serve --max-concurrency)' } } })

describe('[F2.5e-AC5] New run sends the chosen max concurrency', () => {
  it('sends a lowered value through the allowed body keys', async () => {
    const bridge = makeBridge([ok({ default: 3, limit: 3 })], accepted)
    await mount(bridge)
    expect(value()).toBe('3')
    expect((q('nr-conc-up') as HTMLButtonElement).disabled).toBe(true)
    await click('nr-conc-down')
    await click('nr-conc-down')
    expect(value()).toBe('1')
    expect((q('nr-conc-down') as HTMLButtonElement).disabled).toBe(true)
    await click('run')
    expect(bridge.runs).toEqual([{ graph_grant: 'G', graph_version: demoOpen.version, inputs: [], max_concurrency: 1 }])
    expect(isBodyAllowed('POST', '/runs', bridge.runs[0])).toBe(true)
    expect(started).toHaveBeenCalledWith('run-1')
  })

  it('sends no value when the engine default is kept, or stepped back to', async () => {
    const bridge = makeBridge([ok({ default: 2, limit: 4 })], accepted)
    await mount(bridge)
    await click('nr-conc-up')
    await click('nr-conc-down')
    await click('run')
    expect(bridge.runs).toEqual([{ graph_grant: 'G', graph_version: demoOpen.version, inputs: [] }])
  })

  it('keeps the stepper disabled and sends nothing when the report has no value', async () => {
    const bridge = makeBridge([{ kind: 'ok', report: linux }], accepted)
    await mount(bridge)
    expect(value()).toBe('—')
    expect((q('nr-conc-down') as HTMLButtonElement).disabled).toBe(true)
    expect((q('nr-conc-up') as HTMLButtonElement).disabled).toBe(true)
    await click('run')
    expect(bridge.runs).toEqual([{ graph_grant: 'G', graph_version: demoOpen.version, inputs: [] }])
  })

  it('starts again from the engine default after the screen is opened anew', async () => {
    const bridge = makeBridge([ok({ default: 3, limit: 3 })], accepted)
    await mount(bridge)
    await click('nr-conc-down')
    expect(value()).toBe('2')
    act(() => root.unmount())
    root = createRoot(host)
    await mount(bridge)
    expect(value()).toBe('3')
  })
})

describe('[F2.5e-AC5] the engine refuses a value above its limit', () => {
  it('shows the typed refusal with the engine message as received, reads the limit again and drops the value it no longer allows', async () => {
    // The engine restarted with a lower limit after the screen read the report.
    const bridge = makeBridge([ok({ default: 3, limit: 3 }), ok({ default: 1, limit: 1 })], aboveLimit)
    await mount(bridge)
    await click('nr-conc-down')
    await click('run')
    expect(bridge.runs).toEqual([{ graph_grant: 'G', graph_version: demoOpen.version, inputs: [], max_concurrency: 2 }])
    expect(started).not.toHaveBeenCalled()
    const row = q('start-error')!.textContent ?? ''
    expect(row).toContain('max concurrency is above the engine limit')
    expect(row).toContain('max_concurrency must be at most 1 (serve --max-concurrency)')
    expect(bridge.reads()).toBe(2)
    expect(value()).toBe('1')
    expect((q('nr-conc-up') as HTMLButtonElement).disabled).toBe(true)
  })

  it('names the refusal by its code in Polish too', async () => {
    const bridge = makeBridge([ok({ default: 3, limit: 3 }), ok({ default: 2, limit: 2 })], aboveLimit)
    await mount(bridge, 'pl')
    await click('nr-conc-down')
    await click('run')
    expect(q('start-error')!.textContent).toContain('maks. współbieżność przekracza limit silnika')
    expect(value()).toBe('2')
  })

  it('shows another refusal as a plain refused start and does not read the report again', async () => {
    const bridge = makeBridge([ok({ default: 3, limit: 3 })], () => ({ status: 422, body: { error: { code: 'invalid_graph', message: 'max_concurrency_above_limit' } } }))
    await mount(bridge)
    await click('nr-conc-down')
    await click('run')
    expect(q('start-error')!.textContent).toContain('The run did not start')
    expect(q('start-error')!.textContent).not.toContain('engine limit')
    expect(bridge.reads()).toBe(1)
    expect(value()).toBe('2')
  })
})

describe('[F2.5e-AC5] the session keeps the chosen value while a run is being started', () => {
  it('ignores a step during the start and sends the value chosen before it', async () => {
    const sent: (number | undefined)[] = []
    let answer!: (r: { runId: string }) => void
    const ports: NewRunPorts = {
      openGraph: async () => ({ ok: true, grant: 'G', label: 'g.yaml', exists: true }),
      openRecentGraph: async () => ({ canceled: true }),
      recentGraphs: async () => [],
      closeGraph: async () => true,
      validate: async () => ({ status: 'valid', diagnostics: [] }),
      document: async () => ({ text: 'x', hash: 'h0', definition: demoOpen.definition as never }),
      repositories: async () => [],
      edit: async () => ({ ok: false, code: 'x', message: 'x' }),
      save: async () => ({ kind: 'failed', code: 'x', message: 'x' }),
      start: (_grant, _inputs, maxConcurrency) => {
        sent.push(maxConcurrency)
        return new Promise((r) => (answer = r))
      },
      capabilities: async () => ok({ default: 4, limit: 4 }),
      agentSettings: async () => ({ catalogue: 'ok', ignored: false, pending: false, adapters: [] }),
    }
    const s = new NewRunSession(ports)
    s.start()
    await s.chooseFile()
    await flush()
    s.stepConcurrency(-1)
    const run = s.run(() => undefined)
    s.stepConcurrency(-1)
    expect(s.snapshot().concurrency).toBe(3)
    answer({ runId: 'r' })
    await run
    expect(sent).toEqual([3])
  })
})

// F2.5i: the Settings value becomes `serve --max-concurrency N`, so the report says {default: N, limit: N}
// after the restart and New run, which reads the report each time it opens, follows it, lower-only.
describe('[F2.5i-AC5] New run follows the configured default and stays lower-only', () => {
  it('opened after a restart with N = 3 starts at 3, steps only from 1 to 3 and sends no value at 3', async () => {
    const bridge = makeBridge([ok({ default: 2, limit: 2 }), ok({ default: 3, limit: 3 })], accepted)
    await mount(bridge)
    expect(value()).toBe('2')
    // The engine restarted with --max-concurrency 3; New run is opened anew and reads the report again.
    act(() => root.unmount())
    root = createRoot(host)
    await mount(bridge)
    expect(bridge.reads()).toBe(2)
    expect(value()).toBe('3')
    expect((q('nr-conc-up') as HTMLButtonElement).disabled).toBe(true)
    for (let i = 0; i < 4; i++) await click('nr-conc-down')
    expect(value()).toBe('1')
    for (let i = 0; i < 4; i++) if (!(q('nr-conc-up') as HTMLButtonElement).disabled) await click('nr-conc-up')
    expect(value()).toBe('3')
    await click('run')
    expect(bridge.runs).toEqual([{ graph_grant: 'G', graph_version: demoOpen.version, inputs: [] }])
  })

  it('a lowered value is sent for that run only', async () => {
    const bridge = makeBridge([ok({ default: 3, limit: 3 })], accepted)
    await mount(bridge)
    await click('nr-conc-down')
    await click('run')
    expect(bridge.runs).toEqual([{ graph_grant: 'G', graph_version: demoOpen.version, inputs: [], max_concurrency: 2 }])
  })
})
