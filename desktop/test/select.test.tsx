import type { ReactNode } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { AddBindingForm } from '../src/editor/AddBindingForm'
import { addOp, bindingRows, setSelectOp } from '../src/editor/bindings'
import { EdgeInspector } from '../src/editor/EdgeInspector'
import { edgeValueView } from '../src/editor/edgeValue'
import type { Definition } from '../src/editor/types'
import type { GraphDocument } from '../src/editor/useGraphDocument'
import { I18nProvider } from '../src/i18n/context'
import type { ApEvent } from '../src/types'
import type { RunValuesStream, ValuesPicker } from '../src/useRunValues'
import { noChoice, pickerRuns, resolveRun } from '../src/valuePicker'
import { outputSlot, reduceAllValues, selectedInputSlot } from '../src/values'

// F2.3b (ADR-0040): a binding may select one field of a json value. The renderer
// shows the engine's select, offers the field for json sources only, sends the
// operations and shows the selected value the engine recorded on the target.

const RUN = 'run-select'
const VERSION = 'sha256-v0:select'

const def: Definition = {
  id: 'select',
  inputs: { config: { type: 'json' }, title: { type: 'string' } },
  nodes: {
    p: { type: 'shell', outputs: { json: { type: 'json', required: true }, text: { type: 'string' } } },
    c: { type: 'shell', inputs: { count: { type: 'number' }, json: { type: 'json' }, name: { type: 'string' } }, outputs: { count: { type: 'number' } } },
  },
  edges: [
    { from: 'p.outputs.json', to: 'c.inputs.count', select: '/result/count' },
    { from: 'p.outputs.json', to: 'c.inputs.json' },
  ],
  graph_input_bindings: [{ from: 'inputs.title', to: 'c.inputs.name' }],
  outputs: {},
}

let sequence = 0
const event = (type: string, extra: Partial<ApEvent> & { payload?: Record<string, unknown> } = {}, schema = 16): ApEvent =>
  ({ event_schema_version: schema, type, timestamp: '2026-11-29T10:00:00Z', sequence: ++sequence, run_id: RUN, graph_id: 'select', graph_version: VERSION, payload: {}, ...extra }) as ApEvent

const recordedRun = (schema = 16): ApEvent[] => {
  sequence = 0
  return [
    event('run_started', { payload: { node_count: 2 } }, schema),
    event('node_started', { node_id: 'p', node_run_id: 'nr-p' }, schema),
    event('value_recorded', { node_id: 'p', node_run_id: 'nr-p', payload: { node_run_id: 'nr-p', port: 'json', type: 'json', size_bytes: 22, sha256: 'a'.repeat(64), truncated: false, redacted: false, value: '{"result":{"count":7}}' } }, schema),
    event('node_finished', { node_id: 'p', node_run_id: 'nr-p', payload: { status: 'succeeded' } }, schema),
    event('value_recorded', { node_id: 'c', node_run_id: 'nr-c', payload: { node_run_id: 'nr-c', port: 'count', type: 'number', size_bytes: 1, sha256: 'b'.repeat(64), truncated: false, redacted: false, value: '7', select: '/result/count' } }, schema),
    event('node_started', { node_id: 'c', node_run_id: 'nr-c' }, schema),
    event('value_recorded', { node_id: 'c', node_run_id: 'nr-c', attempt_id: '', payload: { node_run_id: 'nr-c', port: 'count', type: 'number', size_bytes: 2, sha256: 'c'.repeat(64), truncated: false, redacted: false, value: '70' } }, schema),
    event('node_finished', { node_id: 'c', node_run_id: 'nr-c', payload: { status: 'succeeded' } }, schema),
  ]
}

function picker(events: ApEvent[]): ValuesPicker {
  const runs = pickerRuns([{ run_id: RUN, graph_id: 'select', started_at: '2026-11-29T10:00:00Z', status: 'succeeded', event_count: events.length, graph_version: VERSION }], 'select', VERSION)
  const stream: RunValuesStream = { load: 'ready', values: reduceAllValues(RUN, events), lost: false, reconnect: () => undefined }
  return { runs, runsStatus: 'ready', choice: noChoice, resolved: resolveRun(runs, noChoice), stream, choose: () => undefined, confirm: () => undefined }
}

const html = (node: ReactNode) => renderToStaticMarkup(<I18nProvider locale="en">{node}</I18nProvider>)
const noDoc = {} as GraphDocument

const view = (events: ApEvent[], from: string, to: string, select?: string) => {
  const p = picker(events)
  return edgeValueView({ runs: p.runs, runsStatus: p.runsStatus, resolved: p.resolved, stream: p.stream, from, to, select })
}

