// @vitest-environment jsdom
import { ReactFlowProvider } from '@xyflow/react'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { renderToStaticMarkup } from 'react-dom/server'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { addAfterOps, layoutFor, offer, PreviewFailed, sourceOf, spotAfter, type Preview } from '../src/editor/addAfter'
import { AddPlus } from '../src/editor/AddPlus'
import { edited, fromNew, undo, type DocState } from '../src/editor/doc'
import { CanvasCtx, StepCard, type CanvasState } from '../src/editor/StepCard'
import type { Definition, NodeTypeDescriptor, Op, OpenResponse } from '../src/editor/types'
import { useAddAfter } from '../src/editor/useAddAfter'
import { useGraphDocument, type GraphDocument } from '../src/editor/useGraphDocument'
import { I18nProvider } from '../src/i18n/context'
import type { Diagnostic } from '../src/types'
import fixture from './fixtures/add-after-batches.json'
import types from './fixtures/node-types.json'

// "Add a step after" (F2.1b requirement 6). The batches in the fixture are also
// applied by the real edit package (internal/adapter/yamlgraph/edit/add_after_test.go).

declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const def = fixture.definition as unknown as Definition
const nodeTypes = types as unknown as Record<string, NodeTypeDescriptor>
const STARTER: Record<string, Record<string, unknown>> = { shell: { command: '' }, agent: { adapter: '', workspace: '', task: '' }, gate: { check_id: '', kind: 'json_predicate' }, human: { prompt: '' } }

/** The engine's answer to a preview, as far as `offer` reads it. */
const engine =
  (diagnostics: Diagnostic[] = [], refuse = false): Preview =>
  async (ops) => {
    if (refuse) return { ok: false, refused: true, message: 'refused' }
    const add = ops[0] as Extract<Op, { op: 'add_node' }>
    const definition = { ...def, nodes: { ...def.nodes, [add.id]: { type: add.type, config: STARTER[add.type] } } }
    return { ok: true, doc: { text: 't', definition, diagnostics, node_types: nodeTypes } as unknown as OpenResponse }
  }

/** An engine that gives no verdict on the batches `lost` picks. */
const unreachable =
  (lost: (ops: Op[]) => boolean): Preview =>
  async (ops) => (lost(ops) ? { ok: false, refused: false, message: 'the engine could not be reached' } : engine()(ops))

describe('the batch behind the plus', () => {
  it.each(fixture.cases)('is one add, port, edge and layout batch: $name [F2.1b-AC7]', async (c) => {
    const source = sourceOf(def, nodeTypes, c.source.node, (c.source as { port?: string }).port)!
    const plan = await offer(def, source, c.kind, engine())
    expect(addAfterOps(plan!, { [`${c.kind}_1`]: { x: 400, y: 0 } })).toEqual(c.ops)
  })

  it('offers no continuation where a step produces nothing to read', () => {
    expect(sourceOf(def, nodeTypes, 'ask')).toBeNull() // it has an output, so no plus on its edge
    expect(sourceOf({ ...def, nodes: { x: { type: 'human' } } }, nodeTypes, 'x')).toBeNull() // fixed outputs
    expect(sourceOf({ ...def, nodes: { x: { type: 'mystery' } } }, nodeTypes, 'x')).toBeNull()
  })

  it('offers a kind only when the engine accepts it and it can use the output', async () => {
    const text = sourceOf(def, nodeTypes, 'read', 'stdout')!
    const data = sourceOf(def, nodeTypes, 'read', 'json')!
    expect(await offer(def, text, 'shell', engine())).not.toBeNull()
    expect(await offer(def, text, 'gate', engine())).toBeNull() // the new check reads structured data only
    expect(await offer(def, data, 'gate', engine())).not.toBeNull()
    expect(await offer(def, text, 'shell', engine([], true))).toBeNull()
    const elsewhere: Diagnostic = { severity: 'error', code: 'E_X', message: 'm', location: { node_id: 'ask' } } as Diagnostic
    expect(await offer(def, text, 'shell', engine([elsewhere]))).toBeNull()
    expect(await offer(def, text, 'shell', engine([elsewhere]), [elsewhere])).not.toBeNull()
    const own: Diagnostic = { severity: 'error', code: 'E_X', message: 'm', location: { node_id: 'shell_1' } } as Diagnostic
    expect(await offer(def, text, 'shell', engine([own]))).not.toBeNull()
  })

  it('lists the new input to be shown only where a setting takes it and the engine accepts [F2.1b-AC7]', async () => {
    const text = sourceOf(def, nodeTypes, 'read', 'stdout')!
    const data = sourceOf(def, nodeTypes, 'read', 'json')!
    expect((await offer(def, text, 'human', engine()))!.show).toBe('context_inputs')
    expect((await offer(def, data, 'human', engine()))!.show).toBeUndefined() // the setting takes text only
    expect((await offer(def, text, 'shell', engine()))!.show).toBeUndefined()
    const refusing: Preview = async (ops) => (ops.some((o) => o.op === 'set_config') ? { ok: false, refused: true, message: 'refused' } : engine()(ops))
    const plan = (await offer(def, text, 'human', refusing))!
    expect(plan.show).toBeUndefined()
    expect(addAfterOps(plan, {}).map((o) => o.op)).not.toContain('set_config')
  })

  it('reports a preview without a verdict instead of leaving the shown input out', async () => {
    const text = sourceOf(def, nodeTypes, 'read', 'stdout')!
    await expect(offer(def, text, 'human', unreachable((ops) => ops.some((o) => o.op === 'set_config')))).rejects.toBeInstanceOf(PreviewFailed)
  })

  it('does not name an input after a setting the new step already has', async () => {
    const source = { node: 'read', port: 'task', type: 'string', create: false }
    expect((await offer(def, source, 'agent', engine()))!.input).toBe('input_task')
  })

  it('places the new card to the right without covering another and pins the unplaced ones', () => {
    const source = { x: 0, y: 0, w: 236, h: 120 }
    const other = { x: 332, y: 0, w: 236, h: 200 }
    const spot = spotAfter(source, [source, other], { w: 236, h: 200 })
    expect(spot).toEqual({ x: 332, y: 224 })
    const stored = { ...def, metadata: { layout: { nodes: { read: { x: 1, y: 1 } } } } } as Definition
    expect(layoutFor(stored, { read: { x: 1, y: 1 }, plan: { x: 5.4, y: 6 } }, 'shell_1', spot)).toEqual({ plan: { x: 5, y: 6 }, shell_1: spot })
  })
})

