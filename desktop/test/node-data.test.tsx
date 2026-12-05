// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import valueEvents from './fixtures/demo-approve-values.json'
import approveEvents from './fixtures/demo-approve.json'
import { I18nProvider } from '../src/i18n/context'
import { dataModel, type ValuesState } from '../src/nodeData'
import { DataTab, DataView } from '../src/nodeDataView'
import type { ApEvent, GraphSummary } from '../src/types'
import { initialValues, reduceAllValues, reduceValues } from '../src/values'

// F2.7 section D: the Data tab. demo-approve-values.json is the demo graph run
// with value recording on (event schema 10); demo-approve.json is the same graph
// recorded with schema 9. The summary below is what GET /runs/{id} returns for
// .agents/graphs/demo-vertical.yaml (pinned on the Go side by
// TestSummarizeGraphDeclaresPortsAndBindingsOfTheDemoGraph).

declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const recorded = valueEvents as unknown as ApEvent[]
const older = approveEvents as unknown as ApEvent[]
const runId = recorded[0]!.run_id

const port = (name: string, type: string, required = true) => ({ name, type, required })
const summary: GraphSummary = {
  nodes: [
    { id: 'apply', type: 'shell', inputs: [port('decision', 'string')], outputs: [] },
    { id: 'approve', type: 'human', inputs: [port('evidence', 'json'), port('summary', 'string')], outputs: [port('decision', 'string')] },
    { id: 'fast', type: 'shell', inputs: [], outputs: [port('stdout', 'string')] },
    { id: 'flaky', type: 'shell', max_attempts: 3, inputs: [], outputs: [port('json', 'json')] },
  ],
  edges: [
    { from: 'approve', to: 'apply' },
    { from: 'fast', to: 'approve' },
    { from: 'flaky', to: 'approve' },
  ],
  bindings: [
    { source: { node: 'approve', port: 'decision' }, target: { node: 'apply', input: 'decision' } },
    { source: { node: 'flaky', port: 'json' }, target: { node: 'approve', input: 'evidence' } },
    { source: { node: 'fast', port: 'stdout' }, target: { node: 'approve', input: 'summary' } },
  ],
}

const ready = (events: ApEvent[], id = events[0]!.run_id): ValuesState => ({ load: 'ready', values: reduceAllValues(id, events) })
const valueEvent = (node: string, port: string) => recorded.find((e) => e.type === 'value_recorded' && e.node_id === node && e.payload.port === port)!
const states = (m: ReturnType<typeof dataModel>) => (m.kind === 'ports' ? [...m.inputs, ...m.outputs].map((r) => r.view.state) : [m.kind])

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

function show(nodeId: string, values: ValuesState, opts: { kind?: string; graph?: GraphSummary; onOpenSettings?: () => void; locale?: 'en' | 'pl' } = {}) {
  act(() =>
    root.render(
      <I18nProvider locale={opts.locale ?? 'en'}>
        <DataView summary={opts.graph ?? summary} nodeId={nodeId} kind={opts.kind} values={values} onOpenSettings={opts.onOpenSettings} />
      </I18nProvider>,
    ),
  )
}

const rows = (id: string) => [...host.querySelectorAll(`[data-testid="${id}"]`)]
const stateOf = (row: Element) => row.querySelector('[data-testid="data-state"]')!.getAttribute('data-state')

describe('recorded values', () => {
  it('shows for every bound input the value of its source and for every output its accepted value, equal to value_recorded', () => {
    const values = ready(recorded)
    for (const node of ['approve', 'apply', 'fast', 'flaky']) {
      const m = dataModel(summary, node, values)
      if (m.kind !== 'ports') throw new Error('ports expected')
      for (const row of m.inputs) {
        const event = valueEvent(row.source!.kind === 'node' ? row.source!.node : '', row.source!.kind === 'node' ? row.source!.port : '')
        expect(row.view.state).toBe('value')
        if (row.view.state !== 'value') continue
        expect(row.view.value).toMatchObject({ value: event.payload.value, type: event.payload.type, sizeBytes: event.payload.size_bytes, truncated: event.payload.truncated, redacted: event.payload.redacted })
      }
      for (const row of m.outputs) {
        const event = valueEvent(node, row.port.name)
        expect(row.view.state === 'value' && row.view.value.value).toBe(event.payload.value)
      }
    }
  })

  it('renders the values as text with their source', () => {
    show('approve', ready(recorded), { kind: 'human' })
    const inputs = rows('data-input')
    expect(inputs.map((r) => r.querySelector('[data-testid="data-source"]')!.textContent)).toEqual(['from flaky.json', 'from fast.stdout'])
    expect(inputs.map(stateOf)).toEqual(['value', 'value'])
    expect(inputs[1]!.querySelector('[data-testid="edge-value-text"]')!.textContent).toBe(valueEvent('fast', 'stdout').payload.value)
  })

  it('pretty-prints json and keeps it collapsible', () => {
    show('approve', ready(recorded))
    const evidence = rows('data-input')[0]!
    expect(evidence.querySelector('details')).not.toBeNull()
    expect(evidence.querySelector('[data-testid="edge-value-text"]')!.textContent).toContain('\n')
  })
})