describe('selected values (F2.3b)', () => {
  it('keeps a selected input apart from an output of the same name', () => {
    const values = reduceAllValues(RUN, recordedRun())
    const selected = selectedInputSlot(values, 'c', 'count')
    const output = outputSlot(values, 'c', 'count')
    expect(selected?.kind === 'value' && selected.value.value).toBe('7')
    expect(selected?.kind === 'value' && selected.value.select).toBe('/result/count')
    expect(output?.kind === 'value' && output.value.value).toBe('70')
  })

  it('[F2.3b-AC10] a selecting edge shows the selected member, not the whole source', () => {
    const v = view(recordedRun(), 'p.outputs.json', 'c.inputs.count', '/result/count')
    expect(v.state).toBe('value')
    expect(v.state === 'value' && v.value.value).toBe('7')
    // The same source without select is the whole recorded value.
    const whole = view(recordedRun(), 'p.outputs.json', 'c.inputs.json')
    expect(whole.state === 'value' && whole.value.value).toBe('{"result":{"count":7}}')
  })

  it('names the target when its selection failed, and an older run as older', () => {
    const failed = recordedRun().filter((e) => !(e.type === 'value_recorded' && e.node_id === 'c')).map((e) => (e.node_id === 'c' && e.type === 'node_finished' ? { ...e, payload: { status: 'failed' } } : e))
    const v = view(failed, 'p.outputs.json', 'c.inputs.count', '/result/count')
    expect(v).toEqual({ state: 'node_failed_or_skipped', status: 'failed', node: 'c' })
    const older = recordedRun(15).filter((e) => !(e.type === 'value_recorded' && e.payload.select))
    expect(view(older, 'p.outputs.json', 'c.inputs.count', '/result/count').state).toBe('older_run')
  })

  it('says the target has not resolved its inputs yet while it is pending', () => {
    // The source finished; the target still waits (another producer), so nothing was selected yet.
    const waiting = recordedRun().filter((e) => e.node_id !== 'c')
    expect(view(waiting, 'p.outputs.json', 'c.inputs.count', '/result/count')).toEqual({ state: 'node_not_finished', status: 'pending', node: 'c' })
    // A graph input source has no node: the target alone decides.
    expect(view(waiting, 'inputs.config', 'c.inputs.count', '/n')).toEqual({ state: 'node_not_finished', status: 'pending', node: 'c' })
  })

  it('[F2.3b-AC10] the edge inspector shows the pointer beside the recorded value', () => {
    const out = html(<EdgeInspector def={def} edge={{ kind: 'edge', from: 'p.outputs.json', to: 'c.inputs.count' }} picker={picker(recordedRun())} />)
    expect(out).toContain('data-testid="edge-select"')
    expect(out).toContain('/result/count')
    expect(out).toContain('data-testid="edge-value-selected"')
    expect(out).toContain('The field selected by /result/count, as c received it.')
  })

  it('offers the select field only for a json source', () => {
    const json = html(<EdgeInspector def={def} edge={{ kind: 'edge', from: 'p.outputs.json', to: 'c.inputs.json' }} picker={picker(recordedRun())} g={noDoc} />)
    expect(json).toContain('data-testid="select-editor"')
    const text = html(<EdgeInspector def={def} edge={{ kind: 'binding', from: 'inputs.title', to: 'c.inputs.name' }} picker={picker(recordedRun())} g={noDoc} />)
    expect(text).not.toContain('data-testid="select-editor"')
    expect(html(<AddBindingForm g={noDoc} def={def} onChanged={() => undefined} onCancel={() => undefined} fixedSource="inputs.config" />)).toContain('data-testid="add-binding-select"')
    expect(html(<AddBindingForm g={noDoc} def={def} onChanged={() => undefined} onCancel={() => undefined} fixedSource="inputs.title" />)).not.toContain('data-testid="add-binding-select"')
  })

  it('lists the select in the binding row and sends it in the operations', () => {
    expect(bindingRows(def, []).find((r) => r.to === 'c.inputs.count')?.select).toBe('/result/count')
    expect(addOp('p.outputs.json', 'c.inputs.count', '/n')).toEqual({ op: 'add_edge', from: 'p.outputs.json', to: 'c.inputs.count', select: '/n' })
    expect(addOp('inputs.config', 'c.inputs.name')).toEqual({ op: 'add_graph_input_binding', from: 'inputs.config', to: 'c.inputs.name' })
    expect(setSelectOp({ kind: 'edge', from: 'p.outputs.json', to: 'c.inputs.count' }, '')).toEqual({ op: 'set_edge_select', from: 'p.outputs.json', to: 'c.inputs.count', select: '' })
  })
})