const ctx = (more: Partial<CanvasState>): CanvasState => ({ def, nodeTypes, selectedNode: null, badges: { nodes: {}, edges: {}, ports: {} }, focusPort: null, readOnly: false, reasons: {}, menuFor: null, openMenu: () => undefined, connecting: false, addFor: null, openAdd: () => undefined, ...more })
const card = (id: string, more: Partial<CanvasState> = {}) => {
  const props = { data: { id, kind: def.nodes[id]!.type } } as unknown as Parameters<typeof StepCard>[0]
  const host = document.createElement('div')
  host.innerHTML = renderToStaticMarkup(
    <I18nProvider locale="en">
      <ReactFlowProvider>
        <CanvasCtx.Provider value={ctx(more)}>
          <StepCard {...props} />
        </CanvasCtx.Provider>
      </ReactFlowProvider>
    </I18nProvider>,
  )
  return host
}
const plus = (host: HTMLElement) => [...host.querySelectorAll('.v2-plus')]

describe('the plus on a card', () => {
  it('is visible on an unused output and waits for hover on a used one [F2.1b-AC7]', () => {
    const [stdout, json] = plus(card('read'))
    expect(stdout!.classList.contains('used')).toBe(false)
    expect(json!.classList.contains('used')).toBe(true)
    expect(stdout!.querySelector('button')!.getAttribute('aria-label')).toBe('Add a step after read, using stdout')
  })

  it('a step without outputs has one, named after the step', () => {
    const buttons = plus(card('build'))
    expect(buttons).toHaveLength(1)
    expect(buttons[0]!.classList.contains('end')).toBe(true)
    expect(buttons[0]!.querySelector('button')!.getAttribute('aria-label')).toBe('Add a step after build')
  })

  it('is absent on a read-only graph and while a connection is dragged [F2.1b-AC7]', () => {
    for (const id of ['read', 'build']) {
      expect(plus(card(id, { readOnly: true }))).toHaveLength(0)
      expect(plus(card(id, { connecting: true }))).toHaveLength(0)
    }
  })
})