describe('value states (F2.3 requirement 17 and F2.7 FR13)', () => {
  it('older run: schema 9 cannot carry values', () => {
    expect(new Set(states(dataModel(summary, 'approve', ready(older))))).toEqual(new Set(['older_run']))
  })

  it('not recorded: schema 10 without any value event, with a Settings link', () => {
    const onOpenSettings = vi.fn()
    show('approve', ready(recorded.filter((e) => e.type !== 'value_recorded')), { onOpenSettings })
    expect(rows('data-input').map(stateOf)).toEqual(['not_recorded', 'not_recorded'])
    act(() => (host.querySelector('[data-testid="data-open-settings"]') as HTMLElement).click())
    expect(onOpenSettings).toHaveBeenCalledOnce()
  })

  it('value not carried: size and hash, not a blank', () => {
    const e = valueEvent('fast', 'stdout')
    const events = recorded.map((x) => (x === e ? { ...e, payload: { ...e.payload, value: undefined, truncated: true } } : x))
    show('fast', ready(events))
    const out = rows('data-output')[0]!
    expect(stateOf(out)).toBe('value_not_carried')
    expect(out.textContent).toContain(String(e.payload.sha256))
  })

  it('no value for this port: values were recorded, none for it', () => {
    const events = recorded.filter((x) => x !== valueEvent('fast', 'stdout'))
    expect(states(dataModel(summary, 'fast', ready(events)))).toEqual(['no_value_for_port'])
  })

  it('node not finished: the stream ends before the source node finished', () => {
    const i = recorded.findIndex((e) => e.type === 'node_finished' && e.node_id === 'flaky')
    const cut = recorded.slice(0, i).filter((e) => !(e.type === 'value_recorded' && e.node_id === 'flaky'))
    const m = dataModel(summary, 'approve', ready(cut))
    expect(m.kind === 'ports' && m.inputs[0]!.view).toMatchObject({ state: 'node_not_finished' })
  })

  it('node failed or skipped: no accepted value', () => {
    const events = recorded
      .filter((e) => !(e.type === 'value_recorded' && e.node_id === 'fast'))
      .map((e) => (e.type === 'node_finished' && e.node_id === 'fast' ? { ...e, payload: { ...e.payload, status: 'failed' } } : e))
    expect(states(dataModel(summary, 'fast', ready(events)))).toEqual(['node_failed_or_skipped'])
  })

  it('truncated and redacted are shown with the value', () => {
    const e = valueEvent('fast', 'stdout')
    const events = recorded.map((x) => (x === e ? { ...e, payload: { ...e.payload, truncated: true, redacted: true } } : x))
    show('fast', ready(events))
    const facts = rows('data-output')[0]!.querySelector('[data-testid="edge-value-facts"]')!.textContent!
    expect(facts).toContain('truncated')
    expect(facts).toContain('redacted')
  })

  it('an empty string is an empty value, not missing', () => {
    const e = valueEvent('fast', 'stdout')
    const events = recorded.map((x) => (x === e ? { ...e, payload: { ...e.payload, value: '', size_bytes: 0 } } : x))
    show('fast', ready(events))
    expect(stateOf(rows('data-output')[0]!)).toBe('value')
    expect(host.querySelector('[data-testid="edge-value-empty"]')).not.toBeNull()
  })

  it('optional input not bound', () => {
    const graph: GraphSummary = { ...summary, nodes: summary.nodes.map((n) => (n.id === 'apply' ? { ...n, inputs: [...n.inputs!, port('note', 'string', false)] } : n)) }
    show('apply', ready(recorded), { graph })
    const note = rows('data-input').find((r) => r.getAttribute('data-port') === 'note')!
    expect(stateOf(note)).toBe('not_bound')
    expect(note.textContent).toContain('optional')
  })

  it('bindings unavailable from an older engine response', () => {
    const olderEngine = JSON.parse('{"nodes":[{"id":"fast","type":"shell"}],"edges":[]}') as GraphSummary
    expect(dataModel(olderEngine, 'fast', ready(recorded))).toEqual({ kind: 'bindings_unavailable' })
    show('fast', ready(recorded), { graph: olderEngine })
    expect(host.querySelector('[data-testid="data-bindings-unavailable"]')).not.toBeNull()
    expect(rows('data-output')).toHaveLength(0)
  })

  it('static-unit ambiguity is shown, never guessed', () => {
    const e = valueEvent('fast', 'stdout')
    const second: ApEvent = { ...e, sequence: 10_000, payload: { ...e.payload, node_run_id: 'another-node-run', value: 'other' } }
    const values: ValuesState = { load: 'ready', values: reduceValues(reduceAllValues(runId, recorded), second) }
    show('fast', values)
    const out = rows('data-output')[0]!
    expect(stateOf(out)).toBe('ambiguous')
    expect(out.textContent).not.toContain('other')
    expect(out.textContent).not.toContain(String(e.payload.value))
  })

  it('artifact_ref is shown as a reference only', () => {
    const e = valueEvent('fast', 'stdout')
    const events = recorded.map((x) => (x === e ? { ...e, payload: { ...e.payload, type: 'artifact_ref', value: 'artifacts/report.txt' } } : x))
    show('fast', ready(events))
    expect(host.textContent).toContain('artifacts/report.txt')
    expect(host.textContent).toContain('never opened')
    expect(host.querySelector('a')).toBeNull()
  })

  it('collapses a value over 2 KiB', () => {
    const e = valueEvent('fast', 'stdout')
    const big = 'x'.repeat(3000)
    const events = recorded.map((x) => (x === e ? { ...e, payload: { ...e.payload, value: big, size_bytes: 3000 } } : x))
    show('fast', ready(events))
    expect(rows('data-output')[0]!.querySelector('details')!.hasAttribute('open')).toBe(false)
    show('fast', ready(recorded))
    expect(rows('data-output')[0]!.querySelector('details')!.hasAttribute('open')).toBe(true)
  })

  it('a hostile value is text and creates no element', () => {
    const e = valueEvent('fast', 'stdout')
    const events = recorded.map((x) => (x === e ? { ...e, payload: { ...e.payload, value: '<img src=x onerror=alert(1)>' } } : x))
    show('fast', ready(events))
    expect(host.querySelector('img')).toBeNull()
    expect(host.textContent).toContain('<img src=x onerror=alert(1)>')
  })
})

describe('raw task and command note (FR14)', () => {
  it('says the raw task or command is not recorded for Agent and Shell nodes only', () => {
    show('fast', ready(recorded), { kind: 'shell' })
    expect(host.querySelector('[data-testid="data-raw-note"]')!.textContent).toContain('command arguments')
    show('approve', ready(recorded), { kind: 'human' })
    expect(host.querySelector('[data-testid="data-raw-note"]')).toBeNull()
  })

  it('renders in Polish', () => {
    show('approve', ready(recorded), { kind: 'human', locale: 'pl' })
    expect(host.textContent).toContain('Wejścia')
  })
})

describe('run-level states (review of F2.7 part 2)', () => {
  it('loading while no event arrived and the stream is still open', () => {
    expect(new Set(states(dataModel(summary, 'approve', { load: 'loading', values: initialValues(runId) })))).toEqual(new Set(['loading']))
  })

  it('run unavailable, never "node not finished", when the stream ended without a single event', () => {
    show('approve', { load: 'ready', values: initialValues(runId), lost: true })
    expect(rows('data-input').map(stateOf)).toEqual(['run_unavailable', 'run_unavailable'])
    expect(rows('data-output').map(stateOf)).toEqual(['run_unavailable'])
    expect(host.textContent).not.toContain('Choose another run')
    expect(host.querySelector('[data-testid="data-open-settings"]')).toBeNull()
  })

  it('run unavailable when the engine cannot read the run', () => {
    expect(new Set(states(dataModel(summary, 'approve', { load: 'unavailable' })))).toEqual(new Set(['run_unavailable']))
  })

  it('marks a stream lost mid-replay as possibly incomplete', () => {
    const i = recorded.findIndex((e) => e.type === 'node_finished' && e.node_id === 'flaky')
    show('approve', { ...ready(recorded.slice(0, i)), lost: true })
    expect(host.querySelector('[data-testid="data-incomplete"]')).not.toBeNull()
    show('approve', ready(recorded))
    expect(host.querySelector('[data-testid="data-incomplete"]')).toBeNull()
  })

  it('says the summary is loading, not that bindings are unavailable, before it arrives', () => {
    expect(dataModel(undefined, 'approve', ready(recorded))).toEqual({ kind: 'summary_loading' })
    act(() =>
      root.render(
        <I18nProvider locale="en">
          <DataView nodeId="approve" values={ready(recorded)} />
        </I18nProvider>,
      ),
    )
    expect(host.querySelector('[data-testid="data-summary-loading"]')).not.toBeNull()
    expect(host.querySelector('[data-testid="data-bindings-unavailable"]')).toBeNull()
  })
})