describe('the menu behind the plus', () => {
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

  const start = fromNew('g', 'a.yaml', 'before')
  const doc = { ...start, analysis: { ...start.analysis, definition: def, nodeTypes } }

  const notify = vi.fn()
  beforeEach(() => notify.mockClear())

  function Harness({ run, preview, onAdded }: { run: (ops: Op[]) => Promise<{ ok: boolean }>; preview: Preview; onAdded: (id: string) => void }) {
    const add = useAddAfter({ g: { previewOps: preview } as never, doc, run, onAdded, notify })
    return (
      <>
        <AddPlus node="build" open={add.openKey === 'build|'} onOpen={add.open} />
        {add.view}
      </>
    )
  }
  const mount = async (run: (ops: Op[]) => Promise<{ ok: boolean }>, onAdded: (id: string) => void = () => undefined, preview = engine()) => {
    await act(async () =>
      root.render(
        <I18nProvider locale="en">
          <ReactFlowProvider initialNodes={[{ id: 'build', position: { x: 0, y: 0 }, data: {} }]}>
            <Harness run={run} preview={preview} onAdded={onAdded} />
          </ReactFlowProvider>
        </I18nProvider>,
      ),
    )
    return host.querySelector('button')!
  }
  const menu = () => document.querySelector('[data-testid="add-after-menu"]')
  const items = () => [...document.querySelectorAll<HTMLElement>('[data-testid="add-after-menu"] [role="menuitem"]')]

  it('opens from the keyboard and Escape returns focus to the plus [F2.1b-AC7]', async () => {
    const button = await mount(async () => ({ ok: true }))
    button.focus()
    await act(async () => button.click()) // Enter on a button is a click with detail 0
    expect(items().map((i) => i.dataset.testid)).toEqual(['add-after-shell', 'add-after-agent', 'add-after-human'])
    expect(document.activeElement).toBe(items()[0])
    await act(async () => {
      items()[0]!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    })
    expect(document.activeElement).toBe(button)
    expect(button.getAttribute('aria-expanded')).toBe('false')
  })

  it('sends one batch, so one Undo removes the step and its connection [F2.1b-AC7]', async () => {
    let state: DocState = doc
    const added = vi.fn()
    const run = vi.fn(async () => {
      state = edited(state, { text: 'after', diagnostics: [] } as unknown as OpenResponse)
      return { ok: true }
    })
    const button = await mount(run, added)
    await act(async () => button.click())
    await act(async () => items()[0]!.click())
    expect(run).toHaveBeenCalledTimes(1)
    const ops = run.mock.calls[0] as unknown as [Op[]]
    expect(ops[0].map((o) => o.op)).toEqual(['add_node', 'add_port', 'add_port', 'add_edge', 'set_layout'])
    expect(added).toHaveBeenCalledWith('shell_1')
    expect(menu()?.classList.contains('closing') ?? true).toBe(true)
    expect(undo(state).draft).toBe('before')
  })

  it('a refused batch selects nothing', async () => {
    const added = vi.fn()
    const button = await mount(async () => ({ ok: false }), added)
    await act(async () => button.click())
    await act(async () => items()[0]!.click())
    expect(added).not.toHaveBeenCalled()
  })

  it('says so when nothing can follow', async () => {
    const button = await mount(async () => ({ ok: true }), undefined, engine([], true))
    await act(async () => button.click())
    expect(menu()!.textContent).toContain('No new step can use this result.')
    expect(notify).not.toHaveBeenCalledWith(expect.any(String))
  })

  it.each([
    ['every kind', () => true],
    ['one kind', (ops: Op[]) => ops[0]?.op === 'add_node' && ops[0].type === 'agent'],
  ])('shows a notice and no menu when the engine gives no verdict on %s [F2.1b-AC7]', async (_, lost) => {
    const button = await mount(async () => ({ ok: true }), undefined, unreachable(lost))
    await act(async () => button.click())
    expect(items()).toHaveLength(0)
    expect(document.body.textContent).not.toContain('No new step can use this result.')
    expect(notify).toHaveBeenLastCalledWith('Could not ask the engine which steps can follow: the engine could not be reached')
  })

  it('a preview tells a refused operation from a request that failed', async () => {
    const request = vi.fn()
    Object.assign(window, { agentplane: { request, recentGraphs: async () => [], closeGraph: async () => undefined, newGraph: async () => ({ ok: true, grant: 'g', label: 'a.yaml' }) } })
    let g!: GraphDocument
    const Probe = () => {
      g = useGraphDocument()
      return null
    }
    await act(async () => root.render(<Probe />))
    await act(async () => g.create())
    request.mockResolvedValue({ status: 422, body: { error: { code: 'E_X', message: 'no' }, detail: { code: 'E_X', message: 'no', op_index: 0 } } })
    expect(await g.previewOps([])).toEqual({ ok: false, refused: true, message: 'no' })
    request.mockResolvedValue({ status: 500, body: { error: { code: 'internal', message: 'the edit failed' } } })
    expect(await g.previewOps([])).toMatchObject({ ok: false, refused: false })
    request.mockRejectedValue(new Error('the engine could not be reached'))
    expect(await g.previewOps([])).toEqual({ ok: false, refused: false, message: 'the engine could not be reached' })
  })
})