describe('graph-input sources', () => {
  const graph: GraphSummary = {
    ...summary,
    nodes: summary.nodes.map((n) => (n.id === 'fast' ? { ...n, inputs: [port('topic', 'string')] } : n)),
    bindings: [...summary.bindings!, { source: { input: 'topic' }, target: { node: 'fast', input: 'topic' } }],
  }
  const withTopic = (payload: Record<string, unknown>): ApEvent[] => {
    const first = recorded.find((e) => e.type === 'value_recorded')!
    const topic: ApEvent = { ...first, node_id: undefined, node_run_id: undefined, attempt_id: undefined, sequence: recorded[recorded.length - 1]!.sequence + 1, payload: { port: 'inputs.topic', type: 'string', size_bytes: 5, sha256: 'ab', truncated: false, redacted: false, ...payload } }
    return [...recorded, topic]
  }

  it('shows the source as inputs.NAME and the recorded graph input value', () => {
    show('fast', ready(withTopic({ value: 'hello' })), { graph })
    const row = rows('data-input')[0]!
    expect(row.querySelector('[data-testid="data-source"]')!.textContent).toBe('from inputs.topic')
    expect(stateOf(row)).toBe('value')
    expect(row.querySelector('[data-testid="edge-value-text"]')!.textContent).toBe('hello')
  })

  it('reads not recorded or no value for this port like any other source', () => {
    const m = (events: ApEvent[]) => {
      const model = dataModel(graph, 'fast', ready(events))
      return model.kind === 'ports' ? model.inputs[0]!.view.state : model.kind
    }
    expect(m(recorded.filter((e) => e.type !== 'value_recorded'))).toBe('not_recorded')
    expect(m(recorded)).toBe('no_value_for_port')
  })
})

describe('two bindings into one input', () => {
  it('shows the ambiguity and no value instead of picking one', () => {
    const graph: GraphSummary = { ...summary, bindings: [...summary.bindings!, { source: { node: 'flaky', port: 'json' }, target: { node: 'apply', input: 'decision' } }] }
    show('apply', ready(recorded), { graph })
    const row = rows('data-input')[0]!
    expect(stateOf(row)).toBe('ambiguous_binding')
    expect(row.textContent).toContain('approve.decision, flaky.json')
    expect(row.querySelector('[data-testid="edge-value-text"]')).toBeNull()
  })
})

describe('DataTab subscription lifecycle', () => {
  it('subscribes to the run while mounted and unsubscribes on unmount', async () => {
    const stop = vi.fn()
    let deliver: ((e: ApEvent) => void) | undefined
    let end: ((reason: string) => void) | undefined
    const subscribe = vi.fn((_id: string, onEvent: (e: ApEvent) => void, onEnd: (reason: string) => void) => {
      deliver = onEvent
      end = onEnd
      return stop
    })
    const request = vi.fn(async () => ({ status: 200, body: { run: { run_id: runId }, graph: '', graph_summary: summary } }))
    Object.assign(window, { agentplane: { subscribe, request } })
    vi.useFakeTimers()
    try {
      act(() =>
        root.render(
          <I18nProvider locale="en">
            <DataTab runId={runId} summary={summary} nodeId="fast" kind="shell" />
          </I18nProvider>,
        ),
      )
      expect(subscribe).toHaveBeenCalledWith(runId, expect.any(Function), expect.any(Function))
      await act(async () => {
        for (const e of recorded) deliver!(e)
        end!('end')
        await vi.runAllTimersAsync()
      })
      expect(stateOf(rows('data-output')[0]!)).toBe('value')
      act(() => root.render(<I18nProvider locale="en"><span /></I18nProvider>))
      expect(stop).toHaveBeenCalledOnce()
    } finally {
      vi.useRealTimers()
    }
  })
})
